// Package hnsw implements an HNSW graph for approximate nearest neighbor search.
package hnsw

import (
	"cmp"
	"container/heap"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"

	"github.com/gutsimoes/faro/core"
)

// Config holds the index parameters.
type Config struct {
	M              int    // links per node; layer 0 keeps up to 2*M
	EfConstruction int    // candidates kept while inserting
	EfSearch       int    // candidates kept while searching
	Seed           uint64 // seeds the level of each node
}

// DefaultConfig returns M=16, EfConstruction=200, EfSearch=64 and Seed=1.
func DefaultConfig() Config {
	return Config{M: 16, EfConstruction: 200, EfSearch: 64, Seed: 1}
}

// Index is an HNSW graph. Searches can run concurrently; Insert locks the whole index.
type Index struct {
	mu     sync.RWMutex
	dim    int
	metric core.Metric
	cfg    Config
	ml     float64
	rng    *rand.PCG
	data   []float32
	ids    []string
	pos    map[string]int32
	links  [][][]int32 // links[node][layer]
	entry  int32
	top    int // layer of entry, -1 while empty
}

type candidate struct {
	node int32
	dist float32
}

// New returns an empty index for vectors of length dim.
func New(dim int, metric core.Metric, cfg Config) (*Index, error) {
	if dim <= 0 {
		return nil, fmt.Errorf("dimension must be greater than 0, got %d", dim)
	}
	if metric == nil {
		return nil, fmt.Errorf("metric cannot be nil")
	}
	if cfg.M < 2 {
		return nil, fmt.Errorf("M must be at least 2, got %d", cfg.M)
	}
	if cfg.EfConstruction <= 0 {
		return nil, fmt.Errorf("efConstruction must be greater than 0, got %d", cfg.EfConstruction)
	}
	if cfg.EfSearch <= 0 {
		return nil, fmt.Errorf("efSearch must be greater than 0, got %d", cfg.EfSearch)
	}
	return &Index{
		dim:    dim,
		metric: metric,
		cfg:    cfg,
		ml:     1 / math.Log(float64(cfg.M)),
		rng:    rand.NewPCG(cfg.Seed, 0),
		pos:    make(map[string]int32),
		top:    -1,
	}, nil
}

// Len returns the number of vectors in the index.
func (ix *Index) Len() int {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return len(ix.ids)
}

