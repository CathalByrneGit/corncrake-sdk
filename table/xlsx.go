package table

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
)

// A deliberately small .xlsx reader: first visible sheet, cell values only.
// Formula cells give their last saved result.

type xText struct {
	T string `xml:"t"`
	R []struct {
		T string `xml:"t"`
	} `xml:"r"`
}

func (x xText) String() string {
	s := x.T
	for _, r := range x.R {
		s += r.T
	}
	return s
}

func readXLSX(b []byte) (*Table, error) {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, fmt.Errorf("opening Excel file: %w", err)
	}
	budget := int64(MaxBytes)
	load := func(name string, v any) error {
		f, err := z.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		lr := &io.LimitedReader{R: f, N: budget}
		err = xml.NewDecoder(lr).Decode(v)
		budget = lr.N
		if budget <= 0 {
			return fmt.Errorf("Excel content unpacks to more than %d MB", MaxBytes>>20)
		}
		return err
	}

	var wb struct {
		Sheets []struct {
			State string `xml:"state,attr"`
			RID   string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sheets>sheet"`
	}
	if err := load("xl/workbook.xml", &wb); err != nil {
		return nil, fmt.Errorf("not a readable .xlsx workbook: %w", err)
	}
	var rels struct {
		R []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if err := load("xl/_rels/workbook.xml.rels", &rels); err != nil {
		return nil, fmt.Errorf("not a readable .xlsx workbook: %w", err)
	}
	sheet := ""
	for _, s := range wb.Sheets {
		if s.State != "" && s.State != "visible" {
			continue
		}
		for _, r := range rels.R {
			if r.ID == s.RID {
				if strings.HasPrefix(r.Target, "/") {
					sheet = r.Target[1:]
				} else {
					sheet = path.Join("xl", r.Target)
				}
			}
		}
		break
	}
	if sheet == "" {
		return nil, errors.New("the workbook has no visible sheet")
	}

	var shared struct {
		SI []xText `xml:"si"`
	}
	if _, err := z.Open("xl/sharedStrings.xml"); err == nil {
		if err := load("xl/sharedStrings.xml", &shared); err != nil {
			return nil, fmt.Errorf("reading shared strings: %w", err)
		}
	}

	var ws struct {
		Rows []struct {
			N     int `xml:"r,attr"`
			Cells []struct {
				Ref string `xml:"r,attr"`
				T   string `xml:"t,attr"`
				V   string `xml:"v"`
				IS  xText  `xml:"is"`
			} `xml:"c"`
		} `xml:"sheetData>row"`
	}
	if err := load(sheet, &ws); err != nil {
		return nil, fmt.Errorf("reading sheet: %w", err)
	}

	t := &Table{}
	prev := 0
	for _, r := range ws.Rows {
		if r.N == 0 {
			r.N = prev + 1
		}
		prev = r.N
		var row []string
		for _, c := range r.Cells {
			col := len(row)
			if c.Ref != "" {
				if col, err = column(c.Ref); err != nil {
					return nil, err
				}
			}
			for len(row) <= col {
				row = append(row, "")
			}
			switch c.T {
			case "s":
				var i int
				if _, err := fmt.Sscan(c.V, &i); err != nil || i < 0 || i >= len(shared.SI) {
					return nil, fmt.Errorf("cell %s refers to missing text", c.Ref)
				}
				row[col] = shared.SI[i].String()
			case "inlineStr":
				row[col] = c.IS.String()
			case "b":
				row[col] = map[string]string{"1": "YES", "0": "NO"}[c.V]
			default: // n, str, d and e (error text such as #REF! is kept so it is reported)
				row[col] = c.V
			}
		}
		t.add(row, r.N)
	}
	if t.Header == nil {
		return nil, errors.New("the first visible sheet is empty")
	}
	// Excel omits trailing blank cells; pad rows so every row fits the header.
	for i, row := range t.Rows {
		for len(row) < len(t.Header) {
			row = append(row, "")
		}
		t.Rows[i] = row
	}
	return t, nil
}

// column converts the letters of a cell reference such as "AB12" to an index.
func column(ref string) (int, error) {
	n := 0
	for i := 0; i < len(ref) && ref[i] >= 'A' && ref[i] <= 'Z'; i++ {
		n = n*26 + int(ref[i]-'A') + 1
		if n > 16384 { // Excel's own limit
			break
		}
	}
	if n < 1 || n > 16384 {
		return 0, fmt.Errorf("bad cell reference %q", ref)
	}
	return n - 1, nil
}
