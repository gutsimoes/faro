package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"time"

	"github.com/gutsimoes/faro/core"
	"github.com/gutsimoes/faro/dataset"
	"github.com/gutsimoes/faro/hnsw"
)

// runBench implements "faro bench": latency, QPS and recall@k on a SIFT-style dataset.
func runBench(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("bench", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	dir := flags.String("data", "", "directory NAME with NAME_base.fvecs, NAME_query.fvecs and NAME_groundtruth.ivecs (required)")
	numQueries := flags.Int("queries", 1000, "queries to run; 0 runs all")
	k := flags.Int("k", 10, "neighbors per query")
	workers := flags.Int("workers", runtime.NumCPU(), "goroutines for the parallel exact search")
	withHNSW := flags.Bool("hnsw", false, "also build an HNSW index and measure it")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *dir == "" {
		return errors.New("bench needs -data")
	}
	if *k <= 0 || *workers <= 0 || *numQueries < 0 {
		return errors.New("-k and -workers must be greater than 0 and -queries cannot be negative")
	}

	abs, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	name := filepath.Join(*dir, filepath.Base(abs))
	start := time.Now()
	// The small files first, so bad flags fail before loading a large base.
	queries, err := readVecsFile(name+"_query.fvecs", *numQueries, dataset.ReadFvecs)
	if err != nil {
		return err
	}
	truth, err := readVecsFile(name+"_groundtruth.ivecs", len(queries), dataset.ReadIvecs)
	if err != nil {
		return err
	}
	if len(truth) < len(queries) {
		return fmt.Errorf("%s_groundtruth.ivecs has %d rows for %d queries", name, len(truth), len(queries))
	}
	if *k > len(truth[0]) {
		return fmt.Errorf("k=%d is larger than the %d neighbors in the ground truth", *k, len(truth[0]))
	}
	c, err := loadBase(name + "_base.fvecs")
	if err != nil {
		return err
	}
	if len(queries[0]) != c.Dim() {
		return fmt.Errorf("%s_query.fvecs has dimension %d, but the base has %d", name, len(queries[0]), c.Dim())
	}
	fmt.Fprintf(out, "%d base vectors of dimension %d, %d queries, k=%d, loaded in %v\n\n",
		c.Len(), c.Dim(), len(queries), *k, time.Since(start).Round(time.Millisecond))

	type method struct {
		name   string
		search func([]float32) ([]core.Result, error)
	}
	methods := []method{
		{"Exact, sequential", func(q []float32) ([]core.Result, error) { return c.Search(q, *k, core.L2) }},
		{fmt.Sprintf("Exact, %d workers", *workers), func(q []float32) ([]core.Result, error) {
			return c.SearchParallel(context.Background(), q, *k, *workers, core.L2)
		}},
	}
	var note string
	if *withHNSW {
		start := time.Now()
		ix, err := buildIndex(c, core.L2)
		if err != nil {
			return err
		}
		cfg := hnsw.DefaultConfig()
		note = fmt.Sprintf("HNSW with M=%d and efConstruction=%d built in %v\n",
			cfg.M, cfg.EfConstruction, time.Since(start).Round(time.Millisecond))
		methods = append(methods, method{fmt.Sprintf("HNSW, efSearch=%d", cfg.EfSearch),
			func(q []float32) ([]core.Result, error) { return ix.Search(q, *k) }})
	}

	fmt.Fprintf(out, "| Search | p50 | p95 | QPS | Recall@%d |\n", *k)
	fmt.Fprintln(out, "| --- | ---: | ---: | ---: | ---: |")
	for _, m := range methods {
		// Start each method with garbage collected and warm caches, so the first one is not penalized.
		runtime.GC()
		for _, q := range queries[:min(10, len(queries))] {
			if _, err := m.search(q); err != nil {
				return err
			}
		}
		latencies := make([]time.Duration, len(queries))
		var total time.Duration
		var recall float64
		for i, q := range queries {
			start := clock()
			results, err := m.search(q)
			latencies[i] = sinceClock(start)
			if err != nil {
				return err
			}
			total += latencies[i]
			recall += recallAt(results, truth[i], *k)
		}
		slices.Sort(latencies)
		fmt.Fprintf(out, "| %s | %s | %s | %.1f | %.4f |\n", m.name, ms(percentile(latencies, 50)), ms(percentile(latencies, 95)),
			float64(len(queries))/total.Seconds(), recall/float64(len(queries)))
	}

	fmt.Fprint(out, "\n"+note)
	fmt.Fprintf(out, "%s %s/%s, %d CPUs, GOMAXPROCS=%d\n", runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), runtime.GOMAXPROCS(0))
	return nil
}

// loadBase reads the base vectors into a collection, with each vector's position as its ID.
// The slices read from the file become garbage when it returns; for SIFT1M they are 512 MB.
func loadBase(path string) (*core.Collection, error) {
	base, err := readVecsFile(path, 0, dataset.ReadFvecs)
	if err != nil {
		return nil, err
	}
	c, err := core.NewCollection(len(base[0]))
	if err != nil {
		return nil, err
	}
	for i, vec := range base {
		if err := c.Insert(strconv.Itoa(i), vec); err != nil {
			return nil, fmt.Errorf("%s: vector %d: %w", path, i, err)
		}
	}
	return c, nil
}

func readVecsFile[T any](path string, limit int, read func(io.Reader, int) ([][]T, error)) ([][]T, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	vecs, err := read(f, limit)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return vecs, nil
}

// recallAt returns the share of the true k nearest neighbors found in results.
func recallAt(results []core.Result, truth []int32, k int) float64 {
	found := 0
	for _, id := range truth[:k] {
		s := strconv.Itoa(int(id))
		if slices.ContainsFunc(results, func(r core.Result) bool { return r.ID == s }) {
			found++
		}
	}
	return float64(found) / float64(k)
}

// percentile uses the nearest-rank method on sorted values.
func percentile(sorted []time.Duration, p int) time.Duration {
	return sorted[max((len(sorted)*p+99)/100-1, 0)]
}

func ms(d time.Duration) string {
	return fmt.Sprintf("%.3f ms", float64(d)/float64(time.Millisecond))
}
