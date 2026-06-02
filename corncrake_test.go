package ehecs_test

import (
	"strings"
	"testing"

	ehecs "github.com/CathalByrneGit/corncrake-sdk"
	_ "github.com/CathalByrneGit/corncrake-sdk/tenants/cso"
	"github.com/CathalByrneGit/corncrake-sdk/tenant"
)

const tenantID = "cso-ehecs"

// validCSV has headers that are slightly varied from the canonical names
// so we can test Jaro-Winkler matching.
const validCSV = `ppsn,emp_ref,occ_code,emp_type,gross_pay,basic_salary,ot_pay,basic_hrs,ot_hours,er_prsi
1234567A,EMP001,4,FULL_TIME,15250.00,14000.00,1250.00,520.0,25.0,1967.25
9876543B,EMP002,2,PART_TIME,8000.00,8000.00,0,312.0,0,1032.00
`

func TestAutoMap_HeaderMatching(t *testing.T) {
	plan, err := ehecs.AutoMap(strings.NewReader(validCSV), tenantID)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Assignments) == 0 {
		t.Fatal("expected assignments, got none")
	}

	// Check that key fields were matched
	assigned := map[string]string{}
	for _, a := range plan.Assignments {
		assigned[a.TargetField] = a.SourceColumn
	}

	tests := []struct{ field, want string }{
		{"PPSN", "ppsn"},
		{"EmploymentID", "emp_ref"},
		{"GrossEarnings", "gross_pay"},
		{"BasicHours", "basic_hrs"},
		{"EmployerPRSI", "er_prsi"},
	}
	for _, tc := range tests {
		if assigned[tc.field] != tc.want {
			t.Errorf("field %q: got source %q, want %q", tc.field, assigned[tc.field], tc.want)
		}
	}
}

func TestAutoMap_UnknownTenant(t *testing.T) {
	_, err := ehecs.AutoMap(strings.NewReader(validCSV), "does-not-exist")
	if err == nil {
		t.Error("expected error for unknown tenant")
	}
}

func TestApplyOverrides(t *testing.T) {
	plan, _ := ehecs.AutoMap(strings.NewReader(validCSV), tenantID)
	ehecs.ApplyOverrides(plan, map[string]string{"GrossEarnings": "gross_pay"})

	for _, a := range plan.Assignments {
		if a.TargetField == "GrossEarnings" {
			if a.AutoMatched {
				t.Error("overridden field should not be marked AutoMatched")
			}
			return
		}
	}
	t.Error("GrossEarnings override not found in assignments")
}

func TestReadSubmission_ValidCSV(t *testing.T) {
	plan, err := ehecs.AutoMap(strings.NewReader(validCSV), tenantID)
	if err != nil {
		t.Fatal(err)
	}

	sub, err := ehecs.ReadSubmission(
		strings.NewReader(validCSV), plan,
		tenant.SubmissionMeta{SoftwareUsed: "TestSuite", SoftwareVer: "1.0"},
		"CSO123456", 2026, 1, "ORIGINAL",
	)
	if err != nil {
		t.Fatal(err)
	}

	if len(sub.Employees) != 2 {
		t.Errorf("expected 2 employees, got %d", len(sub.Employees))
	}
	if sub.Employees[0].PPSN != "1234567A" {
		t.Errorf("unexpected PPSN: %s", sub.Employees[0].PPSN)
	}
	if sub.Employees[0].GrossEarnings != 15250.00 {
		t.Errorf("unexpected GrossEarnings: %f", sub.Employees[0].GrossEarnings)
	}
	if sub.Employees[0].EmploymentType != "FULL_TIME" {
		t.Errorf("unexpected EmploymentType: %s", sub.Employees[0].EmploymentType)
	}
}

func TestValidate_Valid(t *testing.T) {
	sub := validSubmission()
	result, err := ehecs.Validate(sub)
	if err != nil {
		t.Fatal(err)
	}
	if !result.OK() {
		t.Errorf("expected valid submission, got errors: %+v / %+v",
			result.SchemaErrors, result.LogicErrors)
	}
}

