package main

import (
	"encoding/json"
	"strings"
	"testing"
)

const tiny = `4 2
a 1 0
b 0.9 0.1
c 0 1
d -1 0
`

func TestBuild(t *testing.T) {
	data, err := build(strings.NewReader(tiny), 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	// Only the first two words are queried, but their neighbors come from all four.
	want := `{"vectors":4,"dim":2,"k":2,"words":["a","b"],"neighbors":[[["b",0.994],["c",0]],[["a",0.994],["c",0.11]]]}`
	if string(b) != want {
		t.Errorf("got  %s\nwant %s", b, want)
	}
}

func TestBuildLargerThanVocabulary(t *testing.T) {
	data, err := build(strings.NewReader(tiny), 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Words) != 4 || len(data.Neighbors) != 4 {
		t.Fatalf("got %d words and %d rows, want 4 and 4", len(data.Words), len(data.Neighbors))
	}
	// Every other word, never the word itself.
	for i, row := range data.Neighbors {
		if len(row) != 3 {
			t.Errorf("%s: got %d neighbors, want 3", data.Words[i], len(row))
		}
	}
}

func TestBuildRejectsBadInput(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		n, k       int
	}{
		{"zero words", tiny, 0, 2},
		{"zero k", tiny, 2, 0},
		{"malformed vector", "2 2\na 1 0\nb 1\n", 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := build(strings.NewReader(tc.file), tc.n, tc.k); err == nil {
				t.Error("got nil error")
			}
		})
	}
}
