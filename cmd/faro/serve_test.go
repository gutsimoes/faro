package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadCollection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vectors.txt")
	if err := os.WriteFile(path, []byte("a 1 0\nbad 1 x\nb 0 1\nc 1 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	col, err := loadCollection(path, 0, 128, false, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if col.Len() != 3 || col.Dim() != 2 {
		t.Errorf("Len, Dim = %d, %d; want 3, 2", col.Len(), col.Dim())
	}

	col, err = loadCollection(path, 2, 2, true, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if col.Len() != 2 {
		t.Errorf("with -limit 2: Len = %d, want 2", col.Len())
	}

	col, err = loadCollection("", 0, 5, false, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if col.Len() != 0 || col.Dim() != 5 {
		t.Errorf("without -vectors: Len, Dim = %d, %d; want 0, 5", col.Len(), col.Dim())
	}
}

func TestLoadCollectionErrors(t *testing.T) {
	dir := t.TempDir()
	vectors := filepath.Join(dir, "vectors.txt")
	empty := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(vectors, []byte("a 1 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name   string
		path   string
		dim    int
		dimSet bool
	}{
		{"-dim does not match", vectors, 3, true},
		{"missing file", filepath.Join(dir, "missing.txt"), 128, false},
		{"no vectors", empty, 128, false},
		{"bad -dim without file", "", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := loadCollection(tc.path, 0, tc.dim, tc.dimSet, io.Discard); err == nil {
				t.Error("want an error")
			}
		})
	}
}
