// Package ehecs is the CSO Earnings, Hours and Employment Costs Survey.
//
// EHECS collects totals, not people. This tenant reads one payroll row per
// employee for the quarter and adds them up locally into the 135 figures in
// CSO's sample file; no row leaves the machine.
//
// Sources:
//   - CSO sample file EHECSTemplateV6.xml: element names, order, attributes
//   - CSO form EHECS A: what each figure means and the three occupation groups
//
// CSO also publishes "Notes for Payroll Software Providers" (version 5.1).
// Check the output against those notes before filing.
package ehecs

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/CathalByrneGit/corncrake-sdk/tenant"
)

const ID = "cso-ehecs"

// Groups are the three occupation groups: Mg managers, professionals and
// associate professionals; Cl clerical, sales and service; Ot production,
// transport, craft and other manual.
var Groups = []string{"Mg", "Cl", "Ot"}

// occupations are the nine SOC 2010 major groups and the EHECS group of each.
// The grouping follows the descriptions on form EHECS A.
var occupations = []Occupation{
	{1, "Managers, directors and senior officials", "Mg"},
	{2, "Professional occupations", "Mg"},
	{3, "Associate professional and technical occupations", "Mg"},
	{4, "Administrative and secretarial occupations", "Cl"},
	{5, "Skilled trades occupations", "Ot"},
	{6, "Caring, leisure and other service occupations", "Cl"},
	{7, "Sales and customer service occupations", "Cl"},
	{8, "Process, plant and machine operatives", "Ot"},
	{9, "Elementary occupations", "Ot"},
}

// Occupation is one entry of the occupation-codes lookup.
type Occupation struct {
	Code  int    `json:"code"`
	Label string `json:"label"`
	Group string `json:"ehecsGroup"`
}

// elements are the children of <Data>, in the order of CSO's sample file.
// A "*" stands for each of the three groups in turn.
var elements = expand(`
FstFt* LstFt* HireFt* FstPt* LstPt* HirePt* App* OtPer* Vac* NMW*
RegWgFt* OvrtFt* IrrBFt* RegWgPt* OvrtPt* IrrBPt* AppWg*
CHrsFt* OTHrFt* CHrsPt* OTHrPt* CHrsAp* OTHrAp*
ALFt* MatFt* SicFt* OtLFt* ALPt* MatPt* SicPt* OtLPt* LAp*
Pen* LibIns PRSI* IncCt* Red* OtSoc* SSecAp* Car* Stks* VHI* Hse* OtBen*
TrExp OtExp TrSub OtSub Rfund`)

// legacy figures are still in the sample file but are no longer on the form.
// They are written as zero.
var legacy = expand(`ALFt* MatFt* SicFt* OtLFt* ALPt* MatPt* SicPt* OtLPt* LAp* LibIns TrExp OtExp TrSub OtSub`)

// headcounts can only be worked out from start and leaving dates.
var headcounts = expand(`FstFt* LstFt* HireFt* FstPt* LstPt* HirePt*`)

func expand(spec string) []string {
	var out []string
	for _, w := range strings.Fields(spec) {
		if base, ok := strings.CutSuffix(w, "*"); ok {
			for _, g := range Groups {
				out = append(out, base+g)
			}
		} else {
			out = append(out, w)
		}
	}
	return out
}

// costs are optional source columns that feed one figure per group.
var costs = []struct{ field, label, element string }{
	{"EmployerPension", "Employer pension contribution (€)", "Pen"},
	{"IncomeContinuance", "Employer income continuance insurance (€)", "IncCt"},
	{"Redundancy", "Redundancy payments (€)", "Red"},
	{"OtherPayments", "Other employee-related payments, such as study grants (€)", "OtSoc"},
	{"CompanyCar", "Cost of private use of company cars (€)", "Car"},
	{"ShareSchemes", "Cost of stock options and share schemes (€)", "Stks"},
	{"HealthInsurance", "Employer health insurance (€)", "VHI"},
	{"Housing", "Cost of staff housing (€)", "Hse"},
	{"OtherBenefits", "Other free or subsidised benefits (€)", "OtBen"},
}

