package covdb

import (
	"bytes"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// ErrNotSelect is returned when `pwcov db query --sql` receives anything but one SELECT statement.
var ErrNotSelect = errors.New("only a single SELECT statement (optionally starting with WITH) is accepted")

// stripLeadingComments removes leading whitespace, `-- line` comments and `/* block */` comments.
func stripLeadingComments(s string) string {
	for {
		s = strings.TrimLeft(s, " \t\r\n")
		switch {
		case strings.HasPrefix(s, "--"):
			nl := strings.IndexByte(s, '\n')
			if nl < 0 {
				return ""
			}
			s = s[nl+1:]
		case strings.HasPrefix(s, "/*"):
			end := strings.Index(s, "*/")
			if end < 0 {
				return ""
			}
			s = s[end+2:]
		default:
			return s
		}
	}
}

// hasSecondStatement reports whether a `;` outside string literals, quoted identifiers and comments
// is followed by more SQL text.
func hasSecondStatement(s string) bool {
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == '\'' || c == '"' || c == '`':
			i++
			for i < len(s) {
				if s[i] == c {
					if i+1 < len(s) && s[i+1] == c {
						i += 2
						continue
					}
					break
				}
				i++
			}
			i++
		case c == '[':
			end := strings.IndexByte(s[i:], ']')
			if end < 0 {
				return false
			}
			i += end + 1
		case c == '-' && i+1 < len(s) && s[i+1] == '-':
			nl := strings.IndexByte(s[i:], '\n')
			if nl < 0 {
				return false
			}
			i += nl + 1
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return false
			}
			i += end + 4
		case c == ';':
			return stripLeadingComments(s[i+1:]) != ""
		default:
			i++
		}
	}
	return false
}

// ValidateSelect accepts exactly one statement that starts with SELECT or WITH.
// The connection is additionally opened read-only, so a data-modifying statement hidden
// behind WITH is rejected by SQLite itself.
func ValidateSelect(query string) error {
	body := stripLeadingComments(query)
	upper := strings.ToUpper(body)
	if !(startsWithKeyword(upper, "SELECT") || startsWithKeyword(upper, "WITH")) {
		return ErrNotSelect
	}
	if hasSecondStatement(body) {
		return ErrNotSelect
	}
	return nil
}

func startsWithKeyword(upper, keyword string) bool {
	if !strings.HasPrefix(upper, keyword) {
		return false
	}
	if len(upper) == len(keyword) {
		return true
	}
	next := upper[len(keyword)]
	return !(next >= 'A' && next <= 'Z') && !(next >= '0' && next <= '9') && next != '_'
}

// SQLResult is the tabular result of a read-only SQL query.
type SQLResult struct {
	Columns []string
	Rows    [][]any
}

// RunSelect validates and executes one read-only SELECT statement.
func RunSelect(db *sql.DB, query string) (*SQLResult, error) {
	if err := ValidateSelect(query); err != nil {
		return nil, err
	}
	rows, err := db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	res := &SQLResult{Columns: cols, Rows: [][]any{}}
	for rows.Next() {
		values := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range values {
			ptrs[i] = &values[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		for i, v := range values {
			if b, ok := v.([]byte); ok {
				if utf8.Valid(b) {
					values[i] = string(b)
				} else {
					values[i] = fmt.Sprintf("x'%x'", b)
				}
			}
		}
		res.Rows = append(res.Rows, values)
	}
	return res, rows.Err()
}

func cellString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	default:
		return fmt.Sprint(t)
	}
}

// WriteJSON prints the rows as a JSON array of objects, keeping the column order of the query.
func (r *SQLResult) WriteJSON(w io.Writer) error {
	var buf bytes.Buffer
	buf.WriteString("[")
	for i, row := range r.Rows {
		if i > 0 {
			buf.WriteString(",")
		}
		buf.WriteString("\n  {")
		for j, col := range r.Columns {
			if j > 0 {
				buf.WriteString(", ")
			}
			key, err := json.Marshal(col)
			if err != nil {
				return err
			}
			val, err := json.Marshal(row[j])
			if err != nil {
				return err
			}
			buf.Write(key)
			buf.WriteString(": ")
			buf.Write(val)
		}
		buf.WriteString("}")
	}
	if len(r.Rows) > 0 {
		buf.WriteString("\n")
	}
	buf.WriteString("]\n")
	_, err := w.Write(buf.Bytes())
	return err
}

// WriteCSV prints the rows as CSV with a header line.
func (r *SQLResult) WriteCSV(w io.Writer) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(r.Columns); err != nil {
		return err
	}
	for _, row := range r.Rows {
		rec := make([]string, len(row))
		for i, v := range row {
			rec[i] = cellString(v)
		}
		if err := cw.Write(rec); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// WriteTable prints the rows as an aligned plain-text table.
func (r *SQLResult) WriteTable(w io.Writer) error {
	widths := make([]int, len(r.Columns))
	for i, c := range r.Columns {
		widths[i] = utf8.RuneCountInString(c)
	}
	cells := make([][]string, len(r.Rows))
	for i, row := range r.Rows {
		cells[i] = make([]string, len(row))
		for j, v := range row {
			s := strings.ReplaceAll(cellString(v), "\n", " ")
			cells[i][j] = s
			widths[j] = max(widths[j], utf8.RuneCountInString(s))
		}
	}
	var buf bytes.Buffer
	writeRow := func(values []string) {
		for j, v := range values {
			if j > 0 {
				buf.WriteString("  ")
			}
			buf.WriteString(v)
			if j < len(values)-1 {
				buf.WriteString(strings.Repeat(" ", widths[j]-utf8.RuneCountInString(v)))
			}
		}
		buf.WriteString("\n")
	}
	writeRow(r.Columns)
	seps := make([]string, len(widths))
	for i, wdt := range widths {
		seps[i] = strings.Repeat("-", wdt)
	}
	writeRow(seps)
	for _, row := range cells {
		writeRow(row)
	}
	_, err := w.Write(buf.Bytes())
	return err
}
