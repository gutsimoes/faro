package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

func TestInsertRejectsWrongMethod(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/vectors", nil)
	rec := httptest.NewRecorder()

	newTestHandler(t).ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
	if got := rec.Header().Get("Allow"); got != http.MethodPost {
		t.Errorf("Allow = %q, want %q", got, "POST")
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
