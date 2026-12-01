package core

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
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

// Load reads a binary snapshot from r and reconstructs a Collection.
func Load(r io.Reader) (*Collection, error) {
	br := bufio.NewReader(r)

	// Check for starting "FARO" flag
	var flagBuffer [len(fileFlag)]byte
	if _, err := io.ReadFull(br, flagBuffer[:]); err != nil {
		return nil, fmt.Errorf("read start flag: %w", err)
	}
	if string(flagBuffer[:]) != fileFlag {
		return nil, fmt.Errorf("invalid start flag: got %q, wanted %q", flagBuffer, fileFlag)
	}

	// Read and validate (check file version -> dimension -> vector count) 12-byte header
	var header [12]byte
	if _, err := io.ReadFull(br, header[:]); err != nil {
		return nil, fmt.Errorf("read header: %w", err)
	}

	version := binary.LittleEndian.Uint32(header[0:4])
	if version != fileFormatVersion {
		return nil, fmt.Errorf("unsupported format version: got %d, wanted %d", version, fileFormatVersion)
	}

	dimensionU32 := binary.LittleEndian.Uint32(header[4:8])
	vectorCountU32 := binary.LittleEndian.Uint32(header[8:12])
	if uint64(dimensionU32) > uint64(math.MaxInt) || uint64(vectorCountU32) > uint64(math.MaxInt) {
		return nil, fmt.Errorf("dimension and/or vector count exceed platform int size (integer overflow)")
	}

	dimension := int(dimensionU32)
	vectorCount := int(vectorCountU32)
	if dimension <= 0 {
		return nil, fmt.Errorf("invalid dimension: %d (greater than 0 expected)", dimension)
	}
	if vectorCount > 0 && dimension > math.MaxInt/vectorCount {
		return nil, fmt.Errorf("collection size overflows int (dim=%d, count=%d)", dimension, vectorCount)
	}

	// Read length-prefixed IDs and rebuild the collection lookup map
	ids := make([]string, 0)
	pos := make(map[string]int)
	var lenPrefix [4]byte
	var idBuffer bytes.Buffer

	for idPosition := 0; idPosition < vectorCount; idPosition++ {
		if _, err := io.ReadFull(br, lenPrefix[:]); err != nil {
			return nil, fmt.Errorf("read id length at index %d: %w", idPosition, err)
		}
		idLength := binary.LittleEndian.Uint32(lenPrefix[:])

		idBuffer.Reset()
		if _, err := io.CopyN(&idBuffer, br, int64(idLength)); err != nil {
			return nil, fmt.Errorf("read id at index %d: %w", idPosition, err)
		}

		id := idBuffer.String()
		if _, exists := pos[id]; exists {
			return nil, fmt.Errorf("duplicate id %q in snapshot", id)
		}
		pos[id] = idPosition
		ids = append(ids, id)
	}

	// Read raw float32 vector data in chunks to prevent fatal memory errors due to corruption
	totalFloats := vectorCount * dimension
	data := make([]float32, 0)
	const maxChunk = 4096
	chunk := make([]float32, min(totalFloats, maxChunk))

	for remaining := totalFloats; remaining > 0; {
		n := min(remaining, len(chunk))
		if err := binary.Read(br, binary.LittleEndian, chunk[:n]); err != nil {
			return nil, fmt.Errorf("read vector data: %w", err)
		}
		data = append(data, chunk[:n]...)
		remaining -= n
	}

	// Verify ending flag (Last bytes)
	if _, err := io.ReadFull(br, flagBuffer[:]); err != nil {
		return nil, fmt.Errorf("read end flag: %w", err)
	}
	if string(flagBuffer[:]) != fileFlag {
		return nil, fmt.Errorf("invalid end flag: got %q, want %q", flagBuffer, fileFlag)
	}

	// Check for trailing data after end flag
	var extra [1]byte
	if _, err := io.ReadFull(br, extra[:]); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("unexpected trailing data after end flag")
		}
		return nil, fmt.Errorf("verify end of stream: %w", err)
	}

	returnCollection := &Collection{
		dim:  dimension,
		ids:  ids,
		data: data,
		pos:  pos,
	}

	for i := range vectorCount {
		vec := returnCollection.data[i*dimension : (i+1)*dimension]
		if err := returnCollection.validate(vec); err != nil {
			return nil, fmt.Errorf("corrupted vector at index %d (id %q): %w", i, ids[i], err)
		}
	}

	return returnCollection, nil
}

// SaveFile writes the collection to path on disk
func (c *Collection) SaveFile(directoryPath string, fileName string) (err error) {
	if err := validateFileName(fileName); err != nil {
		return err
	}

	fileName += ".faro"

	if len(fileName) > 255 {
		return fmt.Errorf("file name %q too long: exceeds 255 bytes", fileName)
	}

	file, err := os.Create(filepath.Join(directoryPath, fileName))

	if err != nil {
		return err
	}

	defer func() {
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
	}()

	return c.Save(file)
}

func validateFileName(name string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("file name cannot be empty")
	}

	if name == "." || name == ".." {
		return fmt.Errorf("invalid file name %q", name)
	}

	if strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("file name %q cannot contain path separators", name)
	}

	if strings.ContainsRune(name, '\x00') {
		return fmt.Errorf("file name %q cannot contain null bytes", name)
	}

	return nil
}

// LoadFile opens path from disk and loads a Collection from it.
func LoadFile(filePath string) (*Collection, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	return Load(file)
}
