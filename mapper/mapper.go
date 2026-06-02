// Package mapper reads CSV/TSV input files and maps their columns to the
// canonical field schema of a tenant using Jaro-Winkler similarity.
//
// The mapping process is two-phase:
//  1. Auto-match: score every source column against every target field using
//     Jaro-Winkler distance and exact alias lookup.
//  2. Override: the caller (CLI or web UI) can supply explicit column→field
//     mappings that overwrite the auto-match result.
package mapper

import (
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/CathalByrneGit/corncrake-sdk/tenant"
)

// ColumnMapping records the assignment of one source column to one target field.
type ColumnMapping struct {
	SourceColumn string  // exact header name from the input file
	TargetField  string  // canonical tenant field ID, e.g. "GrossEarnings"
	Score        float64 // Jaro-Winkler similarity 0.0–1.0
	AutoMatched  bool    // true if assigned by the auto-matcher
}

// MappingPlan is the full set of column assignments for one input file.
type MappingPlan struct {
	TenantID    string
	SourceFile  string
	Columns     []string        // original header row
	Assignments []ColumnMapping // one per target field that was matched
}

// Unmapped returns target fields that have no assignment.
func (p *MappingPlan) Unmapped() []string {
	assigned := map[string]bool{}
	for _, a := range p.Assignments {
		assigned[a.TargetField] = true
	}
	cfg := tenant.Get(p.TenantID)
	if cfg == nil {
		return nil
	}
	var out []string
	for _, f := range cfg.FieldSchema {
		if !assigned[f.ID] {
			out = append(out, f.ID)
		}
	}
	return out
}

// AutoMap reads the header row of a CSV and auto-assigns columns to tenant
// fields using Jaro-Winkler similarity and exact alias matching.
func AutoMap(r io.Reader, tenantID string) (*MappingPlan, error) {
	cfg := tenant.Get(tenantID)
	if cfg == nil {
		return nil, fmt.Errorf("unknown tenant %q", tenantID)
	}

	cr := csv.NewReader(r)
	cr.TrimLeadingSpace = true
	headers, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("reading header row: %w", err)
	}

	plan := &MappingPlan{
		TenantID: tenantID,
		Columns:  headers,
	}

	for _, field := range cfg.FieldSchema {
		best, score := bestMatch(field, headers)
		if best != "" {
			plan.Assignments = append(plan.Assignments, ColumnMapping{
				SourceColumn: best,
				TargetField:  field.ID,
				Score:        score,
				AutoMatched:  true,
			})
		}
	}
	return plan, nil
}

// ApplyOverrides merges caller-supplied explicit mappings into a plan,
// replacing any auto-matched assignment for the same target field.
func ApplyOverrides(plan *MappingPlan, overrides map[string]string) {
	for targetField, sourceCol := range overrides {
		replaced := false
		for i, a := range plan.Assignments {
			if a.TargetField == targetField {
				plan.Assignments[i] = ColumnMapping{
					SourceColumn: sourceCol,
					TargetField:  targetField,
					Score:        1.0,
					AutoMatched:  false,
				}
				replaced = true
				break
			}
		}
		if !replaced {
			plan.Assignments = append(plan.Assignments, ColumnMapping{
				SourceColumn: sourceCol,
				TargetField:  targetField,
				Score:        1.0,
				AutoMatched:  false,
			})
		}
	}
}

// ReadSubmission reads all data rows from r and applies the mapping plan to
// produce a tenant.Submission. The caller must supply submission-level meta
// (holding number, tax year, quarter, return type).
func ReadSubmission(r io.Reader, plan *MappingPlan, meta tenant.SubmissionMeta,
	holdingNumber string, taxYear, quarter int, returnType string) (*tenant.Submission, error) {

	cfg := tenant.Get(plan.TenantID)
	if cfg == nil {
		return nil, fmt.Errorf("unknown tenant %q", plan.TenantID)
	}

	// Build index: targetField → column index
	colIndex := map[string]int{}
	for _, a := range plan.Assignments {
		for i, h := range plan.Columns {
			if h == a.SourceColumn {
				colIndex[a.TargetField] = i
				break
			}
		}
	}

	// Is a field numeric?
	numericFields := map[string]bool{}
	for _, f := range cfg.FieldSchema {
		if f.Numeric {
			numericFields[f.ID] = true
		}
	}

	cr := csv.NewReader(r)
	cr.TrimLeadingSpace = true

	// Skip header
	if _, err := cr.Read(); err != nil {
		return nil, fmt.Errorf("skipping header: %w", err)
	}

	sub := &tenant.Submission{
		TenantID:      plan.TenantID,
		HoldingNumber: holdingNumber,
		TaxYear:       taxYear,
		Quarter:       quarter,
		ReturnType:    returnType,
		Meta:          meta,
	}

	lineNum := 1
	for {
		row, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNum, err)
		}
		lineNum++

		get := func(field string) string {
			idx, ok := colIndex[field]
			if !ok || idx >= len(row) {
				return ""
			}
			return strings.TrimSpace(row[idx])
		}
		getF := func(field string) float64 {
			s := stripCurrency(get(field))
			f, _ := strconv.ParseFloat(s, 64)
			return f
		}
		getI := func(field string) int {
			s := strings.TrimSpace(get(field))
			n, _ := strconv.Atoi(s)
			return n
		}

		emp := tenant.EmployeeRecord{
			PPSN:           get("PPSN"),
			EmploymentID:   get("EmploymentID"),
			OccupationCode: getI("OccupationCode"),
			EmploymentType: normaliseEmploymentType(get("EmploymentType")),
			GrossEarnings:  getF("GrossEarnings"),
			BasicPay:       getF("BasicPay"),
			OvertimePay:    getF("OvertimePay"),
			BasicHours:     getF("BasicHours"),
			OvertimeHours:  getF("OvertimeHours"),
			EmployerPRSI:   getF("EmployerPRSI"),
			Bonuses:        getF("Bonuses"),
			Allowances:     getF("Allowances"),
			ShiftPremiums:  getF("ShiftPremiums"),
			OtherSubsidies: getF("OtherSubsidies"),
		}
		sub.Employees = append(sub.Employees, emp)
	}

	return sub, nil
}

