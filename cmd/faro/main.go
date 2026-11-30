package main

import (
	"flag"
	"log"
	"net/http"

	"github.com/gutsimoes/faro/core"
	"github.com/gutsimoes/faro/server"
)

const version = "0.0-dev"

func main() {
	addr := flag.String("addr", ":8080", "address to listen on")
	dim := flag.Int("dim", 128, "dimension of stored vectors")
	flag.Parse()

	col, err := core.NewCollection(*dim)
	if err != nil {
		log.Fatal(err)
	}

	log.Printf("faro %s listening on %s", version, *addr)
	log.Fatal(http.ListenAndServe(*addr, server.NewHandler(col)))
}
