package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"

	"github.com/gutsimoes/faro/core"
	"github.com/gutsimoes/faro/dataset"
	"github.com/gutsimoes/faro/server"
)

const version = "0.0-dev"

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
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "usage: faro [-addr address] [-dim n] [-vectors file [-limit m]]   serve the HTTP API")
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
	col, err := loadCollection(*vectorsPath, *limit, *dim, dimSet, os.Stderr)
	if err != nil {
		log.Fatal(err)
	}

	log.Printf("faro %s listening on %s", version, *addr)
	log.Fatal(http.ListenAndServe(*addr, server.NewHandler(col)))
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
