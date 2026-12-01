package word2vec

import (
	"bufio"
	"io"
	"strconv"
)

// WriteText writes a "count dim" header, then each word and its values.
// Values use the shortest form that parses back to the same float32.
func (m *Model) WriteText(w io.Writer) error {
	out := bufio.NewWriter(w)
	line := strconv.AppendInt(nil, int64(len(m.Words)), 10)
	line = append(line, ' ')
	line = strconv.AppendInt(line, int64(m.Dim), 10)
	line = append(line, '\n')
	if _, err := out.Write(line); err != nil {
		return err
	}
	for i, word := range m.Words {
		line = append(line[:0], word...)
		for _, v := range m.Vectors[i*m.Dim : (i+1)*m.Dim] {
			line = append(line, ' ')
			line = strconv.AppendFloat(line, float64(v), 'g', -1, 32)
		}
		line = append(line, '\n')
		if _, err := out.Write(line); err != nil {
			return err
		}
	}
	return out.Flush()
}
