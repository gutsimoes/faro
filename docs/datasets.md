# Datasets

Faro can load pre-trained word vectors for testing search on real data. **These files are not committed.** Put them in `data/`, which is listed in `.gitignore`.

Load a file with `dataset.Load(r io.Reader, limit int) (*core.Collection, dataset.LoadReport, error)`. Each word becomes a vector ID in the collection. If `limit` is greater than 0, Load stops after inserting `limit` valid vectors. The header, blank lines and skipped vectors don't count toward the limit; lines after the limit is reached are never read. A `limit` of 0 reads the whole file.

```go
f, err := os.Open("data/cc.pt.300.100k.vec")
if err != nil { /* ... */ }
defer f.Close()
c, report, err := dataset.Load(bufio.NewReader(f), 100_000)
if err != nil { /* ... */ }
if report.SkippedLines > 0 {
    log.Printf("skipped %d vector lines; first: line %d: %s",
        report.SkippedLines, report.FirstSkippedLine, report.FirstSkippedError)
}
```

## Expected format

Plain text in the word2vec, GloVe and fastText text format:

- One word per line, followed by its values, separated by ASCII whitespace (space, tab, `\r` and similar). A no-break space (U+00A0) is part of the word, as in fastText.
- An optional `count dim` header on the first non-blank line, made of exactly two non-negative integers. The dimension comes from the header if there is one, otherwise from the first valid vector. The header's count is not checked or used.
- Blank lines, CRLF line endings and a UTF-8 BOM are accepted.

By default, malformed vector lines are skipped. This includes:

- a word with no values, or a different number of values from the header or first valid vector
- a value that is not a number, is NaN or ±Inf, or is out of float32 range
- a word that appears more than once

`LoadReport` gives the total number of skipped lines and the line number and error for the first one. It does not retain every skipped error. Use `dataset.LoadWithOptions(r, limit, dataset.LoadOptions{Strict: true})` to stop at the first malformed vector; strict mode returns no partial collection.

The following remain fatal in either mode: a negative `limit`, an invalid header dimension, a line longer than 1 MB, a reader error, or a file with no valid vectors.

## Sources

### fastText Common Crawl, Portuguese (`cc.pt.300`)

- File: https://dl.fbaipublicfiles.com/fasttext/vectors-crawl/cc.pt.300.vec.gz (1,271,093,660 bytes gzipped, about 1.27 GB)
- Page: https://fasttext.cc/docs/en/crawl-vectors.html
- License: [Creative Commons Attribution-Share-Alike 3.0](https://creativecommons.org/licenses/by-sa/3.0/) (CC BY-SA 3.0)
- Cite: E. Grave, P. Bojanowski, P. Gupta, A. Joulin, T. Mikolov, *Learning Word Vectors for 157 Languages*, LREC 2018.
- Contents: 2,000,000 words with 300 dimensions (header `2000000 300`), sorted by frequency. Words are case-sensitive, so for example `brasil` and `Brasil` are separate entries.

The link, size, license and citation were checked against the page and server on 2026-12-01.

### NILC embeddings (Portuguese)

- Page: http://nilc.icmc.usp.br/embeddings
- License: CC BY 4.0. Attribution is required.
- Cite: N. Hartmann et al., *Portuguese Word Embeddings: Evaluating on Word Analogies and Natural Language Tasks*, 2017.

Not verified: the page could not be reached when this was written. The link and license come from issue #6 and have not been checked again.

### GloVe (English only)

- Page: https://nlp.stanford.edu/projects/glove/
- License: Public Domain Dedication and License (PDDL)
- GloVe's pre-trained vectors are English only, so they can't be used for Portuguese.

Not verified: the page could not be reached when this was written. The link and license come from issue #6 and have not been checked again.

## Getting a sample

You don't need the whole 1.27 GB file to try Faro. This command streams the file and keeps the header plus the 100,000 most frequent words:

```sh
mkdir -p data
curl -L https://dl.fbaipublicfiles.com/fasttext/vectors-crawl/cc.pt.300.vec.gz \
  | gunzip | head -n 100001 > data/cc.pt.300.100k.vec
```

When `head` has enough lines it exits, which stops the download. `curl` and `gunzip` then print a broken-pipe error (`curl: (56) Failure writing output to destination`). This is expected. The result is about 226 MB.

## Loading results

Historical baseline: `data/cc.pt.300.100k.vec` was loaded with the then-strict `dataset.Load` on an Apple M2 running macOS. Peak RSS is the "maximum resident set size" reported by `/usr/bin/time -l`. Load time was measured around the `Load` call only. These measurements predate the lenient default described above and have not been rerun since that change.

| limit | Error | Len | Dim | Load time | Peak RSS |
|---:|---|---:|---:|---:|---:|
| 1,000 | none | 1,000 | 300 | 37 ms | 15 MB |
| 20,000 | none | 20,000 | 300 | 0.68 s | 154 MB |
| 100,000 | none | 100,000 | 300 | 2.25 s | 692 MB |

Data checks on the first 100,000 vector lines: each has 301 columns (the word plus 300 values), there are no duplicate words, and every value is a valid decimal number. There are no tabs, CR characters or no-break spaces.

### Sanity check

Cosine nearest neighbors (`core.CosineDistance`, k = 10) from the 100,000-word collection. In each case the first result is the word itself at distance 0.

| gato | distance | carro | distance |
|---|---:|---|---:|
| gato | 0.0000 | carro | 0.0000 |
| gatinho | 0.1815 | automóvel | 0.2117 |
| cão | 0.2097 | veículo | 0.2712 |
| cachorro | 0.2312 | carrão | 0.3281 |
| felino | 0.2614 | carros | 0.3532 |
| cãozinho | 0.2644 | Carro | 0.3629 |
| cachorrinho | 0.2953 | veiculo | 0.3663 |
| bichinho | 0.3310 | motorista | 0.3777 |
| Gato | 0.3322 | jipe | 0.3785 |
| bichano | 0.3384 | moto | 0.4008 |

`core.L2` gives similar lists, but they lean more toward words with the same form, such as diminutives and plurals, because the vectors aren't normalized.

## Known limitations

- **Memory:** peak memory is about 6× the raw vector data. 100,000 × 300 float32 values is about 114 MB, but the peak was 692 MB. Load doesn't use the header's count to reserve space, so `Collection.Insert` in `core/collection.go` grows its arrays with `append` as words are added. Every line also creates temporary strings.
- **Skip details:** lenient loading reports the total skipped-line count and only the first skipped line's details; it does not retain diagnostics for every skipped line. Use strict mode when any malformed vector should reject the entire load.
- **Rest of the file unchecked:** only the first 100,000 of the 2,000,000 fastText words have been loaded and checked.

## Development log

### 2026-12-01: Real-data test and loader policy

The initial test loaded the first 100,000 fastText Portuguese vectors without errors. No malformed rows or duplicate words were found in that sample, so the test itself did not require a lenient mode. At the time, however, one bad vector later in a large file would have caused `Load` to return an error and discard access to every vector already read.

That fail-fast behavior was changed because losing an otherwise useful large collection over one malformed vector was not a good default. `dataset.Load` now skips malformed vector lines and reports how many it skipped; strict loading remains available through `LoadWithOptions(..., LoadOptions{Strict: true})`. The historical measurements and neighbor checks above describe the original test, not a fresh benchmark of the updated loader.
