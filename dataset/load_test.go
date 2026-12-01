package dataset

import (
	"slices"
	"strings"
	"testing"
)

func TestLoadValid(t *testing.T) {
	tests := []struct {
		name  string
		input string
		limit int
		want  map[string][]float32
	}{
		{
			name:  "with header",
			input: "2 3\nking 0.1 0.2 0.3\nqueen -1 2.5 0\n",
			want:  map[string][]float32{"king": {0.1, 0.2, 0.3}, "queen": {-1, 2.5, 0}},
		},
		{
			name:  "without header",
			input: "the 1 2\nof 3 4\nand 5 6\n",
			want:  map[string][]float32{"the": {1, 2}, "of": {3, 4}, "and": {5, 6}},
		},
		{
			name:  "BOM",
			input: "\ufeff1 2\nword 7 8\n",
			want:  map[string][]float32{"word": {7, 8}},
		},
		{
			name:  "BOM without header",
			input: "\ufeffword 7 8\n",
			want:  map[string][]float32{"word": {7, 8}},
		},
		{
			name:  "blank lines and CRLF",
			input: "\r\n\n2 2\r\n\r\na 1 2\r\n   \nb 3 4\r\n\n",
			want:  map[string][]float32{"a": {1, 2}, "b": {3, 4}},
		},
		{
			// fastText words can contain a no-break space.
			name:  "no-break space inside a word",
			input: "a 1 2\nfoo bar 3 4\n",
			want:  map[string][]float32{"a": {1, 2}, "foo bar": {3, 4}},
		},
		{
			name:  "limit with header",
			input: "3 2\na 1 2\nb 3 4\nc 5 6\n",
			limit: 2,
			want:  map[string][]float32{"a": {1, 2}, "b": {3, 4}},
		},
		{
			name:  "limit without header",
			input: "a 1 2\nb 3 4\nc 5 6\n",
			limit: 1,
			want:  map[string][]float32{"a": {1, 2}},
		},
		{
			name:  "limit stops before a bad line",
			input: "a 1 2\nb 3 4\nc oops\n",
			limit: 2,
			want:  map[string][]float32{"a": {1, 2}, "b": {3, 4}},
		},
		{
			name:  "limit larger than file",
			input: "a 1 2\n",
			limit: 10,
			want:  map[string][]float32{"a": {1, 2}},
		},
		{
			name:  "header count is not enforced",
			input: "100 2\na 1 2\n",
			want:  map[string][]float32{"a": {1, 2}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, report, err := Load(strings.NewReader(tt.input), tt.limit)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if report.SkippedLines != 0 {
				t.Errorf("SkippedLines = %d, want 0", report.SkippedLines)
			}
			if c.Len() != len(tt.want) {
				t.Errorf("Len() = %d, want %d", c.Len(), len(tt.want))
			}
			for word, vec := range tt.want {
				if c.Dim() != len(vec) {
					t.Errorf("Dim() = %d, want %d", c.Dim(), len(vec))
				}
				got, found := c.Get(word)
				if !found || !slices.Equal(got, vec) {
					t.Errorf("Get(%q) = %v, %t; want %v, true", word, got, found, vec)
				}
			}
		})
	}
}

func TestLoadErrors(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		limit    int
		wantLine string // empty when the error is not tied to a line
	}{
		{"negative limit", "a 1 2\n", -1, ""},
		{"empty input", "", 0, ""},
		{"only blank lines", "\n  \n\r\n", 0, ""},
		{"header only", "0 300\n", 0, ""},
		{"header with dim 0", "5 0\na 1\n", 0, "line 1"},
		{"wrong dimension vs header", "2 3\na 1 2 3\nb 1 2\n", 0, "line 3"},
		{"wrong dimension vs first line", "a 1 2\n\nb 1 2 3\n", 0, "line 3"},
		{"word without values", "a\n", 0, "line 1"},
		{"non-numeric value", "a 1 2\nb 1 x\n", 0, "line 2"},
		{"NaN", "2 2\na 1 2\nb NaN 0\n", 0, "line 3"},
		{"Inf", "a 1 2\nb 0 +Inf\n", 0, "line 2"},
		{"out of float32 range", "a 1 1e300\n", 0, "line 1"},
		{"duplicate word", "a 1 2\nb 3 4\na 5 6\n", 0, "line 3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _, err := LoadWithOptions(strings.NewReader(tt.input), tt.limit, LoadOptions{Strict: true})
			if err == nil {
				t.Fatalf("Load = %v, nil; want error", c)
			}
			if c != nil {
				t.Errorf("Load returned a collection together with error %v", err)
			}
			if tt.wantLine != "" && !strings.Contains(err.Error(), tt.wantLine) {
				t.Errorf("error %q does not mention %q", err, tt.wantLine)
			}
		})
	}
}

func TestLoadSkipsMalformedVectors(t *testing.T) {
	input := "bad nope\nvalid 1 2\na 3 4\nvalid 5 6\nwrong 7\nlast 8 9\n"
	c, report, err := Load(strings.NewReader(input), 0)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if report.SkippedLines != 3 {
		t.Errorf("SkippedLines = %d, want 3", report.SkippedLines)
	}
	if report.FirstSkippedLine != 1 {
		t.Errorf("FirstSkippedLine = %d, want 1", report.FirstSkippedLine)
	}
	if !strings.Contains(report.FirstSkippedError, "invalid syntax") {
		t.Errorf("FirstSkippedError = %q, want numeric parse error", report.FirstSkippedError)
	}
	if c.Len() != 3 {
		t.Fatalf("Len() = %d, want 3", c.Len())
	}
	for word, want := range map[string][]float32{
		"valid": {1, 2},
		"a":     {3, 4},
		"last":  {8, 9},
	} {
		got, found := c.Get(word)
		if !found || !slices.Equal(got, want) {
			t.Errorf("Get(%q) = %v, %t; want %v, true", word, got, found, want)
		}
	}
}

func TestLoadLongLine(t *testing.T) {
	// ~120 KB, past bufio.Scanner's default 64 KB limit.
	var b strings.Builder
	b.WriteString("long")
	const dim = 20000
	for range dim {
		b.WriteString(" 0.123")
	}
	c, _, err := Load(strings.NewReader(b.String()), 0)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Dim() != dim {
		t.Errorf("Dim() = %d, want %d", c.Dim(), dim)
	}
}
