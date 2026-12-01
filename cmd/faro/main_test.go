package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrainThenSimilar(t *testing.T) {
	dir := t.TempDir()
	corpus := filepath.Join(dir, "corpus.txt")
	vectors := filepath.Join(dir, "vectors.txt")
	text := strings.Repeat("the cat eats fish\nthe dog eats meat\nthe car needs fuel\n", 200)
	if err := os.WriteFile(corpus, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}

	var log bytes.Buffer
	err := runTrain([]string{"-corpus", corpus, "-out", vectors, "-dim", "8", "-epochs", "1", "-min-count", "1", "-workers", "2"}, &log)
	if err != nil {
		t.Fatalf("train: %v\n%s", err, log.String())
	}

	outputs := map[string]string{}
	for _, index := range []string{"exact", "hnsw"} {
		var out bytes.Buffer
		if err := runSimilar([]string{"-vectors", vectors, "-word", "cat, car", "-k", "3", "-index", index}, &out); err != nil {
			t.Fatalf("similar -index %s: %v", index, err)
		}
		got := out.String()
		for _, want := range []string{"cat\n", "car\n"} {
			if !strings.Contains(got, want) {
				t.Errorf("-index %s: output does not list %q:\n%s", index, want, got)
			}
		}
		if lines := strings.Count(got, "\n"); lines != 2*(1+3) {
			t.Errorf("-index %s: got %d lines, want a title and 3 neighbors per word:\n%s", index, lines, got)
		}
		outputs[index] = got
	}
	// With a vocabulary this small, HNSW visits every word and must agree with exact search.
	if outputs["exact"] != outputs["hnsw"] {
		t.Errorf("exact and hnsw disagree:\n%s\n%s", outputs["exact"], outputs["hnsw"])
	}

	if err := runSimilar([]string{"-vectors", vectors, "-word", "cat", "-index", "lsh"}, io.Discard); err == nil {
		t.Error("unknown index: want an error")
	}
}

func TestSimilarSkipsMalformedLines(t *testing.T) {
	vectors := filepath.Join(t.TempDir(), "vectors.txt")
	text := "a 1 0\nbad 1 x\nb 0.9 0.1\nc 0 1\n"
	if err := os.WriteFile(vectors, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runSimilar([]string{"-vectors", vectors, "-word", "a", "-k", "2"}, &out); err != nil {
		t.Fatalf("similar: %v", err)
	}
	if got := out.String(); !strings.HasPrefix(got, "a\n  b ") || strings.Contains(got, "bad") {
		t.Errorf("got:\n%s\nwant b first and no bad", got)
	}
}

func TestTrainChecksOutputBeforeTraining(t *testing.T) {
	dir := t.TempDir()
	corpus := filepath.Join(dir, "corpus.txt")
	if err := os.WriteFile(corpus, []byte("a b a b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	err := runTrain([]string{"-corpus", corpus, "-out", filepath.Join(dir, "missing", "v.txt"), "-min-count", "1"}, &log)
	if err == nil {
		t.Fatal("want an error for an output in a missing directory")
	}
	if log.Len() != 0 {
		t.Errorf("read or trained before failing on the output file:\n%s", log.String())
	}
}

func TestTrainCanReplaceItsCorpus(t *testing.T) {
	dir := t.TempDir()
	corpus := filepath.Join(dir, "corpus.txt")
	if err := os.WriteFile(corpus, []byte("a b a b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	if err := runTrain([]string{"-corpus", corpus, "-out", corpus, "-min-count", "1", "-dim", "2", "-epochs", "1"}, &log); err != nil {
		t.Fatalf("train: %v\n%s", err, log.String())
	}
	if got, err := os.ReadFile(corpus); err != nil || !strings.HasPrefix(string(got), "2 2\n") {
		t.Errorf("corpus.txt = %q, %v; want the vectors", got, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("got %d files in the directory, want only the output", len(entries))
	}
}

func TestTrainFailureKeepsExistingFiles(t *testing.T) {
	dir := t.TempDir()
	corpus := filepath.Join(dir, "corpus.txt")
	out := filepath.Join(dir, "v.txt")
	corpusText, previous := []byte("a b a b\n"), []byte("1 1\nold 1\n")
	if err := os.WriteFile(corpus, corpusText, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, previous, 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		args []string
	}{
		{"bad config", []string{"-corpus", corpus, "-out", out, "-min-count", "1", "-dim", "0"}},
		// Fails because no word is frequent enough; the corpus must survive.
		{"output is the corpus", []string{"-corpus", corpus, "-out", corpus, "-min-count", "5"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var log bytes.Buffer
			if err := runTrain(tc.args, &log); err == nil {
				t.Fatal("want an error")
			}
			for path, want := range map[string][]byte{corpus: corpusText, out: previous} {
				if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
					t.Errorf("%s = %q, %v after a failed run; want it unchanged", filepath.Base(path), got, err)
				}
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 2 {
				t.Errorf("got %d files in the directory, want only the 2 originals", len(entries))
			}
		})
	}
}

func TestCommandsRejectBadInput(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func([]string, io.Writer) error
		args []string
	}{
		{"train without corpus", runTrain, []string{"-out", "x.txt"}},
		{"train without output", runTrain, []string{"-corpus", "x.txt"}},
		{"train missing corpus file", runTrain, []string{"-corpus", "does-not-exist.txt", "-out", "x.txt"}},
		{"train output is a directory", runTrain, []string{"-corpus", "main.go", "-out", "."}},
		{"similar without word", runSimilar, []string{"-vectors", "x.txt"}},
		{"similar missing file", runSimilar, []string{"-vectors", "does-not-exist.txt", "-word", "a"}},
		{"unknown flag", runSimilar, []string{"-nope"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := tc.run(tc.args, &out); err == nil {
				t.Error("want an error")
			}
		})
	}
}
