package word2vec

import (
	"slices"
	"strings"
	"testing"
)

func TestReadCorpusVocabulary(t *testing.T) {
	corpus, err := ReadCorpus(strings.NewReader("b a b c b a\nc d"), 2)
	if err != nil {
		t.Fatal(err)
	}
	// Equal counts are ordered by word.
	if want := []string{"b", "a", "c"}; !slices.Equal(corpus.Words, want) {
		t.Errorf("Words = %v, want %v", corpus.Words, want)
	}
	if want := []int64{3, 2, 2}; !slices.Equal(corpus.Counts, want) {
		t.Errorf("Counts = %v, want %v", corpus.Counts, want)
	}
	if got, want := corpus.sentenceWords(), [][]string{{"b", "a", "b", "c", "b", "a"}, {"c"}}; !equalSentences(got, want) {
		t.Errorf("sentences = %v, want %v", got, want)
	}
}

func TestReadCorpusTokenization(t *testing.T) {
	corpus, err := ReadCorpus(strings.NewReader("Olá, MUNDO! it's 2026\r\n\n  olá-mundo"), 1)
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"olá", "mundo", "it", "s", "2026"}, {"olá", "mundo"}}
	if got := corpus.sentenceWords(); !equalSentences(got, want) {
		t.Errorf("sentences = %v, want %v", got, want)
	}
}

func TestReadCorpusSplitsLongSentences(t *testing.T) {
	text := strings.Repeat("w ", maxSentence+5)
	corpus, err := ReadCorpus(strings.NewReader(text), 1)
	if err != nil {
		t.Fatal(err)
	}
	got := corpus.sentenceWords()
	if len(got) != 2 || len(got[0]) != maxSentence || len(got[1]) != 5 {
		t.Errorf("got %d sentences, want lengths %d and 5", len(got), maxSentence)
	}
}

func TestReadCorpusRejectsInvalidInput(t *testing.T) {
	for _, tc := range []struct {
		name     string
		text     string
		minCount int
	}{
		{"minCount 0", "a b", 0},
		{"empty", "", 1},
		{"only punctuation", " ,.;\n", 1},
		{"nothing frequent enough", "a b c", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if corpus, err := ReadCorpus(strings.NewReader(tc.text), tc.minCount); err == nil {
				t.Errorf("got %v, want an error", corpus.Words)
			}
		})
	}
}

// sentenceWords returns the corpus as words, for readable failures.
func (c *Corpus) sentenceWords() [][]string {
	var sentences [][]string
	start := 0
	for _, end := range c.sentenceEnds {
		var words []string
		for _, id := range c.tokens[start:end] {
			words = append(words, c.Words[id])
		}
		sentences = append(sentences, words)
		start = end
	}
	return sentences
}

func equalSentences(a, b [][]string) bool {
	return slices.EqualFunc(a, b, slices.Equal)
}
