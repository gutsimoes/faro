package dataset

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/gutsimoes/faro/core"
)

// maxLineSize fits very wide vectors; a 300-dimension GloVe line is about 3 KB.
const maxLineSize = 1 << 20

// LoadReport summarizes malformed vectors skipped while loading.
type LoadReport struct {
	SkippedLines      int    // Total malformed vector lines skipped.
	FirstSkippedLine  int    // Line number of the first skipped vector.
	FirstSkippedError string // Error for the first skipped vector.
}

// LoadOptions configures vector loading.
type LoadOptions struct {
	// Strict makes loading stop at the first malformed vector.
	Strict bool
}

// Load reads word2vec, GloVe or fastText text vectors into a collection keyed by word.
// A "count dim" header is optional; limit > 0 reads only the first limit valid vectors.
// Malformed vectors are skipped and summarized in the returned report.
func Load(r io.Reader, limit int) (*core.Collection, LoadReport, error) {
	return LoadWithOptions(r, limit, LoadOptions{})
}

// LoadWithOptions reads vectors with the supplied options. In strict mode, the
// first malformed vector aborts loading and no partial collection is returned.
func LoadWithOptions(r io.Reader, limit int, options LoadOptions) (*core.Collection, LoadReport, error) {
	var report LoadReport
	if limit < 0 {
		return nil, report, fmt.Errorf("limit must not be negative, got %d", limit)
	}

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), maxLineSize)

	var c *core.Collection
	dim := 0 // set by the header or the first vector
	seenFirst := false
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := scanner.Text()
		if lineNum == 1 {
			line = strings.TrimPrefix(line, "\ufeff")
		}
		fields := strings.FieldsFunc(line, isASCIISpace)
		if len(fields) == 0 {
			continue
		}

		if !seenFirst {
			seenFirst = true
			if headerDim, ok, err := parseHeader(fields); ok {
				if err != nil {
					return nil, report, fmt.Errorf("line %d: %w", lineNum, err)
				}
				dim = headerDim
				continue
			}
		}

		vectorDim := dim
		if vectorDim == 0 {
			vectorDim = len(fields) - 1
		}
		vec, err := parseVector(fields, vectorDim)
		if err != nil {
			lineErr := fmt.Errorf("line %d: %w", lineNum, err)
			if options.Strict {
				return nil, report, lineErr
			}
			report.skip(lineNum, lineErr)
			continue
		}
		if c == nil {
			if c, err = core.NewCollection(vectorDim); err != nil {
				return nil, report, fmt.Errorf("line %d: %w", lineNum, err)
			}
			dim = vectorDim
		}
		if err := c.Insert(fields[0], vec); err != nil {
			lineErr := fmt.Errorf("line %d: %w", lineNum, err)
			if options.Strict {
				return nil, report, lineErr
			}
			report.skip(lineNum, lineErr)
			continue
		}
		if limit > 0 && c.Len() == limit {
			break
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, report, fmt.Errorf("line %d: %w", lineNum+1, err)
	}
	if c == nil {
		return nil, report, fmt.Errorf("no vectors found")
	}
	return c, report, nil
}

func (r *LoadReport) skip(line int, err error) {
	r.SkippedLines++
	if r.FirstSkippedLine == 0 {
		r.FirstSkippedLine = line
		r.FirstSkippedError = err.Error()
	}
}

// parseHeader reports whether fields are a "count dim" header: exactly two integers.
func parseHeader(fields []string) (dim int, ok bool, err error) {
	if len(fields) != 2 {
		return 0, false, nil
	}
	count, err1 := strconv.Atoi(fields[0])
	dim, err2 := strconv.Atoi(fields[1])
	if err1 != nil || err2 != nil || count < 0 || dim < 0 {
		return 0, false, nil
	}
	if dim == 0 {
		return 0, true, fmt.Errorf("header dimension must be greater than 0")
	}
	return dim, true, nil
}

// isASCIISpace splits like fastText; strings.Fields would split words containing U+00A0.
func isASCIISpace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\v', '\f', '\r', 0:
		return true
	}
	return false
}

func parseVector(fields []string, dim int) ([]float32, error) {
	values := fields[1:]
	if len(values) == 0 {
		return nil, fmt.Errorf("word %q has no values", fields[0])
	}
	if len(values) != dim {
		return nil, fmt.Errorf("word %q: expected %d values, got %d", fields[0], dim, len(values))
	}
	vec := make([]float32, dim)
	for i, s := range values {
		v, err := strconv.ParseFloat(s, 32)
		if err != nil {
			return nil, fmt.Errorf("word %q: value %d: %w", fields[0], i+1, err)
		}
		vec[i] = float32(v)
	}
	return vec, nil
}
