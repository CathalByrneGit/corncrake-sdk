package tenant

import (
	"encoding/json"
	"fmt"
	"time"
)

// Record is one row of source data, keyed by the tenant's field IDs. Text and
// dates (as YYYY-MM-DD) are in Text, numbers in Num. A field that was blank or
// not mapped is in neither, so "missing" is never confused with zero.
type Record struct {
	Line int // line in the source file, for error messages; not serialised
	Text map[string]string
	Num  map[string]float64
}

// NewRecord builds a record from string and number values.
func NewRecord(values map[string]any) Record {
	r := Record{Text: map[string]string{}, Num: map[string]float64{}}
	for k, v := range values {
		switch v := v.(type) {
		case string:
			r.Text[k] = v
		case int:
			r.Num[k] = float64(v)
		case float64:
			r.Num[k] = v
		default:
			panic(fmt.Sprintf("tenant: field %s has unsupported type %T", k, v))
		}
	}
	return r
}

// Has reports whether the record holds a value for the field.
func (r Record) Has(field string) bool {
	_, t := r.Text[field]
	_, n := r.Num[field]
	return t || n
}

func (r Record) MarshalJSON() ([]byte, error) {
	m := make(map[string]any, len(r.Text)+len(r.Num))
	for k, v := range r.Text {
		m[k] = v
	}
	for k, v := range r.Num {
		m[k] = v
	}
	return json.Marshal(m)
}

func (r *Record) UnmarshalJSON(b []byte) error {
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	r.Text, r.Num = map[string]string{}, map[string]float64{}
	for k, v := range m {
		switch v := v.(type) {
		case string:
			r.Text[k] = v
		case float64:
			r.Num[k] = v
		default:
			return fmt.Errorf("field %q must be text or a number", k)
		}
	}
	return nil
}

// Where names a record in a message by its place in the file, never by PPSN or
// name, because messages end up in logs.
func Where(i int, r Record) string {
	if r.Line > 0 {
		return fmt.Sprintf("line %d", r.Line)
	}
	return fmt.Sprintf("record %d", i+1)
}

// IsDate reports whether s is a real date written YYYY-MM-DD.
func IsDate(s string) bool {
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}
