// Package table reads a tabular file (CSV, TSV, semicolon-separated or .xlsx)
// into rows of text. The format is detected from the content.
package table

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// MaxBytes limits how much input, or unpacked Excel content, is read.
const MaxBytes = 200 << 20

// Table is a header row and the data rows under it.
type Table struct {
	Header []string
	Rows   [][]string
	Lines  []int // line or spreadsheet row number of each entry in Rows
}

// Read parses r. Blank rows are skipped.
func Read(r io.Reader) (*Table, error) {
	b, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxBytes {
		return nil, fmt.Errorf("file is larger than %d MB", MaxBytes>>20)
	}
	var t *Table
	switch {
	case bytes.HasPrefix(b, []byte("PK\x03\x04")):
		t, err = readXLSX(b)
	case bytes.HasPrefix(b, []byte("\xD0\xCF\x11\xE0")):
		return nil, errors.New("this is an old .xls file or a password-protected workbook: save it as an unprotected .xlsx or CSV")
	case bytes.HasPrefix(b, []byte("\xFF\xFE")), bytes.HasPrefix(b, []byte("\xFE\xFF")):
		return nil, errors.New("this file is UTF-16 text: save it as CSV UTF-8")
	default:
		t, err = readDelimited(b)
	}
	if err != nil {
		return nil, err
	}
	for i, h := range t.Header {
		t.Header[i] = clean(h)
	}
	return t, nil
}

func readDelimited(b []byte) (*Table, error) {
	b = bytes.TrimPrefix(b, []byte("\uFEFF")) // byte order mark written by Excel
	if !utf8.Valid(b) {
		// Older Windows exports: each byte is one character.
		rs := make([]rune, len(b))
		for i, c := range b {
			rs[i] = rune(c)
			if c == 0x80 {
				rs[i] = '€'
			}
		}
		b = []byte(string(rs))
	}
	cr := csv.NewReader(bytes.NewReader(b))
	cr.Comma = delimiter(b)
	cr.TrimLeadingSpace = cr.Comma != '\t' // a leading tab is an empty cell
	t := &Table{}
	for {
		row, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		line, _ := cr.FieldPos(0)
		t.add(row, line)
	}
	if t.Header == nil {
		return nil, errors.New("the file is empty")
	}
	return t, nil
}

func (t *Table) add(row []string, line int) {
	if strings.TrimSpace(strings.Join(row, "")) == "" {
		return
	}
	if t.Header == nil {
		t.Header = row
		return
	}
	t.Rows = append(t.Rows, row)
	t.Lines = append(t.Lines, line)
}

// delimiter picks the separator that occurs most in the first line, outside quotes.
func delimiter(b []byte) rune {
	counts := map[rune]int{}
	quoted := false
	for _, r := range string(bytes.TrimLeft(b, "\r\n")) {
		if r == '"' {
			quoted = !quoted
		}
		if r == '\n' && !quoted {
			break
		}
		if !quoted {
			counts[r]++
		}
	}
	best := ','
	for _, d := range []rune{'\t', ';', '|'} {
		if counts[d] > counts[best] {
			best = d
		}
	}
	return best
}

func clean(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(s, "\u00A0", " "))
}
