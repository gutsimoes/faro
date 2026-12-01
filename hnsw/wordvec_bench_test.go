package hnsw

import (
	"fmt"
	"math/rand/v2"
	"os"
	"testing"
	"time"

	"github.com/gutsimoes/faro/core"
	"github.com/gutsimoes/faro/dataset"
)

// BenchmarkWordVectors compares exact and HNSW search on data/vectors.txt (see the README).
func BenchmarkWordVectors(b *testing.B) {
	const k = 10
	f, err := os.Open("../data/vectors.txt")
	if err != nil {
		b.Skip("data/vectors.txt not found:", err)
	}
	c, _, err := dataset.Load(f, 0)
	f.Close()
	if err != nil {
		b.Fatal(err)
	}

	start := time.Now()
	ix, err := New(c.Dim(), core.CosineDistance, DefaultConfig())
	if err != nil {
		b.Fatal(err)
	}
	ids := c.IDs()
	for _, id := range ids {
		vec, _ := c.Get(id)
		if err := ix.Insert(id, vec); err != nil {
			b.Fatal(err)
		}
	}
	b.Logf("built an index of %d vectors in %v", ix.Len(), time.Since(start).Round(time.Millisecond))

	rng := rand.New(rand.NewPCG(1, 0))
	words := make([]string, 1000)
	exact := make([][]core.Result, len(words))
	for i := range words {
		words[i] = ids[rng.IntN(len(ids))]
		if exact[i], err = c.SearchByID(words[i], k, core.CosineDistance); err != nil {
			b.Fatal(err)
		}
	}

	b.Run("exact", func(b *testing.B) {
		i := 0
		for b.Loop() {
			if _, err := c.SearchByID(words[i%len(words)], k, core.CosineDistance); err != nil {
				b.Fatal(err)
			}
			i++
		}
	})
	for _, ef := range []int{16, 64, 256} {
		b.Run(fmt.Sprintf("hnsw/ef=%d", ef), func(b *testing.B) {
			if err := ix.SetEfSearch(ef); err != nil {
				b.Fatal(err)
			}
			var total float64
			i := 0
			for b.Loop() {
				got, err := ix.SearchByID(words[i%len(words)], k)
				if err != nil {
					b.Fatal(err)
				}
				total += recall(got, exact[i%len(words)])
				i++
			}
			b.ReportMetric(total/float64(i), "recall@10")
		})
	}
}
