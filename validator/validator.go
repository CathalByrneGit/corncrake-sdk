// Package validator checks source rows and prepared returns. The client and
// the API both call Return, so the two can never disagree about the rules.
package validator

import (
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/CathalByrneGit/corncrake-sdk/tenant"
)

// HoldingNumber and ID are the accepted forms of identifiers used in URLs.
var (
	HoldingNumber = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{2,19}$`)
	ID            = regexp.MustCompile(`^[A-Za-z0-9_-]{1,50}$`)
)

// Records checks source rows, before Prepare.
func Records(s *tenant.Submission) (tenant.ValidationResult, error) {
	cfg, err := tenant.Find(s.TenantID)
	if err != nil {
		return tenant.ValidationResult{}, err
	}
	res := tenant.ValidationResult{SchemaErrors: append([]tenant.Issue{}, s.ReadIssues...)}
	res.SchemaErrors = append(res.SchemaErrors, envelope(cfg, s)...)
	// A file of headings alone is only useful where the inputs carry the request,
	// such as deleting line items.
	if len(s.Records) == 0 && (cfg.ReportsTotals() || len(s.Info) == 0) {
		res.SchemaErrors = append(res.SchemaErrors, tenant.Issue{Code: "REQUIRED", Field: "records", Message: "the file has no data rows"})
	}
	res.SchemaErrors = append(res.SchemaErrors, rows(cfg, s)...)
	if len(res.SchemaErrors) == 0 && cfg.CheckRecords != nil {
		res.LogicErrors, res.Warnings = cfg.CheckRecords(s)
	}
	return res, nil
}

// Return checks a prepared return: what will actually be sent or filed.
func Return(s *tenant.Submission) (tenant.ValidationResult, error) {
	cfg, err := tenant.Find(s.TenantID)
	if err != nil {
		return tenant.ValidationResult{}, err
	}
	var res tenant.ValidationResult
	add := func(code, field, msg string) {
		res.SchemaErrors = append(res.SchemaErrors, tenant.Issue{Code: code, Field: field, Message: msg})
	}
	res.SchemaErrors = append(res.SchemaErrors, s.ReadIssues...)
	res.SchemaErrors = append(res.SchemaErrors, envelope(cfg, s)...)

	totals, info := map[string]bool{}, map[string]bool{}
	for _, k := range cfg.Totals {
		totals[k] = true
	}
	for _, d := range cfg.Info {
		info[d.ID] = true
	}
	for k, v := range s.Totals {
		if !totals[k] {
			add("UNKNOWN_FIELD", "totals."+k, fmt.Sprintf("%s has no total called %q", cfg.ID, k))
		} else if math.IsNaN(v) || math.IsInf(v, 0) {
			add("INVALID_VALUE", "totals."+k, k+" is not a number")
		}
	}
	for k := range s.Info {
		if !info[k] {
			add("UNKNOWN_FIELD", "info."+k, fmt.Sprintf("%s has no information field called %q", cfg.ID, k))
		}
	}
	if cfg.ReportsTotals() {
		if len(s.Records) > 0 {
			add("INDIVIDUAL_RECORDS", "records", cfg.ID+" reports totals only: individual records must not be sent")
		}
		if len(s.Totals) == 0 {
			add("REQUIRED", "totals", "the return has no totals")
		}
	} else {
		if len(s.Records) == 0 && len(s.Info) == 0 {
			add("REQUIRED", "records", "the return has no records")
		}
		res.SchemaErrors = append(res.SchemaErrors, rows(cfg, s)...)
	}
	if len(res.SchemaErrors) == 0 && cfg.CheckReturn != nil {
		res.LogicErrors, res.Warnings = cfg.CheckReturn(s)
	}
	if s.ReturnType == tenant.Amended && s.Amends == "" {
		res.Warnings = append(res.Warnings, tenant.Issue{Code: "AMENDS_MISSING", Field: "amends",
			Message: "this amended return does not say which submission it corrects"})
	}
	return res, nil
}

// Prepare checks the rows, builds the return and checks that too. The returned
// submission is nil unless the rows were valid.
func Prepare(s *tenant.Submission) (*tenant.Submission, tenant.ValidationResult, error) {
	res, err := Records(s)
	if err != nil || !res.OK() {
		return nil, res, err
	}
	cfg := tenant.Get(s.TenantID)
	out := s
	if cfg.Prepare != nil {
		prepared, warns, err := cfg.Prepare(s)
		if err != nil {
			return nil, res, err
		}
		res.Warnings = append(res.Warnings, warns...)
		out = prepared
	}
	final, err := Return(out)
	if err != nil {
		return nil, res, err
	}
	final.Warnings = append(res.Warnings, final.Warnings...)
	return out, final, nil
}

func envelope(cfg *tenant.Config, s *tenant.Submission) []tenant.Issue {
	var errs []tenant.Issue
	add := func(code, field, msg string) {
		errs = append(errs, tenant.Issue{Code: code, Field: field, Message: msg})
	}
	if !HoldingNumber.MatchString(s.HoldingNumber) {
		add("INVALID_FORMAT", "holdingNumber", "holding number must be 3 to 20 letters, digits or hyphens")
	}
	if _, err := tenant.ParsePeriod(s.Period.String()); err != nil {
		add("INVALID_VALUE", "period", err.Error())
	} else if s.Period.Kind != cfg.PeriodKind {
		add("INVALID_VALUE", "period", fmt.Sprintf("%s is reported by %s, not %s", cfg.ID, cfg.PeriodKind, s.Period))
	}
	switch s.ReturnType {
	case tenant.Original:
		if s.Amends != "" {
			add("INVALID_VALUE", "amends", "only an AMENDED return can name the submission it corrects")
		}
	case tenant.Amended:
		if s.Amends != "" && !ID.MatchString(s.Amends) {
			add("INVALID_FORMAT", "amends", "amends must be a submission ID")
		}
	default:
		add("INVALID_VALUE", "returnType", "returnType must be ORIGINAL or AMENDED")
	}
	return errs
}

// rows applies the checks that follow from the field definitions.
func rows(cfg *tenant.Config, s *tenant.Submission) []tenant.Issue {
	// A cell that failed to read has its own message already.
	unread := map[string]bool{}
	for _, i := range s.ReadIssues {
		unread[i.Field] = true
	}
	var errs []tenant.Issue
	for i, r := range s.Records {
		add := func(code, field, msg string) {
			errs = append(errs, tenant.Issue{Code: code, Field: fmt.Sprintf("records[%d].%s", i, field), Message: tenant.Where(i, r) + ": " + msg})
		}
		for _, f := range cfg.Fields {
			text, isText := r.Text[f.ID]
			_, isNum := r.Num[f.ID]
			switch {
			case !isText && !isNum:
				if f.Required && !unread[f.ID] {
					add("REQUIRED", f.ID, f.Label+" is missing")
				}
			case isNum != (f.Type == tenant.Number):
				add("INVALID_VALUE", f.ID, f.Label+" has the wrong type")
			case f.Type == tenant.Date:
				if !tenant.IsDate(text) {
					add("INVALID_FORMAT", f.ID, f.Label+" must be a date written YYYY-MM-DD")
				}
			case len(f.Values) > 0:
				ok := false
				for _, v := range f.Values {
					ok = ok || v == text
				}
				if !ok {
					add("INVALID_VALUE", f.ID, f.Label+" must be one of "+strings.Join(f.Values, ", "))
				}
			}
		}
		for k := range r.Text {
			if cfg.Field(k) == nil {
				add("UNKNOWN_FIELD", k, "unknown field "+k)
			}
		}
		for k := range r.Num {
			if cfg.Field(k) == nil {
				add("UNKNOWN_FIELD", k, "unknown field "+k)
			}
		}
	}
	return errs
}
