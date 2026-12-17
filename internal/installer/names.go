package installer

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"io"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

// canonicalRE is compiled on first use, as are the package's other regular
// expressions, so that the orochi command, which links the package, does
// not compile them each time it starts.
var canonicalRE = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`[-_.]+`) })

// canonicalizeName is packaging.utils.canonicalize_name.
func canonicalizeName(name string) string {
	return strings.ToLower(canonicalRE().ReplaceAllString(name, "-"))
}

// pySplitLines splits text as Python's str.splitlines() does.
func pySplitLines(text string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(text); {
		r, size := rune(text[i]), 1
		if r >= 0x80 {
			r, size = utf8.DecodeRuneInString(text[i:])
		}
		end := -1
		switch r {
		case '\n', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
			end = i + size
		case '\r':
			end = i + 1
			if i+1 < len(text) && text[i+1] == '\n' {
				end = i + 2
			}
		}
		if end >= 0 {
			lines = append(lines, text[start:i])
			start, i = end, end
			continue
		}
		i += size
	}
	if start < len(text) {
		lines = append(lines, text[start:])
	}
	return lines
}

// readCSV reads the rows of a RECORD as csv.reader(text.splitlines())
// does: each line is a row, fields may be quoted.
func readCSV(text string) ([][]string, error) {
	var rows [][]string
	for _, line := range pySplitLines(text) {
		if line == "" {
			continue
		}
		r := csv.NewReader(strings.NewReader(line))
		r.FieldsPerRecord = -1
		r.LazyQuotes = true
		r.ReuseRecord = false
		row, err := r.Read()
		if err == io.EOF {
			continue
		}
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// writeCSV writes rows as Python's csv.writer with the default dialect
// (excel: "\r\n" line ends, quotes only around fields that hold a comma, a
// quote or a line end).
func writeCSV(rows [][]string) []byte {
	var b bytes.Buffer
	w := bufio.NewWriter(&b)
	for _, row := range rows {
		for i, f := range row {
			if i > 0 {
				w.WriteByte(',')
			}
			if strings.ContainsAny(f, ",\"\r\n") {
				w.WriteByte('"')
				w.WriteString(strings.ReplaceAll(f, `"`, `""`))
				w.WriteByte('"')
			} else {
				w.WriteString(f)
			}
		}
		w.WriteString("\r\n")
	}
	w.Flush()
	return b.Bytes()
}

// parseHeaders reads RFC 822 headers as email.parser.Parser reads WHEEL
// and METADATA: the first value of each name (case-insensitive), up to the
// first empty line; continuation lines are joined.
func parseHeaders(text string) map[string]string {
	h := map[string]string{}
	var last string
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if line == "" {
			break
		}
		if (line[0] == ' ' || line[0] == '\t') && last != "" {
			h[last] += "\n" + line
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			last = ""
			continue
		}
		key := strings.ToLower(name)
		if _, seen := h[key]; seen {
			last = ""
			continue
		}
		h[key] = strings.TrimLeft(value, " \t")
		last = key
	}
	return h
}

// entryPoint is an entry point of entry_points.txt.
type entryPoint struct{ group, name, value string }

// parseEntryPoints reads entry_points.txt as importlib.metadata does
// (Sectioned.section_pairs): stripped lines, without empty lines and
// comments; "[group]" starts a group; other lines are "name = value".
func parseEntryPoints(text string) []entryPoint {
	var eps []entryPoint
	group, inGroup := "", false
	for _, line := range pySplitLines(text) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			group, inGroup = strings.Trim(line, "[]"), true
			continue
		}
		if !inGroup {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		eps = append(eps, entryPoint{group, strings.TrimSpace(name), strings.TrimSpace(value)})
	}
	return eps
}
