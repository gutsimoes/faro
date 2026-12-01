package core

import (
	"bytes"
	"encoding/binary"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func assertCollectionEqual(t *testing.T, got *Collection, want *Collection) {
	t.Helper()

	if got.dim != want.dim {
		t.Fatalf("dim mismatch: got %d, want %d", got.dim, want.dim)
	}
	if !slices.Equal(got.ids, want.ids) {
		t.Fatalf("ids mismatch: got %v, want %v", got.ids, want.ids)
	}
	if !slices.Equal(got.data, want.data) {
		t.Fatalf("data mismatch: got %v, want %v", got.data, want.data)
	}
	if !maps.Equal(got.pos, want.pos) {
		t.Fatalf("pos map mismatch: got %v, want %v", got.pos, want.pos)
	}
}

func TestSaveLoad_RoundTrip(t *testing.T) {
	tests := []struct {
		name string
		col  *Collection
	}{
		{
			name: "empty collection",
			col: &Collection{
				dim:  4,
				ids:  []string{},
				data: []float32{},
				pos:  map[string]int{},
			},
		},
		{
			name: "single vector",
			col: &Collection{
				dim:  3,
				ids:  []string{"commits_crimes_with_both_direction_AND_magnitude"},
				data: []float32{0.1, -2.5, 3.14159},
				pos:  map[string]int{"commits_crimes_with_both_direction_AND_magnitude": 0},
			},
		},
		{
			name: "multiple vectors with unicode and empty id",
			col: &Collection{
				dim:  2,
				ids:  []string{"", "vec-alpha", "ベクトル-β"},
				data: []float32{1.0, 2.0, -3.5, 4.25, 0.0, 99.9},
				pos: map[string]int{
					"":          0,
					"vec-alpha": 1,
					"ベクトル-β":    2,
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer

			if err := tc.col.Save(&buf); err != nil {
				t.Fatalf("Save() unexpected error: %v", err)
			}

			loaded, err := Load(&buf)
			if err != nil {
				t.Fatalf("Load() unexpected error: %v", err)
			}

			assertCollectionEqual(t, loaded, tc.col)
		})
	}
}

func TestSaveLoad_ChunkBoundary(t *testing.T) {
	// 64 dimensions and 100 vectors = 6400 data points. Ensures full chunk read (maxChunk = 4096) and partial chunk read after.
	const (
		dim         = 64
		vectorCount = 100
	)

	ids := make([]string, vectorCount)
	data := make([]float32, vectorCount*dim)
	pos := make(map[string]int, vectorCount)

	for idPosition := range vectorCount {
		id := filepath.Join("ns", string(rune('A'+(idPosition%26)))+"-"+string(rune('0'+(idPosition%10)))+"-"+itoa(idPosition))
		ids[idPosition] = id
		pos[id] = idPosition
		for j := range dim {
			data[idPosition*dim+j] = float32(idPosition*dim+j) * 0.25
		}
	}

	orig := &Collection{
		dim:  dim,
		ids:  ids,
		data: data,
		pos:  pos,
	}

	var buf bytes.Buffer
	if err := orig.Save(&buf); err != nil {
		t.Fatalf("Save() failed: %v", err)
	}

	loaded, err := Load(&buf)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	assertCollectionEqual(t, loaded, orig)
}

func TestLoad_Errors(t *testing.T) {
	// Build one valid snapshot to mutate for truncation/corruption subtests.
	validCol := &Collection{
		dim:  2,
		ids:  []string{"a", "b"},
		data: []float32{1, 2, 3, 4},
		pos:  map[string]int{"a": 0, "b": 1},
	}
	var validBuf bytes.Buffer
	if err := validCol.Save(&validBuf); err != nil {
		t.Fatalf("setup Save() failed: %v", err)
	}
	validBytes := validBuf.Bytes()

	// Copies how header creation functions in Save
	makeHeader := func(ver, dim, count uint32) []byte {
		b := make([]byte, 0, 16)
		b = append(b, []byte(fileFlag)...)
		var hdr [12]byte
		binary.LittleEndian.PutUint32(hdr[0:4], ver)
		binary.LittleEndian.PutUint32(hdr[4:8], dim)
		binary.LittleEndian.PutUint32(hdr[8:12], count)
		return append(b, hdr[:]...)
	}

	// Build a payload with duplicate IDs ("dup" twice).
	dupPayload := makeHeader(fileFormatVersion, 1, 2)
	for range 2 {
		var lenBuf [4]byte
		// 3 = length of id, similar to how it works in Save
		binary.LittleEndian.PutUint32(lenBuf[:], 3)
		dupPayload = append(dupPayload, lenBuf[:]...)
		dupPayload = append(dupPayload, []byte("dup")...)
	}

	// Replace the closing "FARO" flag with "BAD!".
	badEndFlag := slices.Clone(validBytes)
	copy(badEndFlag[len(badEndFlag)-len(fileFlag):], "BAD!")

	var nanBuf bytes.Buffer
	nanCol := &Collection{
		dim:  2,
		ids:  []string{"non-finite-vec"},
		data: []float32{1.0, float32(math.NaN())},
		pos:  map[string]int{"non-finite-vec": 0},
	}
	if err := nanCol.Save(&nanBuf); err != nil {
		t.Fatalf("setup Save() failed: %v", err)
	}

	tests := []struct {
		name    string
		payload []byte
	}{
		{
			name:    "empty input",
			payload: nil,
		},
		{
			name:    "invalid start flag",
			payload: []byte("NOPE_rest_of_file"),
		},
		{
			name:    "truncated header",
			payload: []byte("FARO\x01\x00"),
		},
		{
			name:    "unsupported version",
			payload: makeHeader(99, 3, 0),
		},
		{
			name:    "zero dimension",
			payload: makeHeader(fileFormatVersion, 0, 0),
		},
		{
			name:    "dimension times count overflows int",
			payload: makeHeader(fileFormatVersion, math.MaxUint32, math.MaxUint32),
		},
		{
			name:    "truncated id length prefix",
			payload: append(makeHeader(fileFormatVersion, 2, 1), 0x05, 0x00),
		},
		{
			name:    "truncated id bytes",
			payload: append(makeHeader(fileFormatVersion, 2, 1), 0x0a, 0x00, 0x00, 0x00, 'a', 'b'),
		},
		{
			name:    "duplicate id in snapshot",
			payload: dupPayload,
		},
		{
			name:    "truncated vector floats",
			payload: validBytes[:len(validBytes)-len(fileFlag)-2],
		},
		{
			name:    "invalid end flag",
			payload: badEndFlag,
		},
		{
			name:    "trailing bytes after end flag",
			payload: append(slices.Clone(validBytes), 0x00),
		},
		{
			name:    "non-finite float in vector data",
			payload: nanBuf.Bytes(),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Load(bytes.NewReader(tc.payload))
			if err == nil {
				t.Fatalf("Load() succeeded unexpectedly, got collection: %+v", got)
			}
			if got != nil {
				t.Fatalf("Load() returned non-nil collection on error: %+v", got)
			}
		})
	}
}

func TestSaveFileAndLoadFile(t *testing.T) {
	dir := t.TempDir()
	col := &Collection{
		dim:  3,
		ids:  []string{"v1", "v2"},
		data: []float32{1, 2, 3, 4, 5, 6},
		pos:  map[string]int{"v1": 0, "v2": 1},
	}

	// Extensionless filename should append ".faro" automatically.
	if err := col.SaveFile(dir, "snapshot"); err != nil {
		t.Fatalf("SaveFile() failed: %v", err)
	}

	expectedPath := filepath.Join(dir, "snapshot.faro")
	if _, err := os.Stat(expectedPath); err != nil {
		t.Fatalf("expected file %q to exist: %v", expectedPath, err)
	}

	loaded, err := LoadFile(expectedPath)
	if err != nil {
		t.Fatalf("LoadFile() failed: %v", err)
	}
	assertCollectionEqual(t, loaded, col)

	// Missing file should return an error.
	if _, err := LoadFile(filepath.Join(dir, "does-not-exist.faro")); err == nil {
		t.Fatalf("LoadFile() expected error for missing file, got nil")
	}

	// Non-existent parent directory should return an error on SaveFile.
	if err := col.SaveFile(filepath.Join(dir, "missing-subdir"), "snapshot"); err == nil {
		t.Fatalf("SaveFile() expected error for missing directory, got nil")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
