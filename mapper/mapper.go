// Package mapper assigns the columns of a source file to a tenant's fields and
// reads the rows.
//
// Columns are matched by name, first exactly (ID or alias) and then by a
// cautious fuzzy match. A column is used for one field only, and a field with
// no convincing match is left unmapped for the user to set.
package mapper

import (
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/CathalByrneGit/corncrake-sdk/table"
	"github.com/CathalByrneGit/corncrake-sdk/tenant"
)

// FuzzyThreshold is the lowest score accepted for an inexact match.
const FuzzyThreshold = 0.88

// ColumnMapping assigns one source column to one target field.
type ColumnMapping struct {
	SourceColumn string
	TargetField  string
	Score        float64 // 1.0 for an exact or manual match
	AutoMatched  bool
}

// MappingPlan is the set of assignments for one file layout. It refers to
// columns by name, so it works for any file with the same headings, in any order.
type MappingPlan struct {
	TenantID    string
	SourceFile  string
	Columns     []string // header row of the file the plan was made from
	Assignments []ColumnMapping
}

// Unmapped returns the IDs of fields with no column.
func (p *MappingPlan) Unmapped() []string {
	cfg := tenant.Get(p.TenantID)
	if cfg == nil {
		return nil
	}
	assigned := map[string]bool{}
	for _, a := range p.Assignments {
		assigned[a.TargetField] = true
	}
	var out []string
	for _, f := range cfg.Fields {
		if !assigned[f.ID] {
			out = append(out, f.ID)
		}
	}
	return out
}

// AutoMap reads the header row and proposes a plan.
func AutoMap(r io.Reader, tenantID string) (*MappingPlan, error) {
	cfg, err := tenant.Find(tenantID)
	if err != nil {
		return nil, err
	}
	t, err := table.Read(r)
	if err != nil {
		return nil, err
	}
	plan := &MappingPlan{TenantID: tenantID, Columns: t.Header}

	usedCol, usedField := map[int]bool{}, map[string]bool{}
	assign := func(f tenant.FieldDef, col int, score float64) {
		usedCol[col], usedField[f.ID] = true, true
		plan.Assignments = append(plan.Assignments, ColumnMapping{t.Header[col], f.ID, score, true})
	}

	// Exact names first, best alias first, so "ppsn" beats "employee_id".
	for _, f := range cfg.Fields {
	names:
		for _, name := range append([]string{f.ID}, f.Aliases...) {
			for i, h := range t.Header {
				if !usedCol[i] && normalise(name) == normalise(h) {
					assign(f, i, 1)
					break names
				}
			}
		}
	}

	type candidate struct {
		field tenant.FieldDef
		col   int
		score float64
	}
	var cands []candidate
	for _, f := range cfg.Fields {
		for i, h := range t.Header {
			if s := Score(f, h); !usedField[f.ID] && !usedCol[i] && s >= FuzzyThreshold {
				cands = append(cands, candidate{f, i, s})
			}
		}
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].score > cands[j].score })
	for _, c := range cands {
		if !usedField[c.field.ID] && !usedCol[c.col] {
			assign(c.field, c.col, c.score)
		}
	}
	return plan, nil
}

// ApplyOverrides sets explicit field → column assignments.
func ApplyOverrides(plan *MappingPlan, overrides map[string]string) error {
	cfg, err := tenant.Find(plan.TenantID)
	if err != nil {
		return err
	}
	for field, col := range overrides {
		if cfg.Field(field) == nil {
			return fmt.Errorf("%s has no field %q", cfg.ID, field)
		}
		found := false
		for _, c := range plan.Columns {
			found = found || c == col
		}
		if !found {
			return fmt.Errorf("the file has no column %q", col)
		}
		kept := plan.Assignments[:0]
		for _, a := range plan.Assignments {
			// An automatic guess gives way to an explicit choice of its column.
			if a.TargetField != field && !(a.AutoMatched && a.SourceColumn == col) {
				kept = append(kept, a)
			}
		}
		plan.Assignments = append(kept, ColumnMapping{col, field, 1, false})
	}
	return nil
}

// Target says which return the rows belong to.
type Target struct {
	HoldingNumber string
	Period        tenant.Period
	ReturnType    string // empty means ORIGINAL
	Amends        string
}

