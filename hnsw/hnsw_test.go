package hnsw

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"

	"github.com/gutsimoes/faro/core"
)

func newTestIndex(t *testing.T) *Index {
	t.Helper()
	ix, err := New(2, core.L2, DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

func randomVectors(n, dim int, seed uint64) [][]float32 {
	rng := rand.New(rand.NewPCG(seed, 0))
	vecs := make([][]float32, n)
	for i := range vecs {
		vecs[i] = make([]float32, dim)
		for j := range vecs[i] {
			vecs[i][j] = rng.Float32()*2 - 1
		}
	}
	return vecs
}

// build inserts vecs into a new index and into a collection used as ground truth.
func build(t *testing.T, vecs [][]float32, metric core.Metric, cfg Config) (*Index, *core.Collection) {
	t.Helper()
	ix, err := New(len(vecs[0]), metric, cfg)
	if err != nil {
		t.Fatal(err)
	}
	c, err := core.NewCollection(len(vecs[0]))
	if err != nil {
		t.Fatal(err)
	}
	for i, vec := range vecs {
		id := fmt.Sprint(i)
		if err := ix.Insert(id, vec); err != nil {
			t.Fatal(err)
		}
		if err := c.Insert(id, vec); err != nil {
			t.Fatal(err)
		}
	}
	return ix, c
}

// recall returns the fraction of want that also appears in got.
func recall(got, want []core.Result) float64 {
	found := 0
	for _, w := range want {
		if slices.ContainsFunc(got, func(r core.Result) bool { return r.ID == w.ID }) {
			found++
		}
	}
	return float64(found) / float64(len(want))
}

func TestNewRejectsBadConfig(t *testing.T) {
	for _, tc := range []struct {
		name   string
		dim    int
		metric core.Metric
		change func(*Config)
	}{
		{"dim 0", 0, core.L2, func(*Config) {}},
		{"nil metric", 2, nil, func(*Config) {}},
		{"M 1", 2, core.L2, func(c *Config) { c.M = 1 }},
		{"efConstruction 0", 2, core.L2, func(c *Config) { c.EfConstruction = 0 }},
		{"efSearch 0", 2, core.L2, func(c *Config) { c.EfSearch = 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			tc.change(&cfg)
			if ix, err := New(tc.dim, tc.metric, cfg); err == nil || ix != nil {
				t.Errorf("got %v, %v; want nil and an error", ix, err)
			}
		})
	}
}

func TestInsertRejectsInvalidInput(t *testing.T) {
	ix := newTestIndex(t)
	if err := ix.Insert("a", []float32{1, 2}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		id   string
		vec  []float32
	}{
		{"blank id", "", []float32{1, 2}},
		{"duplicate id", "a", []float32{3, 4}},
		{"wrong dimension", "b", []float32{1, 2, 3}},
		{"NaN", "b", []float32{float32(math.NaN()), 0}},
		{"infinity", "b", []float32{float32(math.Inf(1)), 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := ix.Insert(tc.id, tc.vec); err == nil {
				t.Error("want an error")
			}
		})
	}
	if ix.Len() != 1 {
		t.Errorf("Len() = %d after rejected inserts, want 1", ix.Len())
	}
}

func TestSearchEdgeCases(t *testing.T) {
	ix := newTestIndex(t)
	got, err := ix.Search([]float32{0, 0}, 5)
	if err != nil || len(got) != 0 {
		t.Errorf("empty index: got %v, %v; want no results and no error", got, err)
	}

	for i, vec := range [][]float32{{1, 1}, {2, 2}, {0, 1}} {
		if err := ix.Insert(fmt.Sprint(i), vec); err != nil {
			t.Fatal(err)
		}
	}
	got, err = ix.Search([]float32{0, 0}, 10)
	want := []core.Result{{ID: "2", Distance: 1}, {ID: "0", Distance: core.L2([]float32{0, 0}, []float32{1, 1})}, {ID: "1", Distance: core.L2([]float32{0, 0}, []float32{2, 2})}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("k larger than Len: got %v, %v; want %v", got, err, want)
	}

	if _, err := ix.Search([]float32{0, 0}, 0); err == nil {
		t.Error("k=0: want error")
	}
	if _, err := ix.Search([]float32{0, 0, 0}, 1); err == nil {
		t.Error("wrong query dimension: want error")
	}
	if err := ix.SetEfSearch(0); err == nil {
		t.Error("SetEfSearch(0): want error")
	}
}

func TestSearchRecall(t *testing.T) {
	const k = 10
	vecs := randomVectors(2000, 16, 1)
	queries := randomVectors(100, 16, 2)
	for _, tc := range []struct {
		name   string
		metric core.Metric
	}{
		{"L2", core.L2},
		{"cosine", core.CosineDistance},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ix, c := build(t, vecs, tc.metric, DefaultConfig())
			var total float64
			for _, q := range queries {
				want, err := c.Search(q, k, tc.metric)
				if err != nil {
					t.Fatal(err)
				}
				got, err := ix.Search(q, k)
				if err != nil {
					t.Fatal(err)
				}
				if len(got) != k {
					t.Fatalf("got %d results, want %d", len(got), k)
				}
				total += recall(got, want)
			}
			t.Logf("recall@%d = %.3f", k, total/float64(len(queries)))
			if r := total / float64(len(queries)); r < 0.95 {
				t.Errorf("recall@%d = %.3f, want at least 0.95", k, r)
			}
		})
	}
}