// ── Jaro-Winkler fuzzy matching ───────────────────────────────────────────────

func bestMatch(field tenant.FieldDef, headers []string) (best string, score float64) {
	// Exact alias check first
	aliasSet := map[string]bool{strings.ToLower(field.ID): true}
	for _, a := range field.Aliases {
		aliasSet[strings.ToLower(a)] = true
	}
	for _, h := range headers {
		if aliasSet[strings.ToLower(h)] {
			return h, 1.0
		}
	}

	// Jaro-Winkler fallback
	for _, h := range headers {
		s := jaroWinkler(strings.ToLower(field.ID), strings.ToLower(h))
		if s > score {
			score = s
			best = h
		}
		// Also score against aliases
		for _, a := range field.Aliases {
			s2 := jaroWinkler(strings.ToLower(a), strings.ToLower(h))
			if s2 > score {
				score = s2
				best = h
			}
		}
	}

	// Reject weak matches
	if score < 0.7 {
		return "", 0
	}
	return best, score
}

func jaroWinkler(s, t string) float64 {
	jaro := jaroSim(s, t)
	// Winkler prefix boost
	prefix := 0
	limit := int(math.Min(float64(utf8.RuneCountInString(s)),
		math.Min(float64(utf8.RuneCountInString(t)), 4)))
	sr, tr := []rune(s), []rune(t)
	for i := 0; i < limit; i++ {
		if sr[i] == tr[i] {
			prefix++
		} else {
			break
		}
	}
	return jaro + float64(prefix)*0.1*(1-jaro)
}

func jaroSim(s, t string) float64 {
	if s == t {
		return 1
	}
	sr, tr := []rune(s), []rune(t)
	sl, tl := len(sr), len(tr)
	if sl == 0 || tl == 0 {
		return 0
	}
	matchDist := int(math.Max(float64(sl), float64(tl))/2) - 1
	if matchDist < 0 {
		matchDist = 0
	}
	sMatch := make([]bool, sl)
	tMatch := make([]bool, tl)
	matches := 0
	for i := range sr {
		lo := int(math.Max(0, float64(i-matchDist)))
		hi := int(math.Min(float64(tl-1), float64(i+matchDist)))
		for j := lo; j <= hi; j++ {
			if !tMatch[j] && sr[i] == tr[j] {
				sMatch[i] = true
				tMatch[j] = true
				matches++
				break
			}
		}
	}
	if matches == 0 {
		return 0
	}
	transpositions := 0
	k := 0
	for i := range sr {
		if !sMatch[i] {
			continue
		}
		for !tMatch[k] {
			k++
		}
		if sr[i] != tr[k] {
			transpositions++
		}
		k++
	}
	return (float64(matches)/float64(sl) +
		float64(matches)/float64(tl) +
		float64(matches-transpositions/2)/float64(matches)) / 3
}

// ── Helpers ───────────────────────────────────────────────────────────────────

func stripCurrency(s string) string {
	s = strings.ReplaceAll(s, "€", "")
	s = strings.ReplaceAll(s, ",", "")
	return strings.TrimSpace(s)
}

// normaliseEmploymentType maps common variations to canonical values.
func normaliseEmploymentType(s string) string {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "FULL_TIME", "FULL-TIME", "FULLTIME", "FT", "F":
		return "FULL_TIME"
	case "PART_TIME", "PART-TIME", "PARTTIME", "PT", "P":
		return "PART_TIME"
	case "TRAINEE", "TRAIN", "T":
		return "TRAINEE"
	case "APPRENTICE", "APPRENTICESHIP", "APP", "A":
		return "APPRENTICE"
	default:
		if s == "" {
			return ""
		}
		return "OTHER"
	}
}