// ReadSubmission reads every row using the plan. Cells that cannot be read are
// reported in ReadIssues, which blocks the return; they never become zero.
func ReadSubmission(r io.Reader, plan *MappingPlan, target Target) (*tenant.Submission, error) {
	cfg, err := tenant.Find(plan.TenantID)
	if err != nil {
		return nil, err
	}
	t, err := table.Read(r)
	if err != nil {
		return nil, err
	}

	// Positions come from this file's own header, never from the plan.
	pos := map[string]int{}
	dup := map[string]bool{}
	for i, h := range t.Header {
		if _, seen := pos[h]; seen {
			dup[h] = true
		}
		pos[h] = i
	}
	type column struct {
		def *tenant.FieldDef
		idx int
	}
	var cols []column
	seen, usedBy := map[string]bool{}, map[string]string{}
	for _, a := range plan.Assignments {
		def := cfg.Field(a.TargetField)
		i, ok := pos[a.SourceColumn]
		switch {
		case def == nil:
			return nil, fmt.Errorf("the mapping sets %q, which %s does not have: run map again", a.TargetField, cfg.ID)
		case !ok:
			return nil, fmt.Errorf("column %q (mapped to %s) is not in this file", a.SourceColumn, a.TargetField)
		case dup[a.SourceColumn]:
			return nil, fmt.Errorf("the file has more than one column called %q: rename one", a.SourceColumn)
		case seen[def.ID]:
			return nil, fmt.Errorf("%s is mapped twice", def.ID)
		case usedBy[a.SourceColumn] != "":
			return nil, fmt.Errorf("column %q is mapped to both %s and %s: a figure would be counted twice",
				a.SourceColumn, usedBy[a.SourceColumn], def.ID)
		}
		seen[def.ID], usedBy[a.SourceColumn] = true, def.ID
		cols = append(cols, column{def, i})
	}

	if target.ReturnType == "" {
		target.ReturnType = tenant.Original
	}
	s := &tenant.Submission{
		TenantID: cfg.ID, HoldingNumber: target.HoldingNumber, Period: target.Period,
		ReturnType: target.ReturnType, Amends: target.Amends,
	}
	for n, row := range t.Rows {
		rec := tenant.Record{Line: t.Lines[n], Text: map[string]string{}, Num: map[string]float64{}}
		for _, c := range cols {
			if c.idx >= len(row) {
				continue
			}
			cell := strings.TrimSpace(strings.ReplaceAll(row[c.idx], "\u00A0", " "))
			if cell == "" || contains(cfg.NullTokens, cell) {
				continue
			}
			if err := set(&rec, c.def, cell); err != nil {
				s.ReadIssues = append(s.ReadIssues, tenant.Issue{
					Code: "UNREADABLE", Field: c.def.ID,
					Message: fmt.Sprintf("line %d, column %q: %v", rec.Line, t.Header[c.idx], err),
				})
			}
		}
		s.Records = append(s.Records, rec)
	}
	return s, nil
}

func set(rec *tenant.Record, def *tenant.FieldDef, cell string) error {
	switch def.Type {
	case tenant.Number:
		v, err := ParseNumber(cell)
		if err != nil {
			return err
		}
		rec.Num[def.ID] = v
	case tenant.Date:
		v, err := ParseDate(cell)
		if err != nil {
			return err
		}
		rec.Text[def.ID] = v
	default:
		if len(def.Values) > 0 {
			key := strings.NewReplacer(" ", "_", "-", "_").Replace(strings.ToUpper(cell))
			if v, ok := def.Synonyms[key]; ok {
				key = v
			}
			if !contains(def.Values, key) {
				return fmt.Errorf("%q is not one of %s", cell, strings.Join(def.Values, ", "))
			}
			cell = key
		}
		rec.Text[def.ID] = cell
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// ── Reading values ────────────────────────────────────────────────────────────

var (
	plainNumber   = regexp.MustCompile(`^[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?$`)
	groupedNumber = regexp.MustCompile(`^[+-]?\d{1,3}(,\d{3})+(\.\d*)?$`)
	commaDecimal  = regexp.MustCompile(`^[+-]?[\d.]*,\d+$`)
)

// ParseNumber reads 15250, 15,250.00 and €15,250.00. Anything it cannot read
// with certainty, such as 15.250,00 or N/A, is an error.
func ParseNumber(s string) (float64, error) {
	t := strings.TrimSpace(strings.Replace(s, "€", "", 1))
	switch {
	case plainNumber.MatchString(t):
	case groupedNumber.MatchString(t):
		t = strings.ReplaceAll(t, ",", "")
	case commaDecimal.MatchString(t):
		return 0, fmt.Errorf("%q uses a decimal comma: write it as 15250.00", s)
	default:
		return 0, fmt.Errorf("%q is not a number", s)
	}
	v, err := strconv.ParseFloat(t, 64)
	if err != nil || math.IsInf(v, 0) {
		return 0, fmt.Errorf("%q is not a number", s)
	}
	return v, nil
}

// ParseDate reads 2026-01-31, 31/01/2026 (day first) and Excel's date numbers,
// and returns YYYY-MM-DD.
func ParseDate(s string) (string, error) {
	for _, layout := range []string{"2006-01-02", "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2/1/2006", "2-1-2006", "2.1.2006"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format("2006-01-02"), nil
		}
	}
	// Excel stores dates as days since 30 December 1899; 73050 is the end of 2099.
	if v, err := strconv.ParseFloat(s, 64); err == nil && v >= 61 && v < 73051 {
		return time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC).AddDate(0, 0, int(v)).Format("2006-01-02"), nil
	}
	return "", fmt.Errorf("%q is not a date: use 2026-01-31 or 31/01/2026", s)
}

