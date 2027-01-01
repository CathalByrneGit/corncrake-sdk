package table

import (
	"archive/zip"
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func read(t *testing.T, b string) *Table {
	t.Helper()
	tb, err := Read(strings.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return tb
}

func TestDelimitersAndEncodings(t *testing.T) {
	want := [][]string{{"Seán", "1"}, {"", "2"}}
	for name, in := range map[string]string{
		"comma":        "name,pay\nSeán,1\n,2\n",
		"tab":          "name\tpay\nSeán\t1\n\t2\n",
		"semicolon":    "name;pay\r\nSeán;1\r\n;2\r\n",
		"BOM":          "\uFEFFname,pay\nSeán,1\n,2\n",
		"blank lines":  "\n\nname,pay\n\nSeán,1\n,2\n,\n",
		"Windows 1252": "name,pay\nSe\xe1n,1\n,2\n",
	} {
		tb := read(t, in)
		if !reflect.DeepEqual(tb.Header, []string{"name", "pay"}) || !reflect.DeepEqual(tb.Rows, want) {
			t.Errorf("%s: %q %q", name, tb.Header, tb.Rows)
		}
	}
	if tb := read(t, "\"Pay; gross\",b\n1,2\n"); len(tb.Header) != 2 {
		t.Errorf("quoted separators must not count: %q", tb.Header)
	}
}

func book(files map[string]string) string {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, c := range files {
		w, _ := z.Create(n)
		w.Write([]byte(c))
	}
	z.Close()
	return b.String()
}

func TestXLSX(t *testing.T) {
	const ns = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	tb := read(t, book(map[string]string{
		"xl/workbook.xml":            `<workbook ` + ns + `><sheets><sheet name="Notes" state="hidden" r:id="rId1"/><sheet name="Pay" r:id="rId2"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Target="/xl/worksheets/sheet2.xml"/></Relationships>`,
		"xl/sharedStrings.xml":       `<sst ` + ns + `><si><t>name</t></si><si><r><t>gross</t></r><r><t> pay</t></r></si></sst>`,
		"xl/worksheets/sheet1.xml":   `<worksheet ` + ns + `><sheetData><row r="1"><c r="A1"><v>9</v></c></row></sheetData></worksheet>`,
		"xl/worksheets/sheet2.xml": `<worksheet ` + ns + `><sheetData>
			<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c><c r="D1" t="inlineStr"><is><t>note</t></is></c></row>
			<row r="3"><c r="B3"><v>15250.5</v></c></row>
			<row r="4"><c r="A4" t="str"><f>X</f><v>Una</v></c><c r="B4" t="e"><v>#REF!</v></c></row></sheetData></worksheet>`,
	}))
	if !reflect.DeepEqual(tb.Header, []string{"name", "gross pay", "", "note"}) ||
		!reflect.DeepEqual(tb.Rows, [][]string{{"", "15250.5", "", ""}, {"Una", "#REF!", "", ""}}) || tb.Lines[0] != 3 {
		t.Errorf("%q %q %v", tb.Header, tb.Rows, tb.Lines)
	}
}

func TestUnreadableFiles(t *testing.T) {
	for _, in := range []string{"", "\n\n", "PK\x03\x04junk", "\xD0\xCF\x11\xE0old xls", "\xFF\xFEa\x00", "a,b\n1\n"} {
		if _, err := Read(strings.NewReader(in)); err == nil {
			t.Errorf("%q should be refused", in)
		}
	}
}
