package word2vec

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

// Load reads word2vec, GloVe or fastText text vectors into a collection keyed by word.
// A "count dim" header is optional; limit > 0 reads only the first limit vectors.
func Load(r io.Reader, limit int) (*core.Collection, error) {
	if limit < 0 {
		return nil, fmt.Errorf("limit must not be negative, got %d", limit)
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
					return nil, fmt.Errorf("line %d: %w", lineNum, err)
				}
				dim = headerDim
				continue
			}
		}

		if dim == 0 {
			dim = len(fields) - 1
		}
		vec, err := parseVector(fields, dim)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNum, err)
		}
		if c == nil {
			if c, err = core.NewCollection(dim); err != nil {
				return nil, fmt.Errorf("line %d: %w", lineNum, err)
			}
		}
		if err := c.Insert(fields[0], vec); err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNum, err)
		}
		if limit > 0 && c.Len() == limit {
			break
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("line %d: %w", lineNum+1, err)
	}
	if c == nil {
		return nil, fmt.Errorf("no vectors found")
	}
	return c, nil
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
