// Command sitedata precomputes the nearest words shown in the site demo.
//
//	go run ./cmd/sitedata -vectors data/vectors.txt -out docs/neighbors.json
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"os"

	"github.com/gutsimoes/faro/core"
	"github.com/gutsimoes/faro/dataset"
)

// siteData is the JSON read by docs/index.html. Neighbors[i] belongs to Words[i],
// each neighbor as [word, cosine similarity rounded to 3 decimals].
type siteData struct {
	Vectors   int       `json:"vectors"`
	Dim       int       `json:"dim"`
	K         int       `json:"k"`
	Words     []string  `json:"words"`
	Neighbors [][][]any `json:"neighbors"`
}

func main() {
	vectorsPath := flag.String("vectors", "data/vectors.txt", "word vectors in text format, most frequent first")
	out := flag.String("out", "docs/neighbors.json", "output file")
	n := flag.Int("words", 3000, "how many of the first words to include")
	k := flag.Int("k", 10, "neighbors per word")
	flag.Parse()

	f, err := os.Open(*vectorsPath)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	data, err := build(f, *n, *k)
	if err != nil {
		log.Fatal(err)
	}
	b, err := json.Marshal(data)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*out, b, 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s: %d words, %d bytes\n", *out, len(data.Words), len(b))
}

// build runs an exact cosine search over every vector for each of the first n words.
func build(r io.Reader, n, k int) (*siteData, error) {
	if n <= 0 || k <= 0 {
		return nil, fmt.Errorf("words and k must be greater than 0, got %d and %d", n, k)
	}
	vectors, _, err := dataset.LoadWithOptions(r, 0, dataset.LoadOptions{Strict: true})
	if err != nil {
		return nil, err
	}
	ids := vectors.IDs()
	words := ids[:min(n, len(ids))]
	data := &siteData{Vectors: len(ids), Dim: vectors.Dim(), K: k, Words: words}
	for _, word := range words {
		results, err := vectors.SearchByID(word, k, core.CosineDistance)
		if err != nil {
			return nil, err
		}
		row := make([][]any, len(results))
		for i, res := range results {
			row[i] = []any{res.ID, math.Round(float64(1-res.Distance)*1000) / 1000}
		}
		data.Neighbors = append(data.Neighbors, row)
	}
	return data, nil
}