var costAliases = map[string][]string{
	"EmployerPension":   {"employer_pension", "er_pension", "pension_employer", "employer_pension_contribution"},
	"IncomeContinuance": {"income_continuance", "income_protection", "employer_income_continuance"},
	"Redundancy":        {"redundancy", "redundancy_pay"},
	"HealthInsurance":   {"health_insurance", "vhi", "medical_insurance"},
	"CompanyCar":        {"company_car", "car_benefit"},
}

func fields() []tenant.FieldDef {
	num := func(id, label string, req bool, aliases ...string) tenant.FieldDef {
		return tenant.FieldDef{ID: id, Label: label, Type: tenant.Number, Required: req, Aliases: aliases}
	}
	fs := []tenant.FieldDef{
		{ID: "EmploymentID", Label: "Employment ID (your own reference)", Required: true,
			Aliases: []string{"employment_id", "emp_ref", "payroll_id", "staff_no", "employee_id", "employee_number", "emp_id", "staff_id", "emp_no"}},
		num("OccupationCode", "Occupation code (SOC 2010 major group, 1–9)", true, "occupation_code", "occ_code", "soc_code", "occupation", "job_code"),
		{ID: "EmploymentType", Label: "Employment type", Required: true,
			Aliases: []string{"employment_type", "emp_type", "contract_type", "work_type"},
			Values:  []string{"FULL_TIME", "PART_TIME", "APPRENTICE", "OTHER"},
			Synonyms: map[string]string{
				"FULLTIME": "FULL_TIME", "FT": "FULL_TIME", "F": "FULL_TIME", "FULL": "FULL_TIME",
				"PARTTIME": "PART_TIME", "PT": "PART_TIME", "P": "PART_TIME", "PART": "PART_TIME",
				"APP": "APPRENTICE", "APPRENTICESHIP": "APPRENTICE", "TRAINEE": "APPRENTICE", "A": "APPRENTICE", "T": "APPRENTICE"}},
		{ID: "StartDate", Label: "Employment start date", Type: tenant.Date,
			Aliases: []string{"start_date", "hire_date", "date_of_hire", "employment_start", "joined", "commencement_date"}},
		{ID: "LeaveDate", Label: "Leaving date (last day employed)", Type: tenant.Date,
			Aliases: []string{"leave_date", "leaving_date", "end_date", "termination_date", "date_left"}},
		num("BasicPay", "Basic pay, including paid leave (€)", true, "basic_pay", "basic_salary", "base_pay", "regular_pay", "salary"),
		num("Allowances", "Allowances paid every pay period (€)", false, "allowances", "allowance"),
		num("ShiftPremiums", "Shift premiums (€)", false, "shift_premiums", "shift_premium", "shift_pay", "shift_allowance"),
		num("OvertimePay", "Overtime pay (€)", false, "overtime_pay", "ot_pay", "overtime"),
		num("Bonuses", "Irregular bonuses, not paid every pay period (€)", false, "bonuses", "bonus", "irregular_bonus"),
		num("GrossEarnings", "Gross earnings (€), used only as a cross-check", false, "gross_earnings", "gross_pay", "total_gross_pay", "total_pay", "gross"),
		num("BasicHours", "Paid contracted hours", true, "basic_hours", "hours_worked", "basic_hrs", "contracted_hours", "hours"),
		num("OvertimeHours", "Paid overtime hours", false, "overtime_hours", "ot_hours", "ot_hrs"),
		num("EmployerPRSI", "Employer PRSI (€)", true, "employer_prsi", "er_prsi", "prsi_employer", "prsi"),
	}
	for _, c := range costs {
		fs = append(fs, num(c.field, c.label, false, costAliases[c.field]...))
	}
	return append(fs, tenant.FieldDef{ID: "MinimumWage", Label: "Paid at or below the national minimum wage at quarter end",
		Aliases: []string{"minimum_wage", "nmw", "at_or_below_nmw"},
		Values:  []string{"YES", "NO"}, Synonyms: map[string]string{"Y": "YES", "N": "NO", "TRUE": "YES", "FALSE": "NO", "1": "YES", "0": "NO"}})
}

