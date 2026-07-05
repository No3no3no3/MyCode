package tui

import "testing"

func TestParseInputChunkParsesTextAndReturn(t *testing.T) {
	result := ParseInputChunk("", "hi\n")
	if len(result.Events) != 3 {
		t.Fatalf("unexpected events: %#v", result.Events)
	}
	if result.Events[0].Kind != EventText || result.Events[0].Text != "h" {
		t.Fatalf("unexpected first event: %#v", result.Events[0])
	}
	if result.Events[2].Kind != EventKey || result.Events[2].Name != KeyReturn {
		t.Fatalf("unexpected return event: %#v", result.Events[2])
	}
}

func TestParseInputChunkKeepsPartialEscape(t *testing.T) {
	result := ParseInputChunk("", "\x1b[")
	if result.Rest != "\x1b[" || len(result.Events) != 0 {
		t.Fatalf("unexpected partial result: %#v", result)
	}

	result = ParseInputChunk(result.Rest, "A")
	if result.Rest != "" || len(result.Events) != 1 || result.Events[0].Name != KeyUp {
		t.Fatalf("unexpected completed result: %#v", result)
	}
}

func TestParseInputChunkParsesStandaloneEscape(t *testing.T) {
	result := ParseInputChunk("", "\x1b")
	if result.Rest != "" || len(result.Events) != 1 {
		t.Fatalf("unexpected escape result: %#v", result)
	}
	if result.Events[0].Kind != EventKey || result.Events[0].Name != KeyEscape {
		t.Fatalf("unexpected escape event: %#v", result.Events[0])
	}
}

func TestParseInputChunkParsesCtrlKeys(t *testing.T) {
	result := ParseInputChunk("", "\x03")
	if len(result.Events) != 1 || !result.Events[0].Ctrl || result.Events[0].Text != "c" {
		t.Fatalf("unexpected ctrl event: %#v", result.Events)
	}
}

func TestParseInputChunkParsesUTF8Text(t *testing.T) {
	result := ParseInputChunk("", "中\n")
	if len(result.Events) != 2 {
		t.Fatalf("unexpected events: %#v", result.Events)
	}
	if result.Events[0].Kind != EventText || result.Events[0].Text != "中" {
		t.Fatalf("unexpected text event: %#v", result.Events[0])
	}
	if result.Events[1].Kind != EventKey || result.Events[1].Name != KeyReturn {
		t.Fatalf("unexpected return event: %#v", result.Events[1])
	}
}

func TestParseInputChunkParsesMouseWheel(t *testing.T) {
	result := ParseInputChunk("", "\x1b[<64;10;5M\x1b[<65;10;5M")
	if len(result.Events) != 2 {
		t.Fatalf("unexpected wheel events: %#v", result.Events)
	}
	if result.Events[0].Kind != EventWheel || result.Events[0].Direction != "up" {
		t.Fatalf("unexpected wheel up event: %#v", result.Events[0])
	}
	if result.Events[1].Kind != EventWheel || result.Events[1].Direction != "down" {
		t.Fatalf("unexpected wheel down event: %#v", result.Events[1])
	}
}

func TestParseInputChunkKeepsPartialUTF8Rune(t *testing.T) {
	result := ParseInputChunk("", string([]byte{0xe4, 0xb8}))
	if result.Rest != string([]byte{0xe4, 0xb8}) || len(result.Events) != 0 {
		t.Fatalf("unexpected partial rune result: %#v", result)
	}

	result = ParseInputChunk(result.Rest, string([]byte{0xad}))
	if result.Rest != "" || len(result.Events) != 1 || result.Events[0].Text != "中" {
		t.Fatalf("unexpected completed rune result: %#v", result)
	}
}