// ── Matching names ────────────────────────────────────────────────────────────

// Score rates a heading against a field, from 0 to 1. It compares word by word,
// so "bonus_hours" does not look like "bonus" and "employee_id" does not look
// like "employer_prsi".
func Score(f tenant.FieldDef, heading string) float64 {
	best := 0.0
	h := words(heading)
	for _, name := range append([]string{f.ID}, f.Aliases...) {
		if normalise(name) == normalise(heading) {
			return 1
		}
		best = math.Max(best, wordScore(words(name), h))
	}
	return best
}

func normalise(s string) string { return strings.Join(words(s), "_") }

// words splits snake_case, kebab-case, spaced and CamelCase names.
func words(s string) []string {
	var b strings.Builder
	rs := []rune(s)
	for i, r := range rs {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if i > 0 && unicode.IsUpper(r) &&
				(unicode.IsLower(rs[i-1]) || (unicode.IsUpper(rs[i-1]) && i+1 < len(rs) && unicode.IsLower(rs[i+1]))) {
				b.WriteByte(' ')
			}
			b.WriteRune(unicode.ToLower(r))
		default:
			b.WriteByte(' ')
		}
	}
	return strings.Fields(b.String())
}

func wordScore(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	used := make([]bool, len(b))
	sum := 0.0
	for _, w := range a {
		best, at := 0.0, -1
		for i, v := range b {
			if s := jaroWinkler(w, v); !used[i] && s > best {
				best, at = s, i
			}
		}
		// Words that are merely alike ("employee", "employer") do not count.
		if best >= 0.9 && !(w != b[at] && opposed[w] && opposed[b[at]]) {
			used[at] = true
			sum += best
		}
	}
	return sum / math.Max(float64(len(a)), float64(len(b)))
}

var opposed = map[string]bool{"employee": true, "employer": true, "employment": true}

func jaroWinkler(s, t string) float64 {
	j := jaro([]rune(s), []rune(t))
	prefix := 0
	for prefix < 4 && prefix < len(s) && prefix < len(t) && s[prefix] == t[prefix] {
		prefix++
	}
	return j + float64(prefix)*0.1*(1-j)
}

func jaro(s, t []rune) float64 {
	if string(s) == string(t) {
		return 1
	}
	if len(s) == 0 || len(t) == 0 {
		return 0
	}
	dist := max(len(s), len(t))/2 - 1
	if dist < 0 {
		dist = 0
	}
	sm, tm := make([]bool, len(s)), make([]bool, len(t))
	m := 0
	for i := range s {
		for j := max(0, i-dist); j <= min(len(t)-1, i+dist); j++ {
			if !tm[j] && s[i] == t[j] {
				sm[i], tm[j] = true, true
				m++
				break
			}
		}
	}
	if m == 0 {
		return 0
	}
	trans, k := 0, 0
	for i := range s {
		if !sm[i] {
			continue
		}
		for !tm[k] {
			k++
		}
		if s[i] != t[k] {
			trans++
		}
		k++
	}
	f := float64(m)
	return (f/float64(len(s)) + f/float64(len(t)) + (f-float64(trans/2))/f) / 3
}