// SetEfSearch changes how many candidates later searches keep.
func (ix *Index) SetEfSearch(ef int) error {
	if ef <= 0 {
		return fmt.Errorf("efSearch must be greater than 0, got %d", ef)
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.cfg.EfSearch = ef
	return nil
}

// Insert adds a copy of vec under id. It rejects the same input as core.Collection.Insert.
func (ix *Index) Insert(id string, vec []float32) error {
	if id == "" {
		return fmt.Errorf("id cannot be blank")
	}
	if err := ix.validate(vec); err != nil {
		return err
	}

	ix.mu.Lock()
	defer ix.mu.Unlock()

	if _, exists := ix.pos[id]; exists {
		return fmt.Errorf("id %q already exists", id)
	}
	node := int32(len(ix.ids))
	ix.pos[id] = node
	ix.ids = append(ix.ids, id)
	ix.data = append(ix.data, vec...)
	q := ix.vector(node)

	level := ix.randomLevel()
	ix.links = append(ix.links, make([][]int32, level+1))
	if ix.top < 0 {
		ix.entry, ix.top = node, level
		return nil
	}

	ep := ix.entry
	for l := ix.top; l > level; l-- {
		ep = ix.greedy(q, ep, l)
	}
	for l := min(level, ix.top); l >= 0; l-- {
		found := ix.searchLayer(q, ep, ix.cfg.EfConstruction, l)
		neighbors := make([]int32, 0, ix.cfg.M)
		for _, c := range found[:min(ix.cfg.M, len(found))] {
			neighbors = append(neighbors, c.node)
			ix.connect(c.node, node, l)
		}
		ix.links[node][l] = neighbors
		ep = found[0].node
	}
	if level > ix.top {
		ix.entry, ix.top = node, level
	}
	return nil
}

// Search returns up to k approximate nearest neighbors of query, ordered like core.Collection.Search.
func (ix *Index) Search(query []float32, k int) ([]core.Result, error) {
	if k <= 0 {
		return nil, fmt.Errorf("k must be greater than 0, got %d", k)
	}
	if err := ix.validate(query); err != nil {
		return nil, err
	}

	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return ix.search(query, k), nil
}

// SearchByID returns up to k approximate neighbors of the vector stored under id, excluding id itself.
func (ix *Index) SearchByID(id string, k int) ([]core.Result, error) {
	ix.mu.RLock()
	defer ix.mu.RUnlock()

	node, exists := ix.pos[id]
	if !exists {
		return nil, fmt.Errorf("id %q not found", id)
	}
	if k <= 0 {
		return nil, fmt.Errorf("k must be greater than 0, got %d", k)
	}
	// One extra result, since the item itself is usually the first.
	results := ix.search(ix.vector(node), k+1)
	results = slices.DeleteFunc(results, func(r core.Result) bool { return r.ID == id })
	return results[:min(k, len(results))], nil
}

// search needs the caller to hold at least the read lock.
func (ix *Index) search(query []float32, k int) []core.Result {
	if ix.top < 0 {
		return []core.Result{}
	}
	ep := ix.entry
	for l := ix.top; l > 0; l-- {
		ep = ix.greedy(query, ep, l)
	}
	found := ix.searchLayer(query, ep, max(ix.cfg.EfSearch, k), 0)

	results := make([]core.Result, len(found))
	for i, c := range found {
		results[i] = core.Result{ID: ix.ids[c.node], Distance: c.dist}
	}
	slices.SortFunc(results, func(a, b core.Result) int {
		return cmp.Or(cmp.Compare(a.Distance, b.Distance), strings.Compare(a.ID, b.ID))
	})
	return results[:min(k, len(results))]
}

func (ix *Index) vector(node int32) []float32 {
	i := int(node) * ix.dim
	return ix.data[i : i+ix.dim]
}

// randomLevel draws floor(-ln(u) * ml), so each layer has about 1/M of the nodes below it.
func (ix *Index) randomLevel() int {
	u := 1 - float64(ix.rng.Uint64()>>11)/(1<<53) // in (0, 1], so the log is finite
	return int(-math.Log(u) * ix.ml)
}

func (ix *Index) maxLinks(layer int) int {
	if layer == 0 {
		return 2 * ix.cfg.M
	}
	return ix.cfg.M
}

// greedy walks layer to the closest node it can reach from ep.
func (ix *Index) greedy(q []float32, ep int32, layer int) int32 {
	best, bestDist := ep, ix.metric(q, ix.vector(ep))
	for changed := true; changed; {
		changed = false
		for _, n := range ix.links[best][layer] {
			if d := ix.metric(q, ix.vector(n)); d < bestDist {
				best, bestDist, changed = n, d, true
			}
		}
	}
	return best
}

// searchLayer returns up to ef nodes of layer close to q, nearest first.
func (ix *Index) searchLayer(q []float32, ep int32, ef, layer int) []candidate {
	start := candidate{ep, ix.metric(q, ix.vector(ep))}
	visited := map[int32]bool{ep: true}
	candidates := &queue{items: []candidate{start}}
	found := &queue{items: []candidate{start}, far: true}

	for candidates.Len() > 0 {
		c := heap.Pop(candidates).(candidate)
		if c.dist > found.items[0].dist {
			break // everything left is farther than the worst result
		}
		for _, n := range ix.links[c.node][layer] {
			if visited[n] {
				continue
			}
			visited[n] = true
			d := ix.metric(q, ix.vector(n))
			if found.Len() < ef || d < found.items[0].dist {
				heap.Push(candidates, candidate{n, d})
				heap.Push(found, candidate{n, d})
				if found.Len() > ef {
					heap.Pop(found)
				}
			}
		}
	}
	slices.SortFunc(found.items, byDistance)
	return found.items
}

// connect adds a link from -> to on layer, dropping the farthest links when from has too many.
func (ix *Index) connect(from, to int32, layer int) {
	links := append(ix.links[from][layer], to)
	if len(links) > ix.maxLinks(layer) {
		q := ix.vector(from)
		byDist := make([]candidate, len(links))
		for i, n := range links {
			byDist[i] = candidate{n, ix.metric(q, ix.vector(n))}
		}
		slices.SortFunc(byDist, byDistance)
		links = links[:0]
		for _, c := range byDist[:ix.maxLinks(layer)] {
			links = append(links, c.node)
		}
	}
	ix.links[from][layer] = links
}

func byDistance(a, b candidate) int {
	return cmp.Or(cmp.Compare(a.dist, b.dist), cmp.Compare(a.node, b.node))
}

func (ix *Index) validate(vec []float32) error {
	if len(vec) != ix.dim {
		return fmt.Errorf("expected %d dimensions, got %d", ix.dim, len(vec))
	}
	for _, v := range vec {
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("values must be finite")
		}
	}
	return nil
}

// queue is a heap of candidates with the nearest on top, or the farthest if far is set.
type queue struct {
	items []candidate
	far   bool
}

func (q *queue) Len() int { return len(q.items) }

func (q *queue) Less(i, j int) bool {
	if q.far {
		return q.items[i].dist > q.items[j].dist
	}
	return q.items[i].dist < q.items[j].dist
}

func (q *queue) Swap(i, j int) { q.items[i], q.items[j] = q.items[j], q.items[i] }

func (q *queue) Push(x any) { q.items = append(q.items, x.(candidate)) }

func (q *queue) Pop() any {
	last := q.items[len(q.items)-1]
	q.items = q.items[:len(q.items)-1]
	return last
}
