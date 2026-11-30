package word2vec

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"testing"
)

// BenchmarkTrain trains one epoch on the first 10 MB of data/text8 (see the README).
func BenchmarkTrain(b *testing.B) {
	f, err := os.Open("../data/text8")
	if err != nil {
		b.Skip("data/text8 not found:", err)
	}
	defer f.Close()
	corpus, err := ReadCorpus(io.LimitReader(f, 10_000_000), 5)
	if err != nil {
		b.Fatal(err)
	}

	counts := []int{1, 2, 4}
	if n := runtime.NumCPU(); n > 4 {
		counts = append(counts, n)
	}
	for _, workers := range counts {
		b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
			cfg := DefaultConfig()
			cfg.Epochs, cfg.Workers, cfg.Seed = 1, workers, 1
			for b.Loop() {
				if _, err := Train(corpus, cfg); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(b.N*corpus.Tokens())/b.Elapsed().Seconds(), "words/s")
		})
	}
}
