package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gutsimoes/faro/core"
	"github.com/gutsimoes/faro/server"
)

func TestSnapshotRoundTripOnShutdown(t *testing.T) {
	snapshotPath := filepath.Join(t.TempDir(), "vectors.faro")
	var startupLog bytes.Buffer
	col, err := loadServerCollection("", snapshotPath, 0, 2, true, &startupLog)
	if err != nil {
		t.Fatal(err)
	}
	if col.Len() != 0 {
		t.Fatalf("new collection has %d vectors, want 0", col.Len())
	}

	first := startSnapshotTestServer(t, col, snapshotPath, io.Discard)
	insertTestVector(t, first.address, "z", []float32{1, 0})
	insertTestVector(t, first.address, "a", []float32{-1, 0})
	insertTestVector(t, first.address, "m", []float32{0, 2})
	before := searchTestServer(t, first.address, []float32{0, 0}, 3)
	if got, want := resultIDs(before), []string{"a", "z", "m"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("initial search IDs = %v, want %v", got, want)
	}
	first.stop(t)

	var loadLog bytes.Buffer
	restored, err := loadServerCollection("", snapshotPath, 0, 2, true, &loadLog)
	if err != nil {
		t.Fatal(err)
	}
	if got := loadLog.String(); !strings.Contains(got, "loaded 3 vectors (dim 2) in ") ||
		!strings.Contains(got, "exact search has no separate index build") {
		t.Fatalf("startup log = %q; want vector-load timing and exact-search note", got)
	}

	second := startSnapshotTestServer(t, restored, snapshotPath, io.Discard)
	after := searchTestServer(t, second.address, []float32{0, 0}, 3)
	if !reflect.DeepEqual(resultIDs(after), resultIDs(before)) {
		t.Fatalf("restored search IDs = %v, want %v", resultIDs(after), resultIDs(before))
	}
	second.stop(t)
}

func TestMissingSnapshotIsCreatedOnShutdown(t *testing.T) {
	snapshotPath := filepath.Join(t.TempDir(), "missing.faro")
	var startupLog bytes.Buffer
	col, err := loadServerCollection("", snapshotPath, 0, 2, true, &startupLog)
	if err != nil {
		t.Fatal(err)
	}
	if col.Len() != 0 {
		t.Fatalf("new collection has %d vectors, want 0", col.Len())
	}
	if got := startupLog.String(); !strings.Contains(got, "not found; starting empty") ||
		!strings.Contains(got, "will write it on shutdown") {
		t.Fatalf("startup log = %q; want missing-snapshot warning", got)
	}

	running := startSnapshotTestServer(t, col, snapshotPath, io.Discard)
	running.stop(t)
	loaded, err := core.LoadFile(snapshotPath)
	if err != nil {
		t.Fatalf("load snapshot created on shutdown: %v", err)
	}
	if loaded.Len() != 0 || loaded.Dim() != 2 {
		t.Errorf("saved collection has %d vectors, dim %d; want 0, 2", loaded.Len(), loaded.Dim())
	}
}

