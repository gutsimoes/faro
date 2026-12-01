package core

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"math"
)

const (
	fileFlag          = "FARO"
	fileFormatVersion = uint32(1)
)

// Save writes a binary snapshot of the collection to w.
func (c *Collection) Save(w io.Writer) error {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if len(c.ids) > math.MaxUint32 || c.dim > math.MaxUint32 {
		return fmt.Errorf("Collection too large to serialize (Collection dimension or amount of ids reaches integer overflow)")
	}

	bw := bufio.NewWriter(w)

	// Begin file with flag
	if _, err := bw.WriteString(fileFlag); err != nil {
		return err
	}

	// Insert metadata - file format version, collection dimension size, and vector count, respectively, amounting to 12 bytes
	var header [12]byte
	binary.LittleEndian.PutUint32(header[0:4], fileFormatVersion)
	binary.LittleEndian.PutUint32(header[4:8], uint32(c.dim))
	binary.LittleEndian.PutUint32(header[8:12], uint32(len(c.ids)))
	if _, err := bw.Write(header[:]); err != nil {
		return err
	}

	// IDs prefixed with length
	var lenPrefix [4]byte
	for _, id := range c.ids {
		if len(id) > math.MaxUint32 {
			return fmt.Errorf("id too long to serialize (id name too long)")
		}
		binary.LittleEndian.PutUint32(lenPrefix[:], uint32(len(id)))
		if _, err := bw.Write(lenPrefix[:]); err != nil {
			return err
		}
		if _, err := bw.WriteString(id); err != nil {
			return err
		}
	}

	// Raw float32 data
	if err := binary.Write(bw, binary.LittleEndian, c.data); err != nil {
		return err
	}

	// End file with flag
	if _, err := bw.WriteString(fileFlag); err != nil {
		return err
	}

	return bw.Flush()
}
