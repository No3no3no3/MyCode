package store

import (
	"fmt"
	"strings"

	"github.com/go-ego/gse"
)

// SearchTokenizer converts natural-language text into the tokens stored in
// and queried from the FTS5 index.
type SearchTokenizer interface {
	Tokenize(value string) []string
}

type GSESearchTokenizer struct {
	segmenter gse.Segmenter
}

func NewGSESearchTokenizer() (*GSESearchTokenizer, error) {
	segmenter, err := gse.NewEmbed("zh", "en")
	if err != nil {
		return nil, fmt.Errorf("load embedded gse dictionary: %w", err)
	}
	return &GSESearchTokenizer{segmenter: segmenter}, nil
}

func (t *GSESearchTokenizer) Tokenize(value string) []string {
	if t == nil {
		return nil
	}
	cut := t.segmenter.CutTrim(strings.ToLower(value), true)
	tokens := make([]string, 0, len(cut))
	for _, item := range cut {
		if token := strings.TrimSpace(item); token != "" {
			tokens = append(tokens, token)
		}
	}
	return tokens
}

func tokenizeForIndex(tokenizer SearchTokenizer, value string) string {
	return strings.Join(tokenizer.Tokenize(value), " ")
}