func TestCorruptSnapshotIsNotModified(t *testing.T) {
	dir := t.TempDir()
	snapshotPath := filepath.Join(dir, "corrupt.faro")
	vectorsPath := filepath.Join(dir, "vectors.txt")
	original := []byte("not a Faro snapshot")
	if err := os.WriteFile(snapshotPath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(vectorsPath, []byte("a 1 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := loadServerCollection(vectorsPath, snapshotPath, 0, 2, false, io.Discard); err == nil {
		t.Fatal("loading corrupt snapshot succeeded; want error")
	}
	assertFileBytes(t, snapshotPath, original)
}

func TestSnapshotDimensionMismatchIsNotModified(t *testing.T) {
	snapshotPath := filepath.Join(t.TempDir(), "dimension.faro")
	col, err := core.NewCollection(3)
	if err != nil {
		t.Fatal(err)
	}
	if err := col.Insert("v", []float32{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if err := saveSnapshotAtomic(snapshotPath, col); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(snapshotPath)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := loadServerCollection("", snapshotPath, 0, 2, true, io.Discard); err == nil ||
		!strings.Contains(err.Error(), "snapshot") || !strings.Contains(err.Error(), "dimension") {
		t.Fatalf("dimension mismatch error = %v; want a clear snapshot dimension error", err)
	}
	assertFileBytes(t, snapshotPath, original)
}

func TestNoSnapshotDoesNotReadOrWriteSnapshotFiles(t *testing.T) {
	dir := t.TempDir()
	unrelatedSnapshot := filepath.Join(dir, "existing.faro")
	if err := os.WriteFile(unrelatedSnapshot, []byte("invalid snapshot"), 0o600); err != nil {
		t.Fatal(err)
	}

	var startupLog bytes.Buffer
	col, err := loadServerCollection("", "", 0, 3, true, &startupLog)
	if err != nil {
		t.Fatal(err)
	}
	if col.Len() != 0 || col.Dim() != 3 {
		t.Fatalf("collection has %d vectors, dim %d; want 0, 3", col.Len(), col.Dim())
	}
	if strings.Contains(startupLog.String(), "snapshot") {
		t.Fatalf("no-snapshot startup logged snapshot activity: %q", startupLog.String())
	}

	running := startSnapshotTestServer(t, col, "", io.Discard)
	running.stop(t)
	assertFileBytes(t, unrelatedSnapshot, []byte("invalid snapshot"))
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Errorf("directory entries after no-snapshot shutdown = %d, %v; want only the original file", len(entries), err)
	}
}

func TestSnapshotSeedsFromVectorsOnlyWhenMissing(t *testing.T) {
	dir := t.TempDir()
	vectorsPath := filepath.Join(dir, "vectors.txt")
	snapshotPath := filepath.Join(dir, "vectors.faro")
	if err := os.WriteFile(vectorsPath, []byte("z 1 0\na -1 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var firstLog bytes.Buffer
	col, err := loadServerCollection(vectorsPath, snapshotPath, 0, 2, true, &firstLog)
	if err != nil {
		t.Fatal(err)
	}
	if col.Len() != 2 || col.Dim() != 2 {
		t.Fatalf("seed collection has %d vectors, dim %d; want 2, 2", col.Len(), col.Dim())
	}
	if got := firstLog.String(); !strings.Contains(got, "not found; loaded vectors from "+vectorsPath) {
		t.Fatalf("first-start log = %q; want dataset-seeding warning", got)
	}

	running := startSnapshotTestServer(t, col, snapshotPath, io.Discard)
	running.stop(t)
	if _, err := os.Stat(snapshotPath); err != nil {
		t.Fatalf("snapshot was not saved on shutdown: %v", err)
	}

	if err := os.Remove(vectorsPath); err != nil {
		t.Fatal(err)
	}
	var restartLog bytes.Buffer
	restored, err := loadServerCollection(vectorsPath, snapshotPath, 0, 2, true, &restartLog)
	if err != nil {
		t.Fatalf("restart should load the existing snapshot without reading -vectors: %v", err)
	}
	if got := restored.IDs(); !reflect.DeepEqual(got, []string{"z", "a"}) {
		t.Fatalf("restored IDs = %v; want [z a]", got)
	}
	if got := restartLog.String(); !strings.Contains(got, "ignoring -vectors "+vectorsPath) {
		t.Fatalf("restart log = %q; want snapshot precedence message", got)
	}
	second := startSnapshotTestServer(t, restored, snapshotPath, io.Discard)
	results := searchTestServer(t, second.address, []float32{0, 0}, 2)
	if got, want := resultIDs(results), []string{"a", "z"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("search after dataset-seeded restart = %v; want %v", got, want)
	}
	second.stop(t)
}

func TestMissingSnapshotPropagatesVectorLoadError(t *testing.T) {
	if _, err := loadServerCollection("vectors.txt", "snapshot.faro", 0, 2, false, io.Discard); err == nil {
		t.Fatal("missing dataset with missing snapshot succeeded; want an error")
	}
}

type runningSnapshotServer struct {
	address string
	signals chan os.Signal
	done    chan error
	stopped bool
}

func startSnapshotTestServer(t *testing.T, col *core.Collection, snapshotPath string, logw io.Writer) *runningSnapshotServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	running := &runningSnapshotServer{
		address: "http://" + listener.Addr().String(),
		signals: make(chan os.Signal, 2),
		done:    make(chan error, 1),
	}
	httpServer := &http.Server{Handler: server.NewHandler(col)}
	go func() {
		running.done <- runSnapshotServer(httpServer, listener, col, snapshotPath, running.signals, logw)
	}()
	t.Cleanup(func() {
		if running.stopped {
			return
		}
		running.signals <- os.Interrupt
		select {
		case err := <-running.done:
			if err != nil {
				t.Errorf("stop snapshot test server: %v", err)
			}
		case <-time.After(2 * shutdownTimeout):
			t.Error("timed out stopping snapshot test server")
		}
	})
	return running
}

func (s *runningSnapshotServer) stop(t *testing.T) {
	t.Helper()
	s.signals <- os.Interrupt
	select {
	case err := <-s.done:
		s.stopped = true
		if err != nil {
			t.Fatalf("stop snapshot test server: %v", err)
		}
	case <-time.After(2 * shutdownTimeout):
		t.Fatal("timed out stopping snapshot test server")
	}
}

func insertTestVector(t *testing.T, address, id string, vector []float32) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"id": id, "vector": vector})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(address+"/vectors", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		responseBody, _ := io.ReadAll(resp.Body)
		t.Fatalf("insert %q: status %d, body %s", id, resp.StatusCode, responseBody)
	}
}

func searchTestServer(t *testing.T, address string, vector []float32, k int) []core.Result {
	t.Helper()
	body, err := json.Marshal(map[string]any{"vector": vector, "k": k, "metric": "l2"})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(address+"/search", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		responseBody, _ := io.ReadAll(resp.Body)
		t.Fatalf("search: status %d, body %s", resp.StatusCode, responseBody)
	}
	var response struct {
		Results []struct {
			ID       string  `json:"id"`
			Distance float32 `json:"distance"`
		} `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	results := make([]core.Result, len(response.Results))
	for i, result := range response.Results {
		results[i] = core.Result{ID: result.ID, Distance: result.Distance}
	}
	return results
}

func resultIDs(results []core.Result) []string {
	ids := make([]string, len(results))
	for i, result := range results {
		ids[i] = result.ID
	}
	return ids
}

func assertFileBytes(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s bytes changed: got %q, want %q", path, got, want)
	}
}