func init() {
	tenant.Register(&tenant.Config{
		ID:         ID,
		Name:       "CSO Earnings, Hours and Employment Costs Survey (EHECS)",
		Version:    "template V6",
		PeriodKind: tenant.Quarterly,
		Fields:     fields(),
		Totals:     elements,
		Info: []tenant.InfoDef{
			{ID: "CompanyName", Label: "Company name"},
			{ID: "Addr1", Label: "Address line 1"}, {ID: "Addr2", Label: "Address line 2"}, {ID: "Addr3", Label: "Address line 3"},
			{ID: "Addr4", Label: "Address line 4"}, {ID: "Addr5", Label: "Address line 5"},
			{ID: "AddressChanged", Label: "YES if the address changed since the last return"},
			{ID: "Contact", Label: "Contact name"}, {ID: "Phone", Label: "Contact phone"},
			{ID: "Email", Label: "Contact email"}, {ID: "Position", Label: "Contact position"},
			{ID: "VendorName", Label: "Payroll software vendor"}, {ID: "VendorPhone", Label: "Vendor phone"},
		},
		CheckRecords:  checkRecords,
		Prepare:       prepare,
		CheckReturn:   checkReturn,
		Format:        format,
		ContentType:   "application/xml",
		FileExtension: "xml",
		Lookups: map[string]func(url.Values) any{
			"occupation-codes": lookupOccupations,
			"schema-version": func(url.Values) any {
				return map[string]string{
					"template":         "EHECSTemplateV6.xml",
					"specificationUrl": "https://www.cso.ie/en/methods/earnings/earningsmethodologicaltechnicaldocuments",
				}
			},
		},
	})
}

func lookupOccupations(q url.Values) any {
	search := strings.ToLower(q.Get("search"))
	out := []Occupation{}
	for _, o := range occupations {
		if strings.Contains(strings.ToLower(o.Label), search) || strconv.Itoa(o.Code) == search {
			out = append(out, o)
		}
	}
	return out
}

func group(code float64) string {
	for _, o := range occupations {
		if float64(o.Code) == code {
			return o.Group
		}
	}
	return ""
}

// ── Source rows ───────────────────────────────────────────────────────────────

func checkRecords(s *tenant.Submission) (errs, warns []tenant.Issue) {
	first, last := iso(s.Period.First()), iso(s.Period.Last())
	maxHours := float64(s.Period.Days() * 24)
	dated, seen := uses(s, "StartDate"), map[string]bool{}

	for i, r := range s.Records {
		issue := func(list *[]tenant.Issue, code, field, format string, a ...any) {
			*list = append(*list, tenant.Issue{Code: code, Field: fmt.Sprintf("records[%d].%s", i, field),
				Message: tenant.Where(i, r) + ": " + fmt.Sprintf(format, a...)})
		}
		n := func(f string) float64 { return r.Num[f] }

		if id := r.Text["EmploymentID"]; seen[id] {
			issue(&errs, "DUPLICATE_RECORD", "EmploymentID", "this employment ID is already in the file: use one row per employment for the whole quarter")
		} else {
			seen[id] = true
		}
		if group(n("OccupationCode")) == "" {
			issue(&errs, "INVALID_VALUE", "OccupationCode", "occupation code must be a whole number from 1 to 9")
		}
		names := make([]string, 0, len(r.Num))
		for f := range r.Num {
			names = append(names, f)
		}
		sort.Strings(names)
		for _, f := range names {
			if n(f) < 0 {
				issue(&errs, "INVALID_VALUE", f, "%s cannot be negative", f)
			}
		}
		if n("OvertimePay") > 0 && n("OvertimeHours") == 0 {
			issue(&errs, "OVERTIME_INCONSISTENCY", "OvertimeHours", "there is overtime pay but no overtime hours")
		}
		if h := n("BasicHours") + n("OvertimeHours"); h > maxHours {
			issue(&errs, "HOURS_EXCEEDED", "BasicHours", "%.1f hours is more than the %.0f hours in the quarter", h, maxHours)
		}
		start, leave := r.Text["StartDate"], r.Text["LeaveDate"]
		if dated && start == "" {
			issue(&errs, "REQUIRED", "StartDate", "start date is missing, so this person cannot be counted")
		}
		if start != "" && leave != "" && leave < start {
			issue(&errs, "DATE_ORDER", "LeaveDate", "the leaving date is before the start date")
		}
		pay := n("BasicPay") + n("Allowances") + n("ShiftPremiums") + n("OvertimePay") + n("Bonuses")
		if r.Text["EmploymentType"] == "OTHER" && pay > 0 {
			issue(&errs, "OTHER_WITH_PAY", "EmploymentType", "OTHER is for people who get no regular wage, but this row has pay")
		}
		if (start > last || (leave != "" && leave < first)) && pay == 0 {
			issue(&warns, "OUTSIDE_QUARTER", "StartDate", "not employed in the quarter and has no pay")
		}
		if r.Has("GrossEarnings") && math.Abs(n("GrossEarnings")-pay) > 1 {
			issue(&warns, "GROSS_MISMATCH", "GrossEarnings", "gross is %.2f but the parts add up to %.2f: some pay may be unmapped or in the wrong column", n("GrossEarnings"), pay)
		}
		if pay == 0 && r.Text["EmploymentType"] != "OTHER" {
			issue(&warns, "ZERO_EARNINGS", "BasicPay", "no pay in the quarter: confirm this is right")
		}
		if n("EmployerPRSI") == 0 && r.Text["EmploymentType"] == "FULL_TIME" && pay > 0 {
			issue(&warns, "ZERO_PRSI_FULL_TIME", "EmployerPRSI", "full-time employee with no employer PRSI")
		}
	}
	return errs, warns
}

