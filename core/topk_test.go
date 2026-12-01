package core

import (
	"fmt"
	"math/rand"
	"slices"
	"sort"
	"strconv"
	"testing"
)

// sortAll is how Search ranked before topK: sort every result and keep k.
func sortAll(results []Result, k int) []Result {
	results = slices.Clone(results)
	sort.Slice(results, func(i, j int) bool {
		if results[i].Distance == results[j].Distance {
			return results[i].ID < results[j].ID
		}
		return results[i].Distance < results[j].Distance
	})
	return results[:min(k, len(results))]
}

func TestTopKMatchesFullSort(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for _, n := range []int{0, 1, 2, 7, 100, 1000} {
		// IDs in random order and only 5 distances, so most results tie.
		perm := rng.Perm(n)
		results := make([]Result, n)
		for i := range results {
			results[i] = Result{ID: strconv.Itoa(perm[i]), Distance: float32(rng.Intn(5))}
		}
		for _, k := range []int{1, 3, n / 2, n, n + 5} {
			if k <= 0 {
				continue
			}
			top := newTopK(k, n)
			for _, r := range results {
				top.add(r)
			}
			got := top.sorted()
			if want := sortAll(results, k); got == nil || !slices.Equal(got, want) {
				t.Errorf("n=%d k=%d: got %v, want %v", n, k, got, want)
			}
		}
	}
}

func TestSearchMatchesFullSort(t *testing.T) {
	const n = 300
	rng := rand.New(rand.NewSource(3))
	c, err := NewCollection(2)
	if err != nil {
		t.Fatal(err)
	}
	// Small integer coordinates repeat vectors and distances, so ties are common.
	for _, i := range rng.Perm(n) {
		if err := c.Insert(strconv.Itoa(i), []float32{float32(rng.Intn(4)), float32(rng.Intn(4))}); err != nil {
			t.Fatal(err)
		}
	}
	ids := c.IDs()

	for _, metric := range []struct {
		name string
		fn   Metric
	}{{"L2", L2}, {"cosine", CosineDistance}, {"dot", DotProductDistance}} {
		for _, k := range []int{1, 10, n - 1, n, n + 10} {
			t.Run(fmt.Sprintf("%s/k=%d", metric.name, k), func(t *testing.T) {
				for _, id := range ids[:20] {
					query, _ := c.Get(id)
					var all, others []Result
					for _, other := range ids {
						vec, _ := c.Get(other)
						r := Result{ID: other, Distance: metric.fn(query, vec)}
						all = append(all, r)
						if other != id {
							others = append(others, r)
						}
					}

					want := sortAll(all, k)
					if got, err := c.Search(query, k, metric.fn); err != nil || !slices.Equal(got, want) {
						t.Fatalf("Search near %s = %v, %v; want %v", id, got, err, want)
					}
					for _, workers := range []int{1, 3, 8} {
						if got, err := c.SearchParallel(t.Context(), query, k, workers, metric.fn); err != nil || !slices.Equal(got, want) {
							t.Fatalf("SearchParallel near %s with %d workers = %v, %v; want %v", id, workers, got, err, want)
						}
					}
					want = sortAll(others, k)
					if got, err := c.SearchByID(id, k, metric.fn); err != nil || !slices.Equal(got, want) {
						t.Fatalf("SearchByID(%s) = %v, %v; want %v", id, got, err, want)
					}
				}
			})
		}
	}
}

// Encoded as JSON, a nil slice becomes null instead of [].
func TestSearchReturnsEmptySliceNotNil(t *testing.T) {
	c, err := NewCollection(2)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.Search([]float32{0, 0}, 3, L2); err != nil || got == nil || len(got) != 0 {
		t.Errorf("empty collection: got %#v, %v; want an empty slice", got, err)
	}
	if err := c.Insert("a", []float32{1, 1}); err != nil {
		t.Fatal(err)
	}
	if got, err := c.SearchByID("a", 3, L2); err != nil || got == nil || len(got) != 0 {
		t.Errorf("only item: got %#v, %v; want an empty slice", got, err)
	}
}
