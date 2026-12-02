package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gutsimoes/faro/core"
)

func TestHealth(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()

	newTestHandler(t).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

func newTestHandler(t *testing.T) http.Handler {
	t.Helper()
	c, err := core.NewCollection(2)
	if err != nil {
		t.Fatal(err)
	}
	return NewHandler(c)
}

func newSearchHandler(t *testing.T) http.Handler {
	t.Helper()
	h := newTestHandler(t)
	for _, body := range []string{
		`{"id":"a","vector":[10,0]}`,
		`{"id":"b","vector":[1,1]}`,
	} {
		if rec := postJSON(t, h, "/vectors", body); rec.Code != http.StatusCreated {
			t.Fatalf("setup insert %s: status = %d, body = %s", body, rec.Code, rec.Body)
		}
	}
	return h
}

func decodeSearch(t *testing.T, rec *httptest.ResponseRecorder) searchResponse {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body %s", rec.Code, http.StatusOK, rec.Body)
	}
	var resp searchResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return resp
}

func postJSON(t *testing.T, h http.Handler, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestInsert(t *testing.T) {
	tests := []struct {
		name string
		body string
		want int
	}{
		{"valid", `{"id":"a","vector":[1,2]}`, http.StatusCreated},
		{"duplicate id", `{"id":"existing","vector":[1,2]}`, http.StatusConflict},
		{"wrong dimension", `{"id":"a","vector":[1,2,3]}`, http.StatusBadRequest},
		{"malformed JSON", `{"id":`, http.StatusBadRequest},
		{"no vector", `{"id":"a"}`, http.StatusBadRequest},
		{"no id", `{"vector":[1,2]}`, http.StatusBadRequest},
		{"unknown field", `{"id":"a","vector":[1,2],"extra":0}`, http.StatusBadRequest},
		{"two objects", `{"id":"a","vector":[1,2]}{"id":"b","vector":[3,4]}`, http.StatusBadRequest},
		{"outside float32 range", `{"id":"a","vector":[1e40,2]}`, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newTestHandler(t)
			if rec := postJSON(t, h, "/vectors", `{"id":"existing","vector":[0,0]}`); rec.Code != http.StatusCreated {
				t.Fatalf("setup insert: status = %d, body = %s", rec.Code, rec.Body)
			}

			rec := postJSON(t, h, "/vectors", tt.body)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d; body = %s", rec.Code, tt.want, rec.Body)
			}
		})
	}
}

func TestRejectsWrongMethod(t *testing.T) {
	for _, path := range []string{"/vectors", "/search"} {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			rec := httptest.NewRecorder()
			newTestHandler(t).ServeHTTP(rec, req)

			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
			}
			if got := rec.Header().Get("Allow"); got != http.MethodPost {
				t.Errorf("Allow = %q, want %q", got, http.MethodPost)
			}
		})
	}
}

