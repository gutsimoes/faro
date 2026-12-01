// Package word2vec trains skip-gram word vectors and reads and writes them as text.
package word2vec

import (
	"bufio"
	"cmp"
	"fmt"
	"io"
	"slices"
	"unicode"
	"unicode/utf8"
)

// maxSentence is shorter than word2vec.c's 1000 because shards are whole sentences.
const maxSentence = 100

// Corpus is tokenized text ready for training.
type Corpus struct {
	Words  []string // vocabulary, most frequent first
	Counts []int64  // occurrences of each word

	tokens       []int32 // vocabulary index of each kept token
	sentenceEnds []int   // end of each sentence in tokens
}

// Tokens returns the number of tokens kept for training.
func (c *Corpus) Tokens() int {
	return len(c.tokens)
}

// ReadCorpus splits text into lowercase words and keeps those seen at least minCount times.
func ReadCorpus(r io.Reader, minCount int) (*Corpus, error) {
	if minCount < 1 {
		return nil, fmt.Errorf("minCount must be at least 1, got %d", minCount)
	}

	// Read rune by rune: text8 is a single 100 MB line.
	const lineBreak = -1
	var (
		reader = bufio.NewReader(r)
		ids    = make(map[string]int32)
		words  []string
		counts []int64
		stream []int32
		word   []byte
	)
	endWord := func() {
		if len(word) == 0 {
			return
		}
		id, ok := ids[string(word)]
		if !ok {
			id = int32(len(words))
			ids[string(word)] = id
			words = append(words, string(word))
			counts = append(counts, 0)
		}
		counts[id]++
		stream = append(stream, id)
		word = word[:0]
	}
	for {
		ch, _, err := reader.ReadRune()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading corpus: %w", err)
		}
		if unicode.IsLetter(ch) || unicode.IsDigit(ch) {
			word = utf8.AppendRune(word, unicode.ToLower(ch))
			continue
		}
		endWord()
		if ch == '\n' {
			stream = append(stream, lineBreak)
		}
	}
	endWord()

	var vocab []int32
	for id, count := range counts {
		if count >= int64(minCount) {
			vocab = append(vocab, int32(id))
		}
	}
	if len(vocab) == 0 {
		return nil, fmt.Errorf("no word occurs at least %d times", minCount)
	}
	// Break ties by word so the order never depends on map iteration.
	slices.SortFunc(vocab, func(a, b int32) int {
		if c := cmp.Compare(counts[b], counts[a]); c != 0 {
			return c
		}
		return cmp.Compare(words[a], words[b])
	})

	corpus := &Corpus{Words: make([]string, len(vocab)), Counts: make([]int64, len(vocab))}
	index := make([]int32, len(words))
	for i := range index {
		index[i] = -1
	}
	for i, id := range vocab {
		corpus.Words[i] = words[id]
		corpus.Counts[i] = counts[id]
		index[id] = int32(i)
	}

	// Rare words are dropped before windowing, as in word2vec.c.
	start := 0
	endSentence := func() {
		if len(corpus.tokens) > start {
			corpus.sentenceEnds = append(corpus.sentenceEnds, len(corpus.tokens))
			start = len(corpus.tokens)
		}
	}
	for _, id := range stream {
		if id == lineBreak {
			endSentence()
			continue
		}
		if index[id] < 0 {
			continue
		}
		corpus.tokens = append(corpus.tokens, index[id])
		if len(corpus.tokens)-start == maxSentence {
			endSentence()
		}
	}
	endSentence()
	return corpus, nil
}