func iso(t time.Time) string { return t.Format("2006-01-02") }

// uses reports whether any row has a value for the field.
func uses(s *tenant.Submission, field string) bool {
	for _, r := range s.Records {
		if r.Has(field) {
			return true
		}
	}
	return false
}

// ── Totals ────────────────────────────────────────────────────────────────────

func prepare(s *tenant.Submission) (*tenant.Submission, []tenant.Issue, error) {
	t := map[string]float64{}
	average := map[string]float64{}
	first, last := s.Period.First(), s.Period.Last()
	dated := uses(s, "StartDate")
	var warns []tenant.Issue
	warn := func(code, field, msg string) {
		warns = append(warns, tenant.Issue{Code: code, Field: field, Message: msg})
	}

	for _, r := range s.Records {
		g := group(r.Num["OccupationCode"])
		add := func(element string, v float64) { t[element+g] += v }
		regular := r.Num["BasicPay"] + r.Num["Allowances"] + r.Num["ShiftPremiums"]
		overtime, bonus := r.Num["OvertimePay"], r.Num["Bonuses"]

		// Share of the quarter this person was employed, and whether they were
		// there on its first and last days.
		share, atStart, atEnd, hired := 1.0, false, false, false
		if dated {
			start, _ := time.Parse("2006-01-02", r.Text["StartDate"])
			end := last
			if d := r.Text["LeaveDate"]; d != "" {
				end, _ = time.Parse("2006-01-02", d)
			}
			atStart = !start.After(first) && !end.Before(first)
			atEnd = !start.After(last) && !end.Before(last)
			hired = !start.Before(first) && !start.After(last)
			from, to := start, end
			if from.Before(first) {
				from = first
			}
			if to.After(last) {
				to = last
			}
			share = math.Max(0, to.Sub(from).Hours()/24+1) / float64(s.Period.Days())
		}

		switch kind := r.Text["EmploymentType"]; kind {
		case "FULL_TIME", "PART_TIME":
			k := map[string]string{"FULL_TIME": "Ft", "PART_TIME": "Pt"}[kind]
			for element, yes := range map[string]bool{"Fst": atStart, "Lst": atEnd, "Hire": hired} {
				if yes {
					add(element+k, 1)
				}
			}
			add("RegWg"+k, regular)
			add("Ovrt"+k, overtime)
			add("IrrB"+k, bonus)
			add("CHrs"+k, r.Num["BasicHours"])
			add("OTHr"+k, r.Num["OvertimeHours"])
			add("PRSI", r.Num["EmployerPRSI"])
			if r.Text["MinimumWage"] == "YES" && (atEnd || !dated) {
				add("NMW", 1)
			}
			for _, c := range costs {
				add(c.element, r.Num[c.field])
			}
		case "APPRENTICE":
			average["App"+g] += share
			add("AppWg", regular+overtime+bonus)
			add("CHrsAp", r.Num["BasicHours"])
			add("OTHrAp", r.Num["OvertimeHours"])
			add("SSecAp", r.Num["EmployerPRSI"])
			add("Pen", r.Num["EmployerPension"]) // the form counts apprentices' pensions here
			for _, c := range costs[1:] {
				if r.Num[c.field] != 0 {
					warn("APPRENTICE_BENEFIT", c.field, c.field+" for apprentices is not collected and was left out")
				}
			}
		case "OTHER":
			average["OtPer"+g] += share
		}
	}
	for k, v := range average {
		t[k] = v
	}

	// Every figure the form still asks for is present, so that a missing one is
	// visible as missing. Headcounts stay absent when there are no dates.
	need := map[string]bool{}
	for _, e := range elements {
		need[e] = true
	}
	for _, e := range legacy {
		delete(need, e)
	}
	if !dated {
		for _, e := range headcounts {
			delete(need, e)
		}
	} else if !uses(s, "LeaveDate") {
		warn("NO_LEAVERS", "LeaveDate", "no leaving dates in the file, so nobody was counted as having left")
	}

	// Figures with no source are assumed to be zero, and that is said out loud.
	var assumed []string
	given := func(family string) bool {
		for _, g := range append([]string{""}, Groups...) {
			if _, ok := s.Totals[family+g]; ok {
				return true
			}
		}
		return false
	}
	for _, c := range costs {
		if !uses(s, c.field) && !given(c.element) {
			assumed = append(assumed, c.element)
		}
	}
	for _, e := range []string{"Vac", "Rfund"} {
		if !given(e) {
			assumed = append(assumed, e)
		}
	}
	if !uses(s, "MinimumWage") && !given("NMW") {
		assumed = append(assumed, "NMW")
	}
	if len(assumed) > 0 {
		warn("ASSUMED_ZERO", "totals", "no data for these figures, so they are reported as zero: "+strings.Join(assumed, ", "))
	}

	out := *s
	out.Records, out.Totals = nil, map[string]float64{}
	for e := range need {
		out.Totals[e] = math.Round(t[e])
	}
	keys := make([]string, 0, len(s.Totals))
	for k := range s.Totals {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if t[k] != 0 && math.Round(t[k]) != s.Totals[k] {
			warn("OVERRIDDEN", "totals."+k, fmt.Sprintf("%s: using %v from the inputs file, not %v from the payroll rows", k, s.Totals[k], math.Round(t[k])))
		}
		out.Totals[k] = s.Totals[k]
	}
	return &out, warns, nil
}