func TestInsertResponseBody(t *testing.T) {
	rec := postJSON(t, newTestHandler(t), "/vectors", `{"id":"a","vector":[1,2]}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusCreated, rec.Body)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want %q", got, "application/json")
	}

	var got insertResponse
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.ID != "a" {
		t.Errorf("id = %q, want %q", got.ID, "a")
	}
}

func TestSearchRanksByMetric(t *testing.T) {
	tests := []struct {
		metric string
		want   []string
	}{
		{"l2", []string{"b", "a"}},
		{"cosine", []string{"a", "b"}},
		{"dot", []string{"a", "b"}},
	}
	for _, tt := range tests {
		t.Run(tt.metric, func(t *testing.T) {
			body := `{"vector":[1,0],"k":2,"metric":"` + tt.metric + `"}`
			resp := decodeSearch(t, postJSON(t, newSearchHandler(t), "/search", body))

			var got []string
			for _, r := range resp.Results {
				got = append(got, r.ID)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("order = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSearchResponseBody(t *testing.T) {
	rec := postJSON(t, newSearchHandler(t), "/search", `{"vector":[1,0],"k":2,"metric":"l2"}`)
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want %q", got, "application/json")
	}

	got := decodeSearch(t, rec).Results
	want := []searchResult{{ID: "b", Distance: 1}, {ID: "a", Distance: 9}}
	if !slices.Equal(got, want) {
		t.Errorf("results = %v, want %v", got, want)
	}
}

func TestSearchKGreaterThanCollectionSize(t *testing.T) {
	tests := []struct {
		k    int
		want int
	}{
		{1, 1},
		{2, 2},
		{10, 2},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("k=%d", tt.k), func(t *testing.T) {
			body := fmt.Sprintf(`{"vector":[1,0],"k":%d,"metric":"l2"}`, tt.k)
			resp := decodeSearch(t, postJSON(t, newSearchHandler(t), "/search", body))

			if len(resp.Results) != tt.want {
				t.Errorf("len(results) = %d, want %d", len(resp.Results), tt.want)
			}
		})
	}
}

func TestSearchEmptyCollection(t *testing.T) {
	rec := postJSON(t, newTestHandler(t), "/search", `{"vector":[1,0],"k":5,"metric":"l2"}`)
	resp := decodeSearch(t, rec)
	if resp.Results == nil || len(resp.Results) != 0 {
		t.Errorf("results = %v, want an empty non-nil slice", resp.Results)
	}
}

func TestSearchRejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"missing metric", `{"vector":[1,0],"k":1}`},
		{"unknown metric", `{"vector":[1,0],"k":1,"metric":"cosin"}`},
		{"k zero", `{"vector":[1,0],"k":0,"metric":"l2"}`},
		{"wrong dimension", `{"vector":[1,0,0],"k":1,"metric":"l2"}`},
		{"negative k", `{"vector":[1,0],"k":-1,"metric":"l2"}`},
		{"no k", `{"vector":[1,0],"metric":"l2"}`},
		{"no vector", `{"k":1,"metric":"l2"}`},
		{"malformed JSON", `{"vector":[1,0],"k":1,"metric":"l2"`},
		{"unknown field", `{"vector":[1,0],"k":1,"metric":"l2","extra":0}`},
		{"L2 metric", `{"vector":[1,0],"k":1,"metric":"L2"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := postJSON(t, newSearchHandler(t), "/search", tt.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body)
			}
			var resp errorResponse
			if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil || resp.Error == "" {
				t.Errorf("error body = %s, want JSON body with a non-empty error message", rec.Body)
			}
		})
	}
}

func TestSearchInfiniteDistance(t *testing.T) {
	h := newTestHandler(t)
	if rec := postJSON(t, h, "/vectors", `{"id":"big","vector":[1e20,0]}`); rec.Code != http.StatusCreated {
		t.Fatalf("setup insert: status = %d, body = %s", rec.Code, rec.Body)
	}

	rec := postJSON(t, h, "/search", `{"vector":[0,0],"k":1,"metric":"l2"}`)
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d; body = %s", rec.Code, http.StatusInternalServerError, rec.Body)
	}
}

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestGetVector(t *testing.T) {
	h := newSearchHandler(t)

	rec := get(t, h, "/vectors/b")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body)
	}
	var got vectorResponse
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.ID != "b" || !slices.Equal(got.Vector, []float32{1, 1}) {
		t.Errorf("got %+v, want id b and vector [1,1]", got)
	}

	if rec := get(t, h, "/vectors/missing"); rec.Code != http.StatusNotFound {
		t.Errorf("missing id: status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestSearchByID(t *testing.T) {
	h := newSearchHandler(t)
	if rec := postJSON(t, h, "/vectors", `{"id":"c","vector":[9,1]}`); rec.Code != http.StatusCreated {
		t.Fatalf("setup insert: status = %d, body = %s", rec.Code, rec.Body)
	}

	resp := decodeSearch(t, postJSON(t, h, "/search", `{"id":"a","k":5,"metric":"l2"}`))
	var got []string
	for _, r := range resp.Results {
		got = append(got, r.ID)
	}
	if want := []string{"c", "b"}; !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v (without a itself)", got, want)
	}
}

func TestSearchByIDErrors(t *testing.T) {
	tests := []struct {
		name string
		body string
		want int
	}{
		{"missing id", `{"id":"missing","k":1,"metric":"l2"}`, http.StatusNotFound},
		{"id and vector", `{"id":"a","vector":[1,0],"k":1,"metric":"l2"}`, http.StatusBadRequest},
		{"neither id nor vector", `{"k":1,"metric":"l2"}`, http.StatusBadRequest},
		{"k zero", `{"id":"a","k":0,"metric":"l2"}`, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := postJSON(t, newSearchHandler(t), "/search", tt.body)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d; body = %s", rec.Code, tt.want, rec.Body)
			}
		})
	}
}
