I’ll update the startup precedence: an existing snapshot wins (even if -vectors is also passed); if the snapshot is missing, load -vectors when supplied and save that collection on shutdown. Corrupt snapshots will still fail withou# Faro

**Vector search with a good nose.**

Faro is a small vector database written in Go, built from scratch to explore how similarity search works under the hood. It currently supports sequential and parallel exact (brute-force) search in memory with L2, cosine, and dot-product metrics, and a small HTTP API to insert and search vectors. It also trains its own word vectors with word2vec, so there is something meaningful to search, and has an HNSW index for approximate search.

> **Status:** early development. Not production-ready. APIs and file formats will change.

## Quick start

Start the server with the dimension of your vectors (the default is 128):

```sh
go run ./cmd/faro -dim 2
```

In another terminal, insert two vectors and search for the nearest ones:

```sh
curl -X POST localhost:8080/vectors -d '{"id":"a","vector":[10,0]}'
curl -X POST localhost:8080/vectors -d '{"id":"b","vector":[1,1]}'
curl -X POST localhost:8080/search -d '{"vector":[1,0],"k":2,"metric":"l2"}'
```

```json
{"results":[{"id":"b","distance":1},{"id":"a","distance":9}]}
```

Without `--snapshot`, vectors live in memory only and are lost when the server stops. To load and save a binary snapshot, start the server with:

```sh
go run ./cmd/faro -dim 2 --snapshot data/vectors.faro
```

An existing snapshot is loaded before the server listens and takes precedence over `-vectors`. If the snapshot is missing, `-vectors` seeds the collection (or the server starts empty) and the snapshot is written atomically when the server receives Ctrl+C or SIGTERM. A corrupt snapshot is an error; Faro will not fall back to the dataset.

To start with word vectors already loaded, pass a word2vec, GloVe or fastText text file. The dimension comes from the file:

```sh
go run ./cmd/faro -vectors data/cc.pt.300.100k.vec -limit 50000
curl -X POST localhost:8080/search -d '{"id":"rei","k":5,"metric":"cosine"}'
curl localhost:8080/vectors/rei
```

## Why this exists

Most people use vector databases as black boxes. Faro exists to understand and document the trade-offs behind them: recall vs. latency, memory cost, index build time, and durability.

## Goals

**Done**
- In-memory collection of vectors with exact (brute-force) k-nearest-neighbor search
- Parallel exact search with cancellation and a benchmark against sequential search
- Distance metrics: cosine, Euclidean (L2), dot product, chosen per search
- Word vectors trained from scratch (word2vec skip-gram with negative sampling), in parallel and reproducibly
- Loading word vectors in the word2vec, GloVe, and fastText text format, and finding the nearest words to a word
- HNSW index for approximate search, with recall and latency measured against exact search on word vectors
- `faro bench`: latency, QPS and recall@k on SIFT, checked against its published ground truth
- Simple HTTP API to insert and query vectors
- Opt-in binary snapshots loaded at server startup and saved on shutdown

**Stretch**
- Documentation site about the project and its development

## Exact search

`Collection.Search(query, k, metric)` scans the collection sequentially.
`Collection.SearchParallel(ctx, query, k, workers, metric)` splits the collection into blocks and scans them using up to `workers` goroutines. Each worker sends its best `k` candidates through a channel, and the caller ranks those candidates for the final result. Both methods order neighbors by ascending metric distance and break ties by ID. Use a positive worker count and a non-nil metric such as `core.L2`, `core.CosineDistance`, or `core.DotProductDistance`. A metric used with `SearchParallel` must be pure and have no shared mutable state.

The collection holds a read lock until all workers submit their candidates. Workers check the context between distance calculations. A canceled query waits for its workers to finish and returns the context error. Sorts already in progress run to completion.

`Collection.SearchByID(id, k, metric)` searches around a stored vector with the same validation and ranking as `Search`, and never returns that item itself.

## HTTP API

The server holds a single collection. Its dimension is set with `-dim`, or comes from the file loaded with `-vectors`. Requests and responses are JSON. Errors return `{"error": "message"}`.

| Route | Request | Success | Errors |
| --- | --- | --- | --- |
| `POST /vectors` | `{"id": "a", "vector": [0.1, 0.2]}` | `201` `{"id": "a"}` | `400` invalid input, `409` duplicate ID |
| `GET /vectors/{id}` | | `200` `{"id": "a", "vector": [0.1, 0.2]}` | `404` unknown ID |
| `POST /search` | `{"vector": [0.1, 0.2], "k": 5, "metric": "cosine"}` or `{"id": "a", "k": 5, "metric": "cosine"}` | `200` `{"results": [{"id": "a", "distance": 0.01}]}` | `400` invalid input, `404` unknown ID |
| `GET /health` | | `200` `{"status": "ok"}` | |