func TestValidate_InvalidPPSN(t *testing.T) {
	sub := validSubmission()
	sub.Employees[0].PPSN = "BADPPSN"
	result, _ := ehecs.Validate(sub)
	if result.OK() {
		t.Error("expected schema error for bad PPSN")
	}
	if len(result.SchemaErrors) == 0 || result.SchemaErrors[0].Code != "INVALID_FORMAT" {
		t.Errorf("expected INVALID_FORMAT, got %+v", result.SchemaErrors)
	}
}

func TestValidate_OvertimeInconsistency(t *testing.T) {
	sub := validSubmission()
	sub.Employees[0].OvertimePay = 500
	sub.Employees[0].OvertimeHours = 0
	result, _ := ehecs.Validate(sub)
	if result.OK() {
		t.Error("expected logic error for overtime inconsistency")
	}
	if len(result.LogicErrors) == 0 || result.LogicErrors[0].Code != "OVERTIME_INCONSISTENCY" {
		t.Errorf("expected OVERTIME_INCONSISTENCY, got %+v", result.LogicErrors)
	}
}

func TestValidate_HoursExceededCap(t *testing.T) {
	sub := validSubmission()
	sub.Employees[0].BasicHours = 9999
	result, _ := ehecs.Validate(sub)
	if result.OK() {
		t.Error("expected logic error for hours exceeded cap")
	}
	if result.LogicErrors[0].Code != "HOURS_EXCEEDED" {
		t.Errorf("expected HOURS_EXCEEDED, got %s", result.LogicErrors[0].Code)
	}
}

func TestValidate_ZeroEarningsWarning(t *testing.T) {
	sub := validSubmission()
	sub.Employees[0].GrossEarnings = 0
	sub.Employees[0].BasicPay = 0
	sub.Employees[0].OvertimePay = 0
	result, _ := ehecs.Validate(sub)
	if len(result.Warnings) == 0 {
		t.Error("expected ZERO_EARNINGS warning")
	}
}

func TestValidate_EarningsInconsistency(t *testing.T) {
	sub := validSubmission()
	sub.Employees[0].GrossEarnings = 100
	sub.Employees[0].OvertimePay = 500
	result, _ := ehecs.Validate(sub)
	if result.OK() {
		t.Error("expected logic error for earnings < overtime")
	}
}

func TestFormat_ValidXML(t *testing.T) {
	sub := validSubmission()
	out, err := ehecs.Format(sub)
	if err != nil {
		t.Fatal(err)
	}
	xml := string(out)
	if !strings.Contains(xml, `xmlns="http://www.cso.ie/ehecs/schema/v5"`) {
		t.Error("expected EHECS v5 namespace in output")
	}
	if !strings.Contains(xml, "<PPSN>1234567A</PPSN>") {
		t.Error("expected PPSN in XML output")
	}
	if !strings.Contains(xml, "<GrossEarnings>15250</GrossEarnings>") {
		t.Error("expected GrossEarnings in XML output")
	}
}

func TestListTenants(t *testing.T) {
	tenants := ehecs.ListTenants()
	found := false
	for _, id := range tenants {
		if id == tenantID {
			found = true
		}
	}
	if !found {
		t.Errorf("expected %q in tenant list, got %v", tenantID, tenants)
	}
}

// ── helpers ───────────────────────────────────────────────────────────────────

func validSubmission() *tenant.Submission {
	return &tenant.Submission{
		TenantID:      tenantID,
		HoldingNumber: "CSO123456",
		TaxYear:       2026,
		Quarter:       1,
		ReturnType:    "ORIGINAL",
		Employees: []tenant.EmployeeRecord{{
			PPSN:           "1234567A",
			EmploymentID:   "EMP001",
			OccupationCode: 4,
			EmploymentType: "FULL_TIME",
			GrossEarnings:  15250.00,
			BasicPay:       14000.00,
			OvertimePay:    1250.00,
			BasicHours:     520.0,
			OvertimeHours:  25.0,
			EmployerPRSI:   1967.25,
		}},
	}
}
