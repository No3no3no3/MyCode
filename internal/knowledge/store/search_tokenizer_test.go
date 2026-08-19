package store

import (
	"strings"
	"testing"
)

func TestGSESearchTokenizerUsesWordsInsteadOfCJKBigrams(t *testing.T) {
	tokenizer, err := NewGSESearchTokenizer()
	if err != nil {
		t.Fatal(err)
	}

	if got := strings.Join(tokenizer.Tokenize("数据库死锁"), "|"); got != "数据库|死锁" {
		t.Fatalf("Chinese tokens = %q, want %q", got, "数据库|死锁")
	}
	mixed := tokenizer.Tokenize("为什么 UPDATE 会导致死锁")
	want := map[string]bool{"为什么": false, "update": false, "导致": false, "死锁": false}
	for _, token := range mixed {
		if _, exists := want[token]; exists {
			want[token] = true
		}
		switch token {
		case "为什", "什么", "么死", "库死":
			t.Fatalf("unexpected bigram token %q in %#v", token, mixed)
		}
	}
	for token, found := range want {
		if !found {
			t.Fatalf("missing token %q in %#v", token, mixed)
		}
	}
}
