package dataset

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

// maxVecsDim rejects a corrupt dimension before allocating for it.
const maxVecsDim = 1 << 16

// ReadFvecs reads float vectors in the .fvecs format of the TEXMEX corpus (SIFT):
// each vector is a little-endian int32 dimension followed by that many float32 values.
// It reads at most limit vectors, or all of them if limit <= 0.
func ReadFvecs(r io.Reader, limit int) ([][]float32, error) {
	var vecs [][]float32
	err := readVecs(r, limit, func(words []uint32) {
		vec := make([]float32, len(words))
		for i, w := range words {
			vec[i] = math.Float32frombits(w)
		}
		vecs = append(vecs, vec)
	})
	if err != nil {
		return nil, err
	}
	return vecs, nil
}

// ReadIvecs reads integer vectors in the .ivecs format, used for SIFT ground truth.
// It reads at most limit vectors, or all of them if limit <= 0.
func ReadIvecs(r io.Reader, limit int) ([][]int32, error) {
	var vecs [][]int32
	err := readVecs(r, limit, func(words []uint32) {
		vec := make([]int32, len(words))
		for i, w := range words {
			vec[i] = int32(w)
		}
		vecs = append(vecs, vec)
	})
	if err != nil {
		return nil, err
	}
	return vecs, nil
}

// readVecs passes the raw words of each vector to add. The words slice is reused.
func readVecs(r io.Reader, limit int, add func(words []uint32)) error {
	br := bufio.NewReaderSize(r, 1<<20)
	var header [4]byte
	var buf []byte
	var words []uint32
	dim, n := 0, 0
	for ; limit <= 0 || n < limit; n++ {
		if _, err := io.ReadFull(br, header[:]); err == io.EOF {
			break
		} else if err != nil {
			return fmt.Errorf("vector %d: truncated dimension: %w", n, err)
		}
		d := int32(binary.LittleEndian.Uint32(header[:]))
		if d <= 0 || d > maxVecsDim {
			return fmt.Errorf("vector %d: invalid dimension %d", n, d)
		}
		if dim == 0 {
			dim = int(d)
			buf, words = make([]byte, 4*dim), make([]uint32, dim)
		} else if int(d) != dim {
			return fmt.Errorf("vector %d: dimension %d, want %d", n, d, dim)
		}
		if _, err := io.ReadFull(br, buf); err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return fmt.Errorf("vector %d: truncated values: %w", n, err)
		}
		for i := range words {
			words[i] = binary.LittleEndian.Uint32(buf[4*i:])
		}
		add(words)
	}
	if n == 0 {
		return errors.New("no vectors")
	}
	return nil
}
