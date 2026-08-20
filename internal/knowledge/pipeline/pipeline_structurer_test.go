package pipeline

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestStructureWindowsBoundsConcurrencyAndPreservesOrder(t *testing.T) {
	structurer := newControlledStructurer(3)
	pipeline := &KnowledgePipeline{structurer: structurer, structureConcurrency: 2}
	jobs := testStructureJobs(3)

	type outcome struct {
		fragments []UnitFragment
		err       error
	}
	done := make(chan outcome, 1)
	go func() {
		fragments, err := pipeline.structureWindows(context.Background(), jobs)
		done <- outcome{fragments: fragments, err: err}
	}()

	first := receiveStartedWindow(t, structurer.started)
	second := receiveStartedWindow(t, structurer.started)
	if !sameWindowIndexes([]int{first, second}, []int{0, 1}) {
		t.Fatalf("first started windows = %v, want windows 0 and 1", []int{first, second})
	}

	close(structurer.release[1])
	if next := receiveStartedWindow(t, structurer.started); next != 2 {
		t.Fatalf("next started window = %d, want 2", next)
	}
	close(structurer.release[2])
	close(structurer.release[0])

	var result outcome
	select {
	case result = <-done:
	case <-time.After(time.Second):
		t.Fatal("structureWindows did not finish")
	}
	if result.err != nil {
		t.Fatal(result.err)
	}
	if structurer.maxConcurrency() != 2 {
		t.Fatalf("max concurrency = %d, want 2", structurer.maxConcurrency())
	}

	got := make([]string, len(result.fragments))
	for index, fragment := range result.fragments {
		got[index] = fragment.FragmentID
	}
	want := []string{"fragment-0", "fragment-1", "fragment-2"}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("fragment order = %v, want %v", got, want)
		}
	}
}

func TestStructureWindowsSkipsEmptyWindows(t *testing.T) {
	pipeline := &KnowledgePipeline{structurer: emptyWindowStructurer{}, structureConcurrency: 3}
	fragments, err := pipeline.structureWindows(context.Background(), testStructureJobs(3))
	if err != nil {
		t.Fatal(err)
	}
	if len(fragments) != 2 || fragments[0].FragmentID != "fragment-0" || fragments[1].FragmentID != "fragment-2" {
		t.Fatalf("unexpected fragments: %#v", fragments)
	}
}

func TestStructureWindowsCancelsPeersAfterFailure(t *testing.T) {
	boom := errors.New("structure failed")
	structurer := &cancelingStructurer{
		boom:          boom,
		firstStarted:  make(chan struct{}),
		firstCanceled: make(chan struct{}),
	}
	pipeline := &KnowledgePipeline{structurer: structurer, structureConcurrency: 2}

	_, err := pipeline.structureWindows(context.Background(), testStructureJobs(3))
	if !errors.Is(err, boom) {
		t.Fatalf("error = %v, want %v", err, boom)
	}
	if got := err.Error(); got != "conversations[0].windows[1]: structure failed" {
		t.Fatalf("error = %q, want indexed window path", got)
	}
	select {
	case <-structurer.firstCanceled:
	case <-time.After(time.Second):
		t.Fatal("peer structure call did not observe cancellation")
	}
	if structurer.thirdWindowStarted() {
		t.Fatal("a queued window started after cancellation")
	}
}

func TestStructureWindowsPropagatesParentCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	pipeline := &KnowledgePipeline{structurer: panicStructurer{}, structureConcurrency: 2}

	_, err := pipeline.structureWindows(ctx, testStructureJobs(2))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context cancellation", err)
	}
}

type controlledStructurer struct {
	started chan int
	release []chan struct{}

	mu        sync.Mutex
	active    int
	maxActive int
}

func newControlledStructurer(windowCount int) *controlledStructurer {
	release := make([]chan struct{}, windowCount)
	for index := range release {
		release[index] = make(chan struct{})
	}
	return &controlledStructurer{started: make(chan int, windowCount), release: release}
}

func (s *controlledStructurer) Version() string { return "controlled" }

func (s *controlledStructurer) Structure(ctx context.Context, window ConversationWindow) ([]UnitFragment, error) {
	s.mu.Lock()
	s.active++
	if s.active > s.maxActive {
		s.maxActive = s.active
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.active--
		s.mu.Unlock()
	}()

	s.started <- window.Index
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.release[window.Index]:
		return []UnitFragment{{FragmentID: fmt.Sprintf("fragment-%d", window.Index)}}, nil
	}
}

func (s *controlledStructurer) maxConcurrency() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.maxActive
}

type emptyWindowStructurer struct{}

func (emptyWindowStructurer) Version() string { return "empty-window" }

func (emptyWindowStructurer) Structure(_ context.Context, window ConversationWindow) ([]UnitFragment, error) {
	if window.Index == 1 {
		return nil, ErrNoUnitFragments
	}
	return []UnitFragment{{FragmentID: fmt.Sprintf("fragment-%d", window.Index)}}, nil
}

type cancelingStructurer struct {
	boom          error
	firstStarted  chan struct{}
	firstCanceled chan struct{}

	mu           sync.Mutex
	thirdStarted bool
}

func (s *cancelingStructurer) Version() string { return "canceling" }

func (s *cancelingStructurer) Structure(ctx context.Context, window ConversationWindow) ([]UnitFragment, error) {
	switch window.Index {
	case 0:
		close(s.firstStarted)
		<-ctx.Done()
		close(s.firstCanceled)
		return nil, ctx.Err()
	case 1:
		<-s.firstStarted
		return nil, s.boom
	default:
		s.mu.Lock()
		s.thirdStarted = true
		s.mu.Unlock()
		return []UnitFragment{{FragmentID: "unexpected"}}, nil
	}
}

func (s *cancelingStructurer) thirdWindowStarted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.thirdStarted
}

type panicStructurer struct{}

func (panicStructurer) Version() string { return "panic" }

func (panicStructurer) Structure(context.Context, ConversationWindow) ([]UnitFragment, error) {
	panic("Structure must not be called after parent cancellation")
}

func testStructureJobs(count int) []structureWindowJob {
	jobs := make([]structureWindowJob, count)
	for index := range jobs {
		jobs[index] = structureWindowJob{
			conversationIndex: 0,
			windowIndex:       index,
			window:            ConversationWindow{Index: index},
		}
	}
	return jobs
}

func receiveStartedWindow(t *testing.T, started <-chan int) int {
	t.Helper()
	select {
	case windowIndex := <-started:
		return windowIndex
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for a structure call")
		return 0
	}
}

func sameWindowIndexes(got, want []int) bool {
	if len(got) != len(want) {
		return false
	}
	seen := make(map[int]int, len(got))
	for _, value := range got {
		seen[value]++
	}
	for _, value := range want {
		seen[value]--
	}
	for _, count := range seen {
		if count != 0 {
			return false
		}
	}
	return true
}
