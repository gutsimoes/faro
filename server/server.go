package server

import (
	"encoding/json"
	"net/http"

	"github.com/gutsimoes/faro/core"
)

func NewHandler(c *core.Collection) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", handleHealth)
	mux.HandleFunc("POST /vectors", handleInsert(c))
	//	mux.HandleFunc("POST /search", handleSearch(c))
	return mux
}

func handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

func handleInsert(c *core.Collection) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not implemented", http.StatusNotImplemented)
	}
}