`metric` is required and case-sensitive:

| Name | Distance |
| --- | --- |
| `l2` | Euclidean distance |
| `cosine` | One minus cosine similarity |
| `dot` | Negated dot product |

With `id`, the search runs around that stored vector and leaves it out of the results. Send `id` or `vector`, not both.

Results are ordered by ascending distance, with ties broken by ID. A `k` larger than the collection returns every vector, and an empty collection returns `"results": []`. Request bodies are limited to 1 MiB and must contain a single JSON object without unknown fields. A distance too large for `float32` returns `500`.

## Loading word vectors

`dataset.Load` skips malformed vector lines, including invalid values, wrong dimensions, and duplicate words. Its `LoadReport` gives the number skipped and details for the first skipped line. Use `dataset.LoadWithOptions` with `dataset.LoadOptions{Strict: true}` to stop at the first malformed vector instead; strict mode returns no partial collection. Invalid headers and reader errors remain fatal in either mode. The file format and where to get vectors are in [docs/datasets.md](docs/datasets.md).

## HNSW index

Package `hnsw` builds a Hierarchical Navigable Small World graph: every vector is a node in layer 0, and each layer above keeps about 1/M of the nodes below it. A search walks greedily through the upper layers and then keeps the `efSearch` best candidates in layer 0. The answer is approximate, so a true neighbor can be missed.

```go
ix, err := hnsw.New(dim, core.CosineDistance, hnsw.DefaultConfig())
err = ix.Insert("king", vec)
results, err := ix.Search(query, 10)
```

`Config` has `M` (at most M links per node, 2·M in layer 0; default 16), `EfConstruction` (candidates while inserting; default 200), `EfSearch` (candidates while searching; default 64) and `Seed`. Node levels come from the seed, so the same seed and insertion order give the same graph. Each node keeps its closest neighbors, and a node with too many links drops the farthest. Searches can run concurrently under a read lock; `Insert` takes the index exclusively. There is no removal or persistence.

`faro similar -index hnsw` answers with the index instead of exact search. For king and brazil it prints the same neighbors as exact search, listed under Word vectors. In one run, `faro similar -word king -k 5` took 44 s with `-index hnsw`, since it builds the index first, and 0.9 s with `-index exact`.

On the vectors from the Word vectors section (71,290 words, 100 dimensions, cosine), with 1,000 words drawn with a fixed seed as queries and k=10, excluding the word itself:

```sh
go test ./hnsw -run '^$' -bench WordVectors -benchtime=1000x -count=3 -v
```

| Search | Time per query | Recall@10 | Speedup |
| --- | ---: | ---: | ---: |
| Exact (sequential `SearchByID`) | 9.69 ms | reference | 1× |
| HNSW, efSearch=16 | 116.7 µs | 0.912 | 83× |
| HNSW, efSearch=64 | 313.7 µs | 0.980 | 31× |
| HNSW, efSearch=256 | 885.5 µs | 0.996 | 11× |

Times are medians of three runs on Windows 11 with Go 1.27.4 and an Intel Core i7-1165G7, plugged in. Recall is the share of the exact top 10 that HNSW also returned, and speedup is the exact median divided by the HNSW median. Building the index took 52.0 s in the benchmark run. The exact row was measured again after bounded top-k (see Benchmarks), with `-bench 'WordVectors/exact'`; before it, exact search sorted every distance and took 22.81 ms. It still computes the distance to all other 71,289 words. The benchmark is skipped if `data/vectors.txt` is missing.

## Word vectors

Package `word2vec` trains word vectors from scratch with skip-gram and negative sampling, as the original word2vec does: lowercase tokens, a minimum word count, subsampling of frequent words, negative samples drawn from word counts raised to 0.75, a randomly shrunk context window, and a linearly decaying learning rate. It uses only the standard library.

