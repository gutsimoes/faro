package main

import (
	"bytes"
	"encoding/binary"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gutsimoes/faro/core"
)

// writeVecs writes vectors in the .fvecs/.ivecs layout: an int32 length, then the values.
func writeVecs[T float32 | int32](t *testing.T, path string, vecs [][]T) {
	t.Helper()
	var buf bytes.Buffer
	for _, vec := range vecs {
		binary.Write(&buf, binary.LittleEndian, int32(len(vec)))
		binary.Write(&buf, binary.LittleEndian, vec)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

// tinySIFT writes a small dataset named like SIFT, with ground truth found by brute force.
func tinySIFT(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "tiny")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewPCG(1, 0))
	random := func(n int) [][]float32 {
		vecs := make([][]float32, n)
		for i := range vecs {
			vecs[i] = []float32{rng.Float32(), rng.Float32(), rng.Float32(), rng.Float32()}
		}
		return vecs
	}
	base, queries := random(300), random(20)
	truth := make([][]int32, len(queries))
	for i, q := range queries {
		ids := make([]int32, len(base))
		for j := range ids {
			ids[j] = int32(j)
		}
		slices.SortFunc(ids, func(a, b int32) int {
			da, db := core.L2(q, base[a]), core.L2(q, base[b])
			if da != db {
				if da < db {
					return -1
				}
				return 1
			}
			return int(a - b)
		})
		truth[i] = ids[:20]
	}
	writeVecs(t, filepath.Join(dir, "tiny_base.fvecs"), base)
	writeVecs(t, filepath.Join(dir, "tiny_query.fvecs"), queries)
	writeVecs(t, filepath.Join(dir, "tiny_groundtruth.ivecs"), truth)
	return dir
}

func TestBench(t *testing.T) {
	dir := tinySIFT(t)
	var out bytes.Buffer
	if err := runBench([]string{"-data", dir, "-queries", "15", "-k", "10", "-workers", "3", "-hnsw"}, &out); err != nil {
		t.Fatalf("bench: %v", err)
	}
	got := out.String()
	for _, want := range []string{
		"300 base vectors of dimension 4, 15 queries, k=10",
		"| Search | p50 | p95 | QPS | Recall@10 |",
		"| Exact, sequential |",
		"| Exact, 3 workers |",
		"| HNSW, efSearch=64 |",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output does not contain %q:\n%s", want, got)
		}
	}
	// Exact search must agree with the brute-force ground truth.
	for _, line := range strings.Split(got, "\n") {
		if strings.HasPrefix(line, "| Exact") && !strings.HasSuffix(line, "| 1.0000 |") {
			t.Errorf("exact recall is not 1: %s", line)
		}
	}
}

func TestBenchRejectsBadInput(t *testing.T) {
	dir := tinySIFT(t)
	// Copies of the dataset with a broken query or ground truth file.
	broken := func(write func(dir string)) string {
		t.Helper()
		other := filepath.Join(t.TempDir(), "tiny")
		if err := os.CopyFS(other, os.DirFS(dir)); err != nil {
			t.Fatal(err)
		}
		write(other)
		return other
	}
	wrongDim := broken(func(d string) {
		writeVecs(t, filepath.Join(d, "tiny_query.fvecs"), [][]float32{{1, 2, 3}})
	})
	fewRows := broken(func(d string) {
		writeVecs(t, filepath.Join(d, "tiny_groundtruth.ivecs"), [][]int32{{0, 1}})
	})

	for _, tc := range []struct {
		name, want string
		args       []string
	}{
		{"no data", "needs -data", []string{}},
		{"missing directory", "nope_query.fvecs", []string{"-data", filepath.Join(dir, "nope")}},
		{"k 0", "must be greater than 0", []string{"-data", dir, "-k", "0"}},
		{"k above ground truth", "k=21 is larger than the 20 neighbors", []string{"-data", dir, "-k", "21"}},
		{"workers 0", "must be greater than 0", []string{"-data", dir, "-workers", "0"}},
		{"negative queries", "cannot be negative", []string{"-data", dir, "-queries", "-1"}},
		{"query dimension", "tiny_query.fvecs has dimension 3, but the base has 4", []string{"-data", wrongDim}},
		{"short ground truth", "has 1 rows for 20 queries", []string{"-data", fewRows, "-queries", "0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := runBench(tc.args, &bytes.Buffer{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want an error containing %q", err, tc.want)
			}
		})
	}
}

func TestBenchCurrentDirectory(t *testing.T) {
	t.Chdir(tinySIFT(t))
	if err := runBench([]string{"-data", ".", "-queries", "2", "-k", "1"}, &bytes.Buffer{}); err != nil {
		t.Error(err)
	}
}

func TestRecallAt(t *testing.T) {
	results := []core.Result{{ID: "4"}, {ID: "7"}, {ID: "1"}}
	for _, tc := range []struct {
		truth []int32
		k     int
		want  float64
	}{
		{[]int32{4, 7, 1, 9}, 3, 1},
		{[]int32{7, 2, 4, 1}, 3, 2.0 / 3},
		{[]int32{2, 3}, 2, 0},
		{[]int32{4, 9}, 1, 1},
	} {
		if got := recallAt(results, tc.truth, tc.k); got != tc.want {
			t.Errorf("recallAt(%v, k=%d) = %v, want %v", tc.truth, tc.k, got, tc.want)
		}
	}
}

func TestPercentile(t *testing.T) {
	var sorted []time.Duration
	for i := 1; i <= 20; i++ {
		sorted = append(sorted, time.Duration(i))
	}
	// Nearest rank: the smallest value with at least p% of the values at or below it.
	if got := percentile(sorted, 50); got != 10 {
		t.Errorf("p50 = %v, want 10", got)
	}
	if got := percentile(sorted, 95); got != 19 {
		t.Errorf("p95 = %v, want 19", got)
	}
	if got := percentile(sorted[:1], 95); got != 1 {
		t.Errorf("p95 of one value = %v, want 1", got)
	}
}

// TestBenchSIFTSmall checks exact search against the published ground truth.
func TestBenchSIFTSmall(t *testing.T) {
	dir := filepath.Join("..", "..", "data", "siftsmall")
	if _, err := os.Stat(dir); err != nil {
		t.Skip("data/siftsmall not found (see the README):", err)
	}
	var out bytes.Buffer
	if err := runBench([]string{"-data", dir, "-queries", "0", "-k", "100", "-workers", "2"}, &out); err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.HasPrefix(line, "| Exact") && !strings.HasSuffix(line, "| 1.0000 |") {
			t.Errorf("exact recall@100 is not 1: %s", line)
		}
	}
}
