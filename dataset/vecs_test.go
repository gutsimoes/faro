package dataset

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
	"strings"
	"testing"
)

// vecsFile encodes vectors the way .fvecs and .ivecs store them.
func vecsFile(vecs ...[]uint32) []byte {
	var buf bytes.Buffer
	for _, vec := range vecs {
		binary.Write(&buf, binary.LittleEndian, int32(len(vec)))
		binary.Write(&buf, binary.LittleEndian, vec)
	}
	return buf.Bytes()
}

func floatWords(vec ...float32) []uint32 {
	words := make([]uint32, len(vec))
	for i, v := range vec {
		words[i] = math.Float32bits(v)
	}
	return words
}

func TestReadFvecs(t *testing.T) {
	file := vecsFile(floatWords(1, 2.5, -3), floatWords(0, 0, 0), floatWords(4, 5, 6))
	got, err := ReadFvecs(bytes.NewReader(file), 0)
	if err != nil {
		t.Fatal(err)
	}
	want := [][]float32{{1, 2.5, -3}, {0, 0, 0}, {4, 5, 6}}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("got %v, want %v", got, want)
	}

	got, err = ReadFvecs(bytes.NewReader(file), 2)
	if err != nil || len(got) != 2 {
		t.Errorf("limit 2: got %d vectors, %v", len(got), err)
	}
}

func TestReadIvecs(t *testing.T) {
	got, err := ReadIvecs(bytes.NewReader(vecsFile([]uint32{3, 1, 4}, []uint32{1, 5, 9})), 0)
	want := [][]int32{{3, 1, 4}, {1, 5, 9}}
	if err != nil || !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("got %v, %v; want %v", got, err, want)
	}
}

func TestReadVecsErrors(t *testing.T) {
	good := vecsFile(floatWords(1, 2), floatWords(3, 4))
	for _, tc := range []struct {
		name, want string
		file       []byte
	}{
		{"empty", "no vectors", nil},
		{"truncated dimension", "vector 2: truncated", append(slices.Clone(good), 2, 0)},
		{"truncated values", "vector 1: truncated", good[:len(good)-3]},
		{"dimension without values", "vector 2: truncated values: unexpected EOF", append(slices.Clone(good), 2, 0, 0, 0)},
		{"dimension changes", "vector 1: dimension 3, want 2", vecsFile(floatWords(1, 2), floatWords(1, 2, 3))},
		{"zero dimension", "vector 0: invalid dimension 0", vecsFile([]uint32{})},
		{"negative dimension", "vector 0: invalid dimension -1", []byte{0xff, 0xff, 0xff, 0xff}},
		{"huge dimension", "vector 0: invalid dimension", []byte{0, 0, 0, 0x7f}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ReadFvecs(bytes.NewReader(tc.file), 0)
			if err == nil || !strings.Contains(err.Error(), tc.want) || got != nil {
				t.Errorf("got %v, %v; want an error containing %q", got, err, tc.want)
			}
		})
	}
}