Download [text8](http://mattmahoney.net/dc/text8.zip) and unzip it into the git-ignored `data/` folder with `unzip text8.zip -d data`. Then:

```sh
go run ./cmd/faro train -corpus data/text8 -out data/vectors.txt
go run ./cmd/faro similar -vectors data/vectors.txt -word king,france,computer -k 10
```

`train` writes a `count dim` header, then one word and its values per line. `similar` loads that format, or GloVe and fastText `.vec` files, into a collection and prints each word's nearest neighbors by cosine similarity. Without a subcommand, `faro` still starts the HTTP server.

On text8 with the defaults (100 dimensions, 5 epochs, 8 workers), training took 7 min 58 s. The first neighbors were:

| Word | Nearest words (cosine similarity) |
| --- | --- |
| king | prince 0.732, canute 0.720, haakon 0.705, vii 0.697, queen 0.693 |
| france | belgium 0.792, spain 0.787, italy 0.738, portugal 0.721, netherlands 0.714 |
| computer | computers 0.757, computing 0.730, hardware 0.722, hypermedia 0.707, hardwired 0.697 |
| brazil | argentina 0.828, uruguay 0.785, bolivia 0.778, colombia 0.760, chile 0.755 |

These vectors answer 4,727 of the 12,268 analogy questions from the original word2vec (38.5%), limited like its `compute-accuracy` to the 30,000 most frequent words. The scoring script is not in this repository.

### Rounds instead of Hogwild

The original word2vec lets threads write the shared weights without locks (Hogwild). In Go that is a data race, and no two runs give the same vectors. Faro trains in rounds instead. Up to 8 shards of about 100 tokens train in parallel on private copies of the rows they touch. Then each worker adds the changes to its own range of rows, in shard order.

`go test -race` passes, and `TestTrainIsDeterministic` checks that 1, 2, 3, and 8 workers give bit-identical vectors. That holds within a build: on arm64 or with `GOAMD64=v3`, Go may fuse multiply-adds and round differently.

The cost is that shards read weights up to one round old, so rounds must stay small. After 5 epochs on the first 10 MB of text8, analogy accuracy was 7.2% for sequential training, 7.9% with 8 shards per round, and 5.6% with 32. Averaging the changes instead of summing them made unrelated words nearly identical. Small vocabularies get fewer shards per round: one per 2,000 words.

One epoch on the first 10 MB of text8, as medians of five runs on Windows 11 with Go 1.27.4 and an Intel Core i7-1165G7 (4 cores, 8 threads), plugged in:

```sh
go test ./word2vec -run '^$' -bench '^BenchmarkTrain$' -benchtime=1x -count=5
```

| Workers | Time | Words/s | Speedup |
| ---: | ---: | ---: | ---: |
| 1 | 26.19 s | 62,018 | 1.00× |
| 2 | 14.94 s | 108,698 | 1.75× |
| 4 | 11.10 s | 146,390 | 2.36× |
| 8 | 8.25 s | 196,825 | 3.17× |

The run with one worker varied from 22.2 s to 27.4 s. The benchmark is skipped if `data/text8` is missing.

## Benchmarks

```sh
go test -race ./...
go test ./core -run '^$' -bench '^BenchmarkSearch$' -benchtime=300ms -count=3 -cpu=4
```

The benchmark uses `k=10` and the same seeded data and query for every implementation within a scenario. The `-cpu=4` flag sets `GOMAXPROCS` to 4. The timed loop includes each complete query, including ranking and merging candidates. Data generation and insertion happen before timing.

Results below are medians of three runs on Linux amd64 with Go 1.27.1 and an AMD Ryzen 7 7735HS. Times are in microseconds per query. Speedup is sequential time divided by the time with four workers.

| Vectors | Dimensions | Sequential | 1 worker | 2 workers | 4 workers | Speedup |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 100 | 16 | 7.8 | 14.4 | 15.0 | 19.0 | 0.41× |
| 100 | 128 | 14.8 | 21.7 | 22.3 | 24.4 | 0.61× |
| 1,000 | 16 | 108.2 | 123.0 | 94.5 | 78.4 | 1.38× |
| 1,000 | 128 | 184.6 | 205.2 | 153.7 | 111.4 | 1.66× |
| 10,000 | 16 | 1,575.8 | 1,620.9 | 1,072.9 | 615.4 | 2.56× |
| 10,000 | 128 | 2,331.8 | 2,294.5 | 1,734.2 | 857.3 | 2.72× |

Sequential search was faster with 100 vectors. With 10,000 vectors and 128 dimensions, four workers cut query time from 2.33 ms to 0.86 ms and increased allocated bytes from 245,856 to 265,024 per query. Across these cases, sequential search made 4 allocations per query and the parallel variants made 12, 19, and 32 with one, two, and four workers respectively.

### Bounded top-k

The table above was measured when every search computed all distances, sorted them and kept k. Now `Search`, `SearchByID` and each `SearchParallel` worker keep only the best k in a heap of size k while they scan, with the same tie-break by ID, so the results are the same. Before and after were measured with the command above on the same machine (Windows 11, Go 1.27.4, Intel Core i7-1165G7), median of three runs each. Times are in microseconds per query.

| Vectors | Dimensions | Search | Before | After | Speedup | Allocations |
| ---: | ---: | --- | ---: | ---: | ---: | --- |
| 1,000 | 128 | Sequential | 222.9 | 108.2 | 2.06× | 4 → 1 |
| 10,000 | 16 | Sequential | 1,782.7 | 142.5 | 12.51× | 4 → 1 |
| 10,000 | 128 | Sequential | 2,744.4 | 1,074.8 | 2.55× | 4 → 1 |
| 10,000 | 128 | 4 workers | 1,010.6 | 416.5 | 2.43× | 32 → 18 |

With 10,000 vectors, a sequential search now allocates 240 bytes instead of 245,856. The gain is largest with 16 dimensions, where each distance is cheaper to compute, so the old sort was a larger share of each query.

### Latency and recall on SIFT

`faro bench` runs the query set of a [TEXMEX](http://corpus-texmex.irisa.fr/) dataset (128-dimensional SIFT descriptors, L2) and reports p50 and p95 latency per query, queries per second and recall@k against the dataset's ground truth. It measures sequential exact search, `SearchParallel`, and, with `-hnsw`, an HNSW index with the default settings. Before each method it runs a few queries untimed. Download the data into `data/` (it is not committed):

```sh
cd data
curl -O ftp://ftp.irisa.fr/local/texmex/corpus/siftsmall.tar.gz   # 10,000 vectors, 5 MB
curl -O ftp://ftp.irisa.fr/local/texmex/corpus/sift.tar.gz        # 1,000,000 vectors, 168 MB
tar -xzf siftsmall.tar.gz && tar -xzf sift.tar.gz
cd ..
go run ./cmd/faro bench -data data/siftsmall -queries 0 -k 10 -workers 4 -hnsw
go run ./cmd/faro bench -data data/sift -queries 1000 -k 10 -workers 4
```

`-data` names a directory `NAME` holding `NAME_base.fvecs`, `NAME_query.fvecs` and `NAME_groundtruth.ivecs`. QPS is the number of queries divided by the sum of their latencies, one query at a time. The output is a Markdown table like the ones below.

Results are medians of three runs on Windows 11 with Go 1.27.4 and an Intel Core i7-1165G7 (4 cores, 8 threads), plugged in, with k=10 and 4 workers. On Windows, latencies come from `QueryPerformanceCounter`, because `time.Now` advanced in steps of about 0.5 ms or more on this machine.

| Dataset | Search | p50 | p95 | QPS | Recall@10 |
| --- | --- | ---: | ---: | ---: | ---: |
| siftsmall (10k, 100 queries) | Exact, sequential | 0.978 ms | 1.083 ms | 1,014.8 | 1.0000 |
| siftsmall (10k, 100 queries) | Exact, 4 workers | 0.473 ms | 0.555 ms | 2,095.6 | 1.0000 |
| siftsmall (10k, 100 queries) | HNSW, efSearch=64 | 0.149 ms | 0.184 ms | 6,889.5 | 0.9960 |
| SIFT1M (1M, 1,000 queries) | Exact, sequential | 105.359 ms | 125.309 ms | 9.3 | 0.9994 |
| SIFT1M (1M, 1,000 queries) | Exact, 4 workers | 37.827 ms | 48.625 ms | 25.1 | 0.9994 |

Building the HNSW index on siftsmall took 3.37 s; it was not run on SIFT1M. Loading SIFT1M took 1.6 s. In one siftsmall run the sequential p95 was 3.718 ms, against about 1.07 ms in the other two.

Exact search on SIFT1M missed 6 of the 10,000 true neighbors. All six are ties: SIFT values are integers, and each returned vector has exactly the same squared distance as the true neighbor it replaced, which ties with the 10th. Faro breaks ties by ID, compared as strings, and the ground truth broke them another way. On siftsmall, exact recall is 1.0 even at k=100 (`TestBenchSIFTSmall`, skipped when the data is missing).

## Non-goals

Faro is a learning and engineering project, not a production database. It deliberately does not aim to provide sharding, replication, authentication, or a distributed architecture.

## License

Released under the [MIT License](LICENSE).
