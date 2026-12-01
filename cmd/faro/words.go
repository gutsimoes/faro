package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gutsimoes/faro/core"
	"github.com/gutsimoes/faro/dataset"
	"github.com/gutsimoes/faro/hnsw"
	"github.com/gutsimoes/faro/word2vec"
)

// runTrain implements "faro train".
func runTrain(args []string, log io.Writer) error {
	defaults := word2vec.DefaultConfig()
	flags := flag.NewFlagSet("train", flag.ContinueOnError)
	flags.SetOutput(log)
	corpusPath := flags.String("corpus", "", "text file to train on (required)")
	outPath := flags.String("out", "", "file to write the vectors to (required)")
	minCount := flags.Int("min-count", 5, "ignore words that occur fewer times")
	cfg := defaults
	flags.IntVar(&cfg.Dim, "dim", defaults.Dim, "vector length")
	flags.IntVar(&cfg.Window, "window", defaults.Window, "maximum context distance")
	flags.IntVar(&cfg.Negative, "negative", defaults.Negative, "negative samples per context word")
	flags.Float64Var(&cfg.Sample, "sample", defaults.Sample, "subsampling threshold for frequent words; 0 disables it")
	flags.Float64Var(&cfg.Alpha, "alpha", defaults.Alpha, "starting learning rate")
	flags.IntVar(&cfg.Epochs, "epochs", defaults.Epochs, "passes over the corpus")
	flags.IntVar(&cfg.Workers, "workers", defaults.Workers, "goroutines; small vocabularies use fewer, and the result never changes")
	flags.Uint64Var(&cfg.Seed, "seed", 1, "random seed; the same seed gives the same vectors")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *corpusPath == "" || *outPath == "" {
		return errors.New("train needs -corpus and -out")
	}

	if info, err := os.Stat(*outPath); err == nil && info.IsDir() {
		return fmt.Errorf("-out %s is a directory", *outPath)
	}
	// Write to a temp file renamed on success: a bad path fails fast, a failed run keeps the old file.
	tmp, err := os.CreateTemp(filepath.Dir(*outPath), ".faro-vectors-*")
	if err != nil {
		return err
	}
	err = trainTo(tmp, *corpusPath, *minCount, cfg, log)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		// CreateTemp makes the file private; vectors are not secret.
		err = os.Chmod(tmp.Name(), 0o644)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), *outPath)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return err
	}
	fmt.Fprintf(log, "wrote %s\n", *outPath)
	return nil
}

// trainTo closes the corpus before returning: Windows cannot rename over an open file.
func trainTo(out io.Writer, corpusPath string, minCount int, cfg word2vec.Config, log io.Writer) error {
	f, err := os.Open(corpusPath)
	if err != nil {
		return err
	}
	defer f.Close()
	start := time.Now()
	corpus, err := word2vec.ReadCorpus(f, minCount)
	if err != nil {
		return err
	}
	fmt.Fprintf(log, "read %d tokens, %d words in vocabulary, in %v\n", corpus.Tokens(), len(corpus.Words), time.Since(start).Round(time.Millisecond))

	start = time.Now()
	model, err := word2vec.Train(corpus, cfg)
	if err != nil {
		return err
	}
	elapsed := time.Since(start)
	fmt.Fprintf(log, "trained %d epochs in %v (%.0f words/s)\n",
		cfg.Epochs, elapsed.Round(time.Millisecond), float64(cfg.Epochs*corpus.Tokens())/elapsed.Seconds())
	return model.WriteText(out)
}

// runSimilar implements "faro similar": nearest words by cosine similarity.
func runSimilar(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("similar", flag.ContinueOnError)
	// Keep usage out of redirected output.
	flags.SetOutput(os.Stderr)
	vectorsPath := flags.String("vectors", "", "word vectors in text format (required)")
	words := flags.String("word", "", "comma-separated words to look up (required)")
	k := flags.Int("k", 10, "neighbors per word")
	limit := flags.Int("limit", 0, "read only the first N vectors; 0 reads all")
	index := flags.String("index", "exact", "exact, or hnsw for an approximate index")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *vectorsPath == "" || *words == "" {
		return errors.New("similar needs -vectors and -word")
	}
	if *index != "exact" && *index != "hnsw" {
		return fmt.Errorf("unknown index %q (want exact or hnsw)", *index)
	}

	f, err := os.Open(*vectorsPath)
	if err != nil {
		return err
	}
	defer f.Close()
	vectors, report, err := dataset.Load(f, *limit)
	if err != nil {
		return err
	}
	if report.SkippedLines > 0 {
		fmt.Fprintf(os.Stderr, "skipped %d malformed lines, first at %s\n", report.SkippedLines, report.FirstSkippedError)
	}

	search := func(word string) ([]core.Result, error) {
		return vectors.SearchByID(word, *k, core.CosineDistance)
	}
	if *index == "hnsw" {
		ix, err := buildIndex(vectors, core.CosineDistance)
		if err != nil {
			return err
		}
		search = func(word string) ([]core.Result, error) { return ix.SearchByID(word, *k) }
	}

	for _, word := range strings.Split(*words, ",") {
		word = strings.TrimSpace(word)
		results, err := search(word)
		if err != nil {
			return err
		}
		fmt.Fprintln(out, word)
		for _, r := range results {
			// Print similarity, not distance.
			fmt.Fprintf(out, "  %-16s %.3f\n", r.ID, 1-r.Distance)
		}
	}
	return nil
}

// buildIndex copies the vectors into an HNSW index ranked by metric.
func buildIndex(vectors *core.Collection, metric core.Metric) (*hnsw.Index, error) {
	ix, err := hnsw.New(vectors.Dim(), metric, hnsw.DefaultConfig())
	if err != nil {
		return nil, err
	}
	for _, id := range vectors.IDs() {
		vec, _ := vectors.Get(id)
		if err := ix.Insert(id, vec); err != nil {
			return nil, err
		}
	}
	return ix, nil
}