func TestSearchByIDExcludesItself(t *testing.T) {
	vecs := randomVectors(300, 8, 6)
	vecs = append(vecs, slices.Clone(vecs[0])) // "300" ties with "0" and sorts after it
	ix, c := build(t, vecs, core.L2, DefaultConfig())

	for _, id := range []string{"0", "300", "42"} {
		want, err := c.SearchByID(id, 5, core.L2)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ix.SearchByID(id, 5)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("SearchByID(%s) = %v, want %v", id, got, want)
		}
	}

	if _, err := ix.SearchByID("missing", 5); err == nil {
		t.Error("unknown id: want error")
	}
	if _, err := ix.SearchByID("0", 0); err == nil {
		t.Error("k=0: want error")
	}
}

func TestSearchIsDeterministic(t *testing.T) {
	vecs := randomVectors(500, 8, 3)
	queries := randomVectors(20, 8, 4)
	cfg := DefaultConfig()
	cfg.M, cfg.EfConstruction, cfg.EfSearch = 4, 16, 8 // a small graph, so results depend on the levels

	a, _ := build(t, vecs, core.L2, cfg)
	b, _ := build(t, vecs, core.L2, cfg)
	for _, q := range queries {
		gotA, err := a.Search(q, 5)
		if err != nil {
			t.Fatal(err)
		}
		gotB, err := b.Search(q, 5)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(gotA, gotB) {
			t.Fatalf("same seed gave %v and %v", gotA, gotB)
		}
	}
}

// The recall test passes even with some broken graphs, so check the structure too.
func TestGraphInvariants(t *testing.T) {
	cfg := DefaultConfig()
	cfg.M = 4
	ix, _ := build(t, randomVectors(2000, 8, 7), core.L2, cfg)

	if ix.top == 0 {
		t.Error("every node is on layer 0")
	}
	perLayer := make([]int, ix.top+1)
	overM := false
	for n, layers := range ix.links {
		for l, links := range layers {
			perLayer[l]++
			if len(links) > ix.maxLinks(l) {
				t.Fatalf("node %d has %d links on layer %d, want at most %d", n, len(links), l, ix.maxLinks(l))
			}
			overM = overM || (l == 0 && len(links) > cfg.M)
			for _, m := range links {
				if int(m) == n || len(ix.links[m]) <= l {
					t.Fatalf("node %d links to %d on layer %d, which is itself or not on that layer", n, m, l)
				}
			}
		}
	}
	if !overM {
		t.Errorf("no node has more than M links on layer 0, want up to 2*M")
	}
	if perLayer[1] >= perLayer[0]/2 {
		t.Errorf("layer 1 has %d nodes and layer 0 has %d, want about 1/M as many", perLayer[1], perLayer[0])
	}
}

func TestConnectDropsFarthestLink(t *testing.T) {
	cfg := DefaultConfig()
	cfg.M = 2
	ix, err := New(1, core.L2, cfg)
	if err != nil {
		t.Fatal(err)
	}
	for i, x := range []float32{0, 10, 20, 30, 40, 1} {
		if err := ix.Insert(fmt.Sprint(i), []float32{x}); err != nil {
			t.Fatal(err)
		}
	}
	ix.links[0][0] = []int32{1, 2, 3, 4} // full: layer 0 keeps 2*M links
	ix.connect(0, 5, 0)
	if want := []int32{5, 1, 2, 3}; !slices.Equal(ix.links[0][0], want) {
		t.Errorf("links of node 0 = %v, want %v", ix.links[0][0], want)
	}
}

func TestConcurrentInsertAndSearch(t *testing.T) {
	vecs := randomVectors(400, 4, 5)
	ix, _ := build(t, vecs[:200], core.L2, DefaultConfig())

	var wg sync.WaitGroup
	for w := range 4 {
		wg.Go(func() {
			for i := 200 + w; i < len(vecs); i += 4 {
				if err := ix.Insert(fmt.Sprint(i), vecs[i]); err != nil {
					t.Error(err)
					return
				}
			}
		})
		wg.Go(func() {
			for i, q := range vecs[:50] {
				if _, err := ix.Search(q, 5); err != nil {
					t.Error(err)
					return
				}
				if _, err := ix.SearchByID(fmt.Sprint(i), 5); err != nil {
					t.Error(err)
					return
				}
				if err := ix.SetEfSearch(8 + i%3*32); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()
	if ix.Len() != len(vecs) {
		t.Errorf("Len() = %d, want %d", ix.Len(), len(vecs))
	}
}
