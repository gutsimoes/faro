package core

import (
	"math"
	"slices"
	"testing"
)

func newTestCollection(t *testing.T) *Collection {
	t.Helper()
	c, err := NewCollection(2)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNewCollectionRejectsBadDimension(t *testing.T) {
	for _, dim := range []int{0, -1} {
		if _, err := NewCollection(dim); err == nil {
			t.Errorf("NewCollection(%d) = nil error, want error", dim)
		}
	}
}

func TestInsertRejectsInvalidInput(t *testing.T) {
	c := newTestCollection(t)
	if err := c.Insert("a", []float32{1, 2}); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		id   string
		vec  []float32
	}{
		{"empty id", "", []float32{1, 2}},
		{"duplicate id", "a", []float32{3, 4}},
		{"wrong dimension", "b", []float32{1, 2, 3}},
		{"NaN", "c", []float32{float32(math.NaN()), 0}},
		{"Inf", "d", []float32{float32(math.Inf(1)), 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := c.Insert(tt.id, tt.vec); err == nil {
				t.Error("want error, got nil")
			}
		})
	}
	if c.Len() != 1 {
		t.Errorf("Len() = %d after rejected inserts, want 1", c.Len())
	}
}

func TestInsertCopiesVector(t *testing.T) {
	c := newTestCollection(t)
	vec := []float32{1, 1}
	if err := c.Insert("a", vec); err != nil {
		t.Fatal(err)
	}
	vec[0] = 100 // changing the caller's slice must not change the stored vector

	got, err := c.Search([]float32{1, 1}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Distance != 0 {
		t.Errorf("distance = %v, want 0", got[0].Distance)
	}
}

func TestGetReturnsCopy(t *testing.T) {
	c := newTestCollection(t)
	if err := c.Insert("a", []float32{1, 2}); err != nil {
		t.Fatal(err)
	}
	want := []float32{3, 4}
	if err := c.Insert("b", want); err != nil {
		t.Fatal(err)
	}

	vec, found := c.Get("b")
	if !found || !slices.Equal(vec, want) {
		t.Fatalf("Get(b) = %v, %t; want %v, true", vec, found, want)
	}
	vec[0] = 100
	stored, found := c.Get("b")
	if !found || !slices.Equal(stored, want) {
		t.Errorf("Get(b) after modifying returned vector = %v, %t; want %v, true", stored, found, want)
	}
}

func TestGetMissingID(t *testing.T) {
	c := newTestCollection(t)
	if err := c.Insert("a", []float32{1, 2}); err != nil {
		t.Fatal(err)
	}
	if vec, found := c.Get("missing"); vec != nil || found {
		t.Errorf("Get(missing) = %v, %t; want nil, false", vec, found)
	}
}

func TestSearchOrdersByDistance(t *testing.T) {
	c := newTestCollection(t)
	for id, vec := range map[string][]float32{
		"origin": {0, 0},
		"near":   {1, 1},
		"middle": {3, 4},
		"far":    {10, 10},
	} {
		if err := c.Insert(id, vec); err != nil {
			t.Fatal(err)
		}
	}

	got, err := c.Search([]float32{0, 0}, 3)
	if err != nil {
		t.Fatal(err)
	}
	wantIDs := []string{"origin", "near", "middle"}
	if len(got) != len(wantIDs) {
		t.Fatalf("got %d results, want %d", len(got), len(wantIDs))
	}
	for i, id := range wantIDs {
		if got[i].ID != id {
			t.Errorf("result %d = %q, want %q", i, got[i].ID, id)
		}
	}
	if got[2].Distance != 5 {
		t.Errorf("distance to middle = %v, want 5", got[2].Distance)
	}
}

func TestSearchBreaksTiesByID(t *testing.T) {
	c := newTestCollection(t)
	for _, id := range []string{"b", "c", "a"} {
		if err := c.Insert(id, []float32{1, 0}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := c.Search([]float32{0, 0}, 3)
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"a", "b", "c"} {
		if got[i].ID != id {
			t.Errorf("result %d = %q, want %q", i, got[i].ID, id)
		}
	}
}

func TestSearchEdgeCases(t *testing.T) {
	c := newTestCollection(t)

	got, err := c.Search([]float32{0, 0}, 5)
	if err != nil || len(got) != 0 {
		t.Errorf("empty collection: got %v, %v; want no results and no error", got, err)
	}

	if err := c.Insert("a", []float32{1, 1}); err != nil {
		t.Fatal(err)
	}
	got, err = c.Search([]float32{0, 0}, 10)
	if err != nil || len(got) != 1 {
		t.Errorf("k larger than Len: got %v, %v; want 1 result", got, err)
	}

	if _, err := c.Search([]float32{0, 0}, 0); err == nil {
		t.Error("k=0: want error")
	}
	if _, err := c.Search([]float32{0, 0, 0}, 1); err == nil {
		t.Error("wrong query dimension: want error")
	}
}

func TestL2(t *testing.T) {
	if got := L2([]float32{0, 0}, []float32{3, 4}); got != 5 {
		t.Errorf("L2 = %v, want 5", got)
	}
	if got := L2([]float32{1, 2, 3}, []float32{1, 2, 3}); got != 0 {
		t.Errorf("L2 of equal vectors = %v, want 0", got)
	}
}

func TestSearchWithMetric(t *testing.T) {
	c := newTestCollection(t)
	for id, vec := range map[string][]float32{
		"long":  {10, 0},   // closest by dot product
		"short": {1, 0.05}, // closest by L2 and by angle
		"diag":  {3, 3},
	} {
		if err := c.Insert(id, vec); err != nil {
			t.Fatal(err)
		}
	}
	query := []float32{1, 0.1}

	for _, tc := range []struct {
		name   string
		metric Metric
		want   []string
	}{
		{"L2", L2, []string{"short", "diag", "long"}},
		{"cosine", CosineDistance, []string{"short", "long", "diag"}},
		{"dot product", DotProductDistance, []string{"long", "diag", "short"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := c.SearchWithMetric(query, 3, tc.metric)
			if err != nil {
				t.Fatal(err)
			}
			if ids := resultIDs(got); !slices.Equal(ids, tc.want) {
				t.Errorf("SearchWithMetric = %v, want %v", ids, tc.want)
			}
		})
	}

	if _, err := c.SearchWithMetric(query, 1, nil); err == nil {
		t.Error("nil metric: want error")
	}
}

func TestSearchUsesL2(t *testing.T) {
	c := newTestCollection(t)
	// "far" points the same way as the query, so cosine would rank it first.
	if err := c.Insert("far", []float32{10, 0}); err != nil {
		t.Fatal(err)
	}
	if err := c.Insert("near", []float32{0, 1}); err != nil {
		t.Fatal(err)
	}
	got, err := c.Search([]float32{1, 0}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if ids := resultIDs(got); !slices.Equal(ids, []string{"near", "far"}) {
		t.Errorf("Search = %v, want [near far]", ids)
	}
}

func TestSearchByIDExcludesItself(t *testing.T) {
	c := newTestCollection(t)
	for _, item := range []struct {
		id  string
		vec []float32
	}{
		{"king", []float32{1, 1}},
		{"a-copy", []float32{1, 1}}, // same vector, sorts before "king" on ties
		{"queen", []float32{1, 0.9}},
		{"car", []float32{-1, 0}},
	} {
		if err := c.Insert(item.id, item.vec); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		k    int
		want []string
	}{
		{1, []string{"a-copy"}},
		{2, []string{"a-copy", "queen"}},
		{10, []string{"a-copy", "queen", "car"}},
	} {
		got, err := c.SearchByID("king", tc.k, CosineDistance)
		if err != nil {
			t.Fatal(err)
		}
		if ids := resultIDs(got); !slices.Equal(ids, tc.want) {
			t.Errorf("SearchByID(king, %d) = %v, want %v", tc.k, ids, tc.want)
		}
	}
}

func TestSearchByIDRejectsInvalidInput(t *testing.T) {
	c := newTestCollection(t)
	if err := c.Insert("a", []float32{1, 2}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		id     string
		k      int
		metric Metric
	}{
		{"unknown id", "missing", 1, L2},
		{"k=0", "a", 0, L2},
		{"nil metric", "a", 1, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := c.SearchByID(tc.id, tc.k, tc.metric); err == nil || got != nil {
				t.Errorf("got %v, %v; want nil results and an error", got, err)
			}
		})
	}

	got, err := c.SearchByID("a", 5, L2)
	if err != nil || len(got) != 0 {
		t.Errorf("only item: got %v, %v; want no results and no error", got, err)
	}
}

func resultIDs(results []Result) []string {
	ids := make([]string, len(results))
	for i, r := range results {
		ids[i] = r.ID
	}
	return ids
}
