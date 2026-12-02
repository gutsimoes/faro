package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/gutsimoes/faro/core"
	"github.com/gutsimoes/faro/dataset"
	"github.com/gutsimoes/faro/server"
)

const version = "0.0-dev"
const shutdownTimeout = 10 * time.Second

func main() {
	if len(os.Args) < 2 {
		serve()
		return
	}
	var err error
	switch os.Args[1] {
	case "train":
		err = runTrain(os.Args[2:], os.Stderr)
	case "similar":
		err = runSimilar(os.Args[2:], os.Stdout)
	case "bench":
		err = runBench(os.Args[2:], os.Stdout)
	default:
		serve()
		return
	}
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		log.Fatal(err)
	}
}

// serve runs the HTTP API.
func serve() {
	addr := flag.String("addr", ":8080", "address to listen on")
	dim := flag.Int("dim", 128, "dimension of stored vectors; with -vectors, it must match the file")
	vectorsPath := flag.String("vectors", "", "word vectors in text format to load before serving")
	limit := flag.Int("limit", 0, "with -vectors, read only the first N vectors; 0 reads all")
	snapshotPath := flag.String("snapshot", "", "binary snapshot to load at startup and save on shutdown")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "usage: faro [-addr address] [-dim n] [-vectors file [-limit m]] [--snapshot file]   serve the HTTP API")
		fmt.Fprintln(flag.CommandLine.Output(), "       faro train -h                    train word vectors")
		fmt.Fprintln(flag.CommandLine.Output(), "       faro similar -h                  find the nearest words")
		fmt.Fprintln(flag.CommandLine.Output(), "       faro bench -h                    measure latency and recall on SIFT")
		flag.PrintDefaults()
	}
	flag.Parse()
	// A mistyped subcommand ends up here; refuse it instead of serving.
	if flag.NArg() > 0 {
		log.Fatalf("unknown command %q (want train, similar, bench, or no command to serve)", flag.Arg(0))
	}

	dimSet := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "dim" {
			dimSet = true
		}
	})
	col, err := loadServerCollection(*vectorsPath, *snapshotPath, *limit, *dim, dimSet, os.Stderr)
	if err != nil {
		log.Fatal(err)
	}

	log.Printf("faro %s listening on %s", version, *addr)
	if *snapshotPath == "" {
		log.Fatal(http.ListenAndServe(*addr, server.NewHandler(col)))
	}

	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)

	httpServer := &http.Server{Handler: server.NewHandler(col)}
	if err := runSnapshotServer(httpServer, listener, col, *snapshotPath, signals, log.Writer()); err != nil {
		log.Fatal(err)
	}
}

func loadServerCollection(vectorsPath, snapshotPath string, limit, dim int, dimSet bool, logw io.Writer) (*core.Collection, error) {
	if snapshotPath == "" {
		return loadCollection(vectorsPath, limit, dim, dimSet, logw)
	}

	started := time.Now()
	_, err := os.Stat(snapshotPath)
	switch {
	case err == nil:
		if vectorsPath != "" {
			fmt.Fprintf(logw, "snapshot %s found; ignoring -vectors %s\n", snapshotPath, vectorsPath)
		}
		col, err := core.LoadFile(snapshotPath)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", snapshotPath, err)
		}
		if dimSet && col.Dim() != dim {
			return nil, fmt.Errorf("-dim is %d but snapshot %s has dimension %d", dim, snapshotPath, col.Dim())
		}
		fmt.Fprintf(logw, "loaded %d vectors (dim %d) in %v; exact search has no separate index build\n",
			col.Len(), col.Dim(), time.Since(started).Round(time.Millisecond))
		return col, nil
	case errors.Is(err, os.ErrNotExist):
		col, err := loadCollection(vectorsPath, limit, dim, dimSet, logw)
		if err != nil {
			return nil, err
		}
		if vectorsPath == "" {
			fmt.Fprintf(logw, "warning: snapshot %s not found; starting empty and will write it on shutdown\n", snapshotPath)
		} else {
			fmt.Fprintf(logw, "warning: snapshot %s not found; loaded vectors from %s and will write it on shutdown\n", snapshotPath, vectorsPath)
		}
		return col, nil
	default:
		return nil, fmt.Errorf("stat snapshot %s: %w", snapshotPath, err)
	}
}

func runSnapshotServer(httpServer *http.Server, listener net.Listener, col *core.Collection, snapshotPath string, signals <-chan os.Signal, logw io.Writer) error {
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- httpServer.Serve(listener)
	}()

	select {
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case sig := <-signals:
		fmt.Fprintf(logw, "received %s; shutting down HTTP server\n", sig)
	}

	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	shutdownErr := make(chan error, 1)
	go func() {
		shutdownErr <- httpServer.Shutdown(ctx)
	}()

	select {
	case sig := <-signals:
		return fmt.Errorf("received second signal %s during shutdown; exiting immediately", sig)
	case err := <-shutdownErr:
		if errors.Is(err, context.DeadlineExceeded) {
			fmt.Fprintf(logw, "HTTP shutdown timed out after %s; proceeding with snapshot save\n", shutdownTimeout)
		} else if err != nil {
			fmt.Fprintf(logw, "HTTP shutdown error: %v; proceeding with snapshot save\n", err)
		}
	}

	if snapshotPath == "" {
		return nil
	}

	started := time.Now()
	if err := saveSnapshotAtomic(snapshotPath, col); err != nil {
		return fmt.Errorf("save snapshot %s: %w", snapshotPath, err)
	}
	fmt.Fprintf(logw, "saved %d vectors to %s in %v\n",
		col.Len(), snapshotPath, time.Since(started).Round(time.Millisecond))
	return nil
}

func saveSnapshotAtomic(snapshotPath string, col *core.Collection) error {
	dir := filepath.Dir(snapshotPath)
	tmp, err := os.CreateTemp(dir, ".faro-snapshot-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	saveErr := col.Save(tmp)
	syncErr := tmp.Sync()
	closeErr := tmp.Close()
	if err := errors.Join(saveErr, syncErr, closeErr); err != nil {
		return err
	}
	return os.Rename(tmpPath, snapshotPath)
}

// loadCollection returns the collection the server starts with: the vectors in
// path, or an empty collection of dimension dim when path is empty. With a file,
// dim is checked only if the user set -dim (dimSet).
func loadCollection(path string, limit, dim int, dimSet bool, logw io.Writer) (*core.Collection, error) {
	if path == "" {
		return core.NewCollection(dim)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	col, report, err := dataset.Load(f, limit)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if dimSet && col.Dim() != dim {
		return nil, fmt.Errorf("-dim is %d but %s has vectors of dimension %d", dim, path, col.Dim())
	}
	fmt.Fprintf(logw, "loaded %d vectors of dimension %d from %s\n", col.Len(), col.Dim(), path)
	if report.SkippedLines > 0 {
		fmt.Fprintf(logw, "skipped %d malformed lines, first at %s\n", report.SkippedLines, report.FirstSkippedError)
	}
	return col, nil
}