func checkReturn(s *tenant.Submission) (errs, warns []tenant.Issue) {
	t := s.Totals
	add := func(list *[]tenant.Issue, code, field, msg string) {
		*list = append(*list, tenant.Issue{Code: code, Field: field, Message: msg})
	}
	old := map[string]bool{}
	for _, e := range legacy {
		old[e] = true
	}
	var missing []string
	for _, e := range elements {
		v, ok := t[e]
		switch {
		case !ok && !old[e]:
			missing = append(missing, e)
		case v < 0:
			add(&errs, "INVALID_VALUE", "totals."+e, e+" cannot be negative")
		case v != math.Trunc(v):
			add(&errs, "INVALID_VALUE", "totals."+e, e+" must be a whole number")
		}
	}
	if len(missing) > 0 {
		add(&errs, "MISSING_TOTAL", "totals", "figures not supplied: "+strings.Join(missing, ", ")+
			". Headcounts need a StartDate column (and LeaveDate), or values in the inputs file")
		return errs, warns
	}
	for _, g := range Groups {
		for _, k := range []string{"Ft", "Pt"} {
			if t["Ovrt"+k+g] > 0 && t["OTHr"+k+g] == 0 {
				add(&errs, "OVERTIME_INCONSISTENCY", "totals.OTHr"+k+g, "Ovrt"+k+g+" has pay but OTHr"+k+g+" has no hours")
			}
			if t["RegWg"+k+g] > 0 && t["CHrs"+k+g] == 0 {
				add(&errs, "HOURS_MISSING", "totals.CHrs"+k+g, "RegWg"+k+g+" has pay but CHrs"+k+g+" has no hours")
			}
			if t["Fst"+k+g]+t["Hire"+k+g] < t["Lst"+k+g] {
				add(&warns, "HEADCOUNT_MOVEMENT", "totals.Lst"+k+g, "Lst"+k+g+" is more than Fst"+k+g+" plus Hire"+k+g+": check for people who changed group or hours")
			}
		}
	}
	var blank []string
	for _, k := range []string{"CompanyName", "Contact", "Phone", "Email", "Position"} {
		if strings.TrimSpace(s.Info[k]) == "" {
			blank = append(blank, k)
		}
	}
	if len(blank) > 0 {
		add(&warns, "DECLARATION_INCOMPLETE", "info", "CSO's file has a place for these and they are blank: "+strings.Join(blank, ", "))
	}
	return errs, warns
}

