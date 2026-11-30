package server

import (
	"net/http"
	"net/http/httptest"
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
