package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/gutsimoes/faro/core"
)

type insertRequest struct {
	ID     string    `json:"id"`
	Vector []float32 `json:"vector"`
}

type insertResponse struct {
	ID string `json:"id"`
}

type errorResponse struct {
	Error string `json:"error"`
}

type searchRequest struct {
	ID     string    `json:"id"`
	Vector []float32 `json:"vector"`
	K      int       `json:"k"`
	Metric string    `json:"metric"`
}

type vectorResponse struct {
	ID     string    `json:"id"`
	Vector []float32 `json:"vector"`
}

type searchResult struct {
	ID       string  `json:"id"`
	Distance float32 `json:"distance"`
}

type searchResponse struct {
	Results []searchResult `json:"results"`
}

var metrics = map[string]core.Metric{
	"l2":     core.L2,
	"cosine": core.CosineDistance,
	"dot":    core.DotProductDistance,
}

const maxBodyBytes = 1 << 20 // 1 MiB

func writeJSON(w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"error":"internal server error"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(body)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, errorResponse{Error: msg})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	if err := dec.Decode(v); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errors.New("body must contain a single JSON object")
	}
	return nil
}

func NewHandler(c *core.Collection) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", handleHealth)
	mux.HandleFunc("POST /vectors", handleInsert(c))
	mux.HandleFunc("GET /vectors/{id}", handleGet(c))
	mux.HandleFunc("POST /search", handleSearch(c))
	return mux
}

func handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

func handleInsert(c *core.Collection) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req insertRequest
		if err := decodeJSON(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
			return
		}

		err := c.Insert(req.ID, req.Vector)
		switch {
		case errors.Is(err, core.ErrDuplicateID):
			writeError(w, http.StatusConflict, err.Error())
			return
		case err != nil:
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}

		writeJSON(w, http.StatusCreated, insertResponse{ID: req.ID})
	}
}

func handleGet(c *core.Collection) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		vec, found := c.Get(id)
		if !found {
			writeError(w, http.StatusNotFound, fmt.Sprintf("id %q not found", id))
			return
		}
		writeJSON(w, http.StatusOK, vectorResponse{ID: id, Vector: vec})
	}
}

func handleSearch(c *core.Collection) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req searchRequest
		if err := decodeJSON(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
			return
		}

		metric, ok := metrics[req.Metric]
		if !ok && req.Metric == "" {
			writeError(w, http.StatusBadRequest, "metric is required")
			return
		}
		if !ok {
			writeError(w, http.StatusBadRequest, "unknown metric: "+req.Metric+"; valid metrics are "+strings.Join(slices.Sorted(maps.Keys(metrics)), ", "))
			return
		}

		var results []core.Result
		var err error
		switch {
		case req.ID != "" && req.Vector != nil:
			writeError(w, http.StatusBadRequest, "send either id or vector, not both")
			return
		case req.ID != "":
			results, err = c.SearchByID(req.ID, req.K, metric)
		case req.Vector != nil:
			results, err = c.Search(req.Vector, req.K, metric)
		default:
			writeError(w, http.StatusBadRequest, "send either id or vector")
			return
		}
		switch {
		case errors.Is(err, core.ErrNotFound):
			writeError(w, http.StatusNotFound, err.Error())
			return
		case err != nil:
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}

		resp := searchResponse{Results: make([]searchResult, len(results))}
		for i, res := range results {
			resp.Results[i] = searchResult{ID: res.ID, Distance: res.Distance}
		}
		writeJSON(w, http.StatusOK, resp)
	}
}