// ── CSO file ──────────────────────────────────────────────────────────────────

// Now is replaced in tests.
var Now = time.Now

func format(s *tenant.Submission) ([]byte, error) {
	if len(s.Records) > 0 || len(s.Totals) == 0 {
		return nil, fmt.Errorf("EHECS files hold totals: prepare the return first")
	}
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	e := xml.NewEncoder(&b)
	e.Indent("", "  ")
	typ := "O"
	if s.ReturnType == tenant.Amended {
		typ = "A"
	}
	attr := func(k, v string) xml.Attr { return xml.Attr{Name: xml.Name{Local: k}, Value: v} }
	root := xml.StartElement{Name: xml.Name{Local: "EHECS"}, Attr: []xml.Attr{
		attr("Yr", strconv.Itoa(s.Period.Year)), attr("Qtr", strconv.Itoa(s.Period.Index)), attr("TypRt", typ),
		attr("SoftwareName", s.SoftwareUsed), attr("SoftwareVersion", s.SoftwareVer),
		attr("VendorName", s.Info["VendorName"]), attr("VendorPhone", s.Info["VendorPhone"]),
	}}
	var err error
	do := func(f func() error) {
		if err == nil {
			err = f()
		}
	}
	leaf := func(name, value string) {
		do(func() error { return e.EncodeElement(value, xml.StartElement{Name: xml.Name{Local: name}}) })
	}
	section := func(name string, fill func()) {
		st := xml.StartElement{Name: xml.Name{Local: name}}
		do(func() error { return e.EncodeToken(st) })
		fill()
		do(func() error { return e.EncodeToken(st.End()) })
	}
	do(func() error { return e.EncodeToken(root) })
	section("Company", func() {
		leaf("Name", s.Info["CompanyName"])
		for i := 1; i <= 5; i++ {
			leaf(fmt.Sprintf("Addr%d", i), s.Info[fmt.Sprintf("Addr%d", i)])
		}
		changed := "0"
		if strings.EqualFold(s.Info["AddressChanged"], "YES") {
			changed = "1"
		}
		leaf("ChgAd", changed)
		leaf("CBR", s.HoldingNumber)
	})
	section("Declaration", func() {
		leaf("Contact", s.Info["Contact"])
		leaf("Phone", s.Info["Phone"])
		leaf("Email", s.Info["Email"])
		leaf("Date", Now().Format("02012006"))
		leaf("Position", s.Info["Position"])
	})
	section("Data", func() {
		for _, name := range elements {
			leaf(name, strconv.FormatFloat(s.Totals[name], 'f', 0, 64))
		}
	})
	leaf("Comment", s.Comments)
	do(func() error { return e.EncodeToken(root.End()) })
	do(e.Flush)
	if err != nil {
		return nil, err
	}
	b.WriteByte('\n')
	return b.Bytes(), nil
}
