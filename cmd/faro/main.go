package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/gutsimoes/faro/core"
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
	dim := flag.Int("dim", 128, "dimension of stored vectors")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "usage: faro [-addr address] [-dim n]   serve the HTTP API")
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

	col, err := core.NewCollection(*dim)
	if err != nil {
		log.Fatal(err)
	}

	log.Printf("faro %s listening on %s", version, *addr)
	log.Fatal(http.ListenAndServe(*addr, server.NewHandler(col)))
}
