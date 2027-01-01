package mapper_test

import (
	"strings"
	"testing"

	"github.com/CathalByrneGit/corncrake-sdk/mapper"
	"github.com/CathalByrneGit/corncrake-sdk/tenant"
	_ "github.com/CathalByrneGit/corncrake-sdk/tenants/all"
)

const id = "cso-ehecs"

var target = mapper.Target{HoldingNumber: "EN1", Period: tenant.Quarter(2026, 1)}

func plan(t *testing.T, header string) (*mapper.MappingPlan, map[string]string) {
	t.Helper()
	p, err := mapper.AutoMap(strings.NewReader(header+"\n"), id)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	cols := map[string]bool{}
	for _, a := range p.Assignments {
		if cols[a.SourceColumn] {
			t.Errorf("column %q is used twice", a.SourceColumn)
		}
		cols[a.SourceColumn], got[a.TargetField] = true, a.SourceColumn
	}
	return p, got
}

func TestNames(t *testing.T) {
	for header, want := range map[string]map[string]string{
		"Gross Pay,basicPay,EMPLOYER-PRSI": {"GrossEarnings": "Gross Pay", "BasicPay": "basicPay", "EmployerPRSI": "EMPLOYER-PRSI"},
		"overtme_pay,basic_hour":           {"OvertimePay": "overtme_pay", "BasicHours": "basic_hour"},
		"employee_id,emp_ref":              {"EmploymentID": "emp_ref"},
		// Each of these used to be matched to something it is not.
		"employee_id,bonus_hours": {"EmploymentID": "employee_id", "EmployerPRSI": "", "Bonuses": "", "BasicHours": ""},
		"ot_pay,ot_hours":         {"OvertimePay": "ot_pay", "OvertimeHours": "ot_hours", "ShiftPremiums": "", "OtherBenefits": ""},
		"employee_prsi":           {"EmployerPRSI": ""},
	} {
		_, got := plan(t, header)
		for f, col := range want {
			if got[f] != col {
				t.Errorf("%s: %s ← %q, want %q", header, f, got[f], col)
			}
		}
	}
}

// A saved mapping holds names only. It must work whatever the column order, and
// with extra columns.
func TestColumnOrderDoesNotMatter(t *testing.T) {
	p, _ := plan(t, "basic_pay,gross_pay,emp_ref")
	p.Columns = nil // as after loading from a file
	s, err := mapper.ReadSubmission(strings.NewReader("name,emp_ref,extra,gross_pay,basic_pay\nAoife,E1,7,15250,14000\n"), p, target)
	if err != nil {
		t.Fatal(err)
	}
	r := s.Records[0]
	if r.Text["EmploymentID"] != "E1" || r.Num["GrossEarnings"] != 15250 || r.Num["BasicPay"] != 14000 {
		t.Errorf("%+v", r)
	}
}

func TestRefusesAmbiguousMappings(t *testing.T) {
	p, _ := plan(t, "emp_ref,basic_pay")
	for name, file := range map[string]string{"missing column": "emp_ref\nE1\n", "repeated column": "emp_ref,basic_pay,basic_pay\nE1,1,2\n"} {
		if _, err := mapper.ReadSubmission(strings.NewReader(file), p, target); err == nil {
			t.Errorf("%s should be refused", name)
		}
	}
	p.Assignments = append(p.Assignments, mapper.ColumnMapping{SourceColumn: "basic_pay", TargetField: "ShiftPremiums"})
	if _, err := mapper.ReadSubmission(strings.NewReader("emp_ref,basic_pay\nE1,1\n"), p, target); err == nil {
		t.Error("one column feeding two fields should be refused")
	}
}

func TestOverrides(t *testing.T) {
	p, _ := plan(t, "emp_ref,basic_pay,x")
	if err := mapper.ApplyOverrides(p, map[string]string{"Allowances": "basic_pay"}); err != nil {
		t.Fatal(err)
	}
	for _, a := range p.Assignments {
		if a.TargetField == "BasicPay" {
			t.Error("the automatic match should give way")
		}
	}
	for f, c := range map[string]string{"Nope": "x", "BasicPay": "nope"} {
		if mapper.ApplyOverrides(p, map[string]string{f: c}) == nil {
			t.Errorf("%s=%s should be refused", f, c)
		}
	}
}

func TestNumbers(t *testing.T) {
	for in, want := range map[string]float64{"15250": 15250, "15,250.00": 15250, "€1,234,567.5": 1234567.5, "-5": -5, ".5": .5, "1.5E+4": 15000, "€ 12": 12} {
		if got, err := mapper.ParseNumber(in); err != nil || got != want {
			t.Errorf("%q = %v, %v", in, got, err)
		}
	}
	for _, in := range []string{"15.250,00", "1234,56", "1,23,456", "N/A", "#REF!", "12k", "NaN", "Inf", "0x1F", "-", "1e999", "(100)"} {
		if got, err := mapper.ParseNumber(in); err == nil {
			t.Errorf("%q was read as %v", in, got)
		}
	}
}

func TestDates(t *testing.T) {
	for in, want := range map[string]string{"2026-01-31": "2026-01-31", "31/01/2026": "2026-01-31", "1/2/2026": "2026-02-01", "46053": "2026-01-31"} {
		if got, err := mapper.ParseDate(in); err != nil || got != want {
			t.Errorf("%q = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"01/31/2026", "2026-02-30", "soon", "20260131"} {
		if got, err := mapper.ParseDate(in); err == nil {
			t.Errorf("%q was read as %q", in, got)
		}
	}
}
