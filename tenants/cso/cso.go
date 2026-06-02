// Package cso provides the CSO EHECS v5 tenant implementation.
//
// Importing this package registers the "cso-ehecs" tenant automatically:
//
//	import _ "github.com/CathalByrneGit/corncrake-sdk/tenants/cso"
//
// The validation rules are sourced from:
//   - CSO Notes for Payroll Software Providers on EHECS Requirements v4.0
//   - EHECS XML Schema v5 (xmlns="http://www.cso.ie/ehecs/schema/v5")
package cso

import (
	"encoding/xml"
	"fmt"
	"regexp"

	"github.com/CathalByrneGit/corncrake-sdk/tenant"
)

const TenantID = "cso-ehecs"

// BasicHoursQuarterlyCap: 168 hrs/week × 13 weeks.
const basicHoursCap = 2184.0

func init() {
	tenant.Register(&tenant.Config{
		ID:        TenantID,
		Name:      "CSO Earnings, Hours and Employment Costs Survey (EHECS)",
		Version:   "v5",
		BaseURL:   "https://api.cso.ie/ehecs/v1",
		FieldSchema: ehecs_fields,
		Validator: &EHECSValidator{},
		Formatter: &EHECSXMLFormatter{},
	})
}

// ── Field schema ──────────────────────────────────────────────────────────────

var ehecs_fields = []tenant.FieldDef{
	{
		ID: "PPSN", Label: "Employee ID / PPSN",
		Required: true, Numeric: false,
		Aliases: []string{"ppsn", "pps_number", "employee_id", "emp_id", "staff_id"},
	},
	{
		ID: "EmploymentID", Label: "Employment ID (internal reference)",
		Required: true, Numeric: false,
		Aliases: []string{"employment_id", "emp_ref", "payroll_id", "staff_no"},
	},
	{
		ID: "OccupationCode", Label: "Occupation Code (CSO SOC-2010, 1–9)",
		Required: true, Numeric: true,
		Aliases: []string{"occupation", "occ_code", "job_code", "soc_code"},
	},
	{
		ID: "EmploymentType", Label: "Employment Type",
		Required: true, Numeric: false,
		Aliases: []string{"emp_type", "employment_type", "contract_type", "work_type"},
	},
	{
		ID: "GrossEarnings", Label: "Gross Earnings (€)",
		Required: true, Numeric: true,
		Aliases: []string{"gross_earnings", "gross_pay", "total_pay", "gross"},
	},
	{
		ID: "BasicPay", Label: "Basic Pay (€)",
		Required: true, Numeric: true,
		Aliases: []string{"basic_pay", "basic_salary", "base_pay", "salary"},
	},
	{
		ID: "OvertimePay", Label: "Overtime Pay (€)",
		Required: false, Numeric: true,
		Aliases: []string{"overtime_pay", "ot_pay", "overtime"},
	},
	{
		ID: "BasicHours", Label: "Basic Hours Worked",
		Required: true, Numeric: true,
		Aliases: []string{"basic_hours", "hours_worked", "basic_hrs", "hours"},
	},
	{
		ID: "OvertimeHours", Label: "Overtime Hours",
		Required: false, Numeric: true,
		Aliases: []string{"overtime_hours", "ot_hours", "ot_hrs"},
	},
	{
		ID: "EmployerPRSI", Label: "Employer PRSI (€)",
		Required: true, Numeric: true,
		Aliases: []string{"employer_prsi", "er_prsi", "prsi_employer", "prsi"},
	},
	{
		ID: "Bonuses", Label: "Bonuses (€)",
		Required: false, Numeric: true,
		Aliases: []string{"bonuses", "bonus"},
	},
	{
		ID: "Allowances", Label: "Allowances (€)",
		Required: false, Numeric: true,
		Aliases: []string{"allowances", "allowance"},
	},
	{
		ID: "ShiftPremiums", Label: "Shift Premiums (€)",
		Required: false, Numeric: true,
		Aliases: []string{"shift_premiums", "shift_premium", "shift_pay"},
	},
	{
		ID: "OtherSubsidies", Label: "Other Subsidies (€)",
		Required: false, Numeric: true,
		Aliases: []string{"other_subsidies", "subsidies", "subsidy"},
	},
}

// ── Validator ─────────────────────────────────────────────────────────────────

// EHECSValidator implements tenant.Validator with statutory EHECS rules.
type EHECSValidator struct{}

var ppsnRe = regexp.MustCompile(`^[0-9]{7}[A-Z]{1,2}$`)

var validEmploymentTypes = map[string]bool{
	"FULL_TIME": true, "PART_TIME": true,
	"TRAINEE": true, "APPRENTICE": true, "OTHER": true,
}

func (v *EHECSValidator) ValidateSchema(s *tenant.Submission) []tenant.ValidationItem {
	var errs []tenant.ValidationItem
	add := func(code, field, msg string) {
		errs = append(errs, tenant.ValidationItem{Code: code, Field: field, Message: msg})
	}

	if s.HoldingNumber == "" {
		add("REQUIRED", "holdingNumber", "holdingNumber is required")
	}
	if s.TaxYear < 2008 || s.TaxYear > 2099 {
		add("INVALID_VALUE", "taxYear",
			fmt.Sprintf("taxYear must be 2008–2099, got %d", s.TaxYear))
	}
	if s.Quarter < 1 || s.Quarter > 4 {
		add("INVALID_VALUE", "quarter",
			fmt.Sprintf("quarter must be 1–4, got %d", s.Quarter))
	}
	if s.ReturnType != "ORIGINAL" && s.ReturnType != "AMENDED" {
		add("INVALID_VALUE", "returnType", "returnType must be ORIGINAL or AMENDED")
	}
	if len(s.Employees) == 0 {
		add("REQUIRED", "employees", "at least one employee record is required")
		return errs
	}

	for i, emp := range s.Employees {
		p := fmt.Sprintf("employees[%d]", i)
		if !ppsnRe.MatchString(emp.PPSN) {
			add("INVALID_FORMAT", p+".ppsn",
				fmt.Sprintf("%s.ppsn: must be 7 digits + 1–2 uppercase letters, got %q", p, emp.PPSN))
		}
		if emp.EmploymentID == "" {
			add("REQUIRED", p+".employmentId", p+".employmentId is required")
		}
		if emp.OccupationCode < 1 || emp.OccupationCode > 9 {
			add("INVALID_VALUE", p+".occupationCode",
				fmt.Sprintf("%s.occupationCode: must be 1–9 (CSO SOC-2010), got %d", p, emp.OccupationCode))
		}
		if !validEmploymentTypes[emp.EmploymentType] {
			add("INVALID_VALUE", p+".employmentType",
				fmt.Sprintf("%s.employmentType: must be FULL_TIME|PART_TIME|TRAINEE|APPRENTICE|OTHER", p))
		}
		for _, check := range []struct {
			v float64
			f string
		}{
			{emp.GrossEarnings, p + ".grossEarnings"},
			{emp.BasicPay, p + ".basicPay"},
			{emp.BasicHours, p + ".basicHours"},
			{emp.OvertimePay, p + ".overtimePay"},
			{emp.OvertimeHours, p + ".overtimeHours"},
			{emp.EmployerPRSI, p + ".employerPRSI"},
		} {
			if check.v < 0 {
				add("INVALID_VALUE", check.f, check.f+" must be >= 0")
			}
		}
	}
	return errs
}

func (v *EHECSValidator) ValidateLogic(s *tenant.Submission) (errors, warnings []tenant.ValidationItem) {
	addErr := func(code, field, msg string) {
		errors = append(errors, tenant.ValidationItem{Code: code, Field: field, Message: msg})
	}
	addWarn := func(code, field, msg string) {
		warnings = append(warnings, tenant.ValidationItem{Code: code, Field: field, Message: msg})
	}

	for i, emp := range s.Employees {
		p := fmt.Sprintf("employees[%d] PPSN=%s", i, emp.PPSN)
		fi := func(f string) string { return fmt.Sprintf("employees[%d].%s", i, f) }

		if emp.OvertimePay > 0 && emp.OvertimeHours == 0 {
			addErr("OVERTIME_INCONSISTENCY", fi("overtimeHours"),
				p+": OvertimePay > 0 but OvertimeHours = 0")
		}
		if emp.GrossEarnings < emp.OvertimePay {
			addErr("EARNINGS_INCONSISTENCY", fi("grossEarnings"),
				fmt.Sprintf("%s: GrossEarnings (%.2f) < OvertimePay (%.2f)",
					p, emp.GrossEarnings, emp.OvertimePay))
		}
		if emp.BasicHours > basicHoursCap {
			addErr("HOURS_EXCEEDED", fi("basicHours"),
				fmt.Sprintf("%s: BasicHours (%.1f) exceeds quarterly cap of %.0f",
					p, emp.BasicHours, basicHoursCap))
		}
		if emp.GrossEarnings == 0 {
			addWarn("ZERO_EARNINGS", fi("grossEarnings"),
				p+": GrossEarnings is zero — confirm this is intended")
		}
		if emp.EmployerPRSI == 0 && emp.EmploymentType == "FULL_TIME" {
			addWarn("ZERO_PRSI_FULL_TIME", fi("employerPRSI"),
				p+": EmployerPRSI is zero for a FULL_TIME employee")
		}
	}
	return errors, warnings
}

// ── XML Formatter ─────────────────────────────────────────────────────────────

// EHECSXMLFormatter produces schema v5-compliant XML.
type EHECSXMLFormatter struct{}

func (f *EHECSXMLFormatter) ContentType() string  { return "application/xml" }
func (f *EHECSXMLFormatter) FileExtension() string { return "xml" }

func (f *EHECSXMLFormatter) Format(s *tenant.Submission) ([]byte, error) {
	doc := ehecs_xml_doc{
		Xmlns:         "http://www.cso.ie/ehecs/schema/v5",
		HoldingNumber: s.HoldingNumber,
		Quarter:       s.Quarter,
		Year:          s.TaxYear,
		ReturnType:    s.ReturnType,
	}
	for _, emp := range s.Employees {
		doc.Employees.Records = append(doc.Employees.Records, ehecs_xml_emp{
			PPSN:           emp.PPSN,
			EmploymentID:   emp.EmploymentID,
			OccupationCode: emp.OccupationCode,
			EmploymentType: emp.EmploymentType,
			GrossEarnings:  emp.GrossEarnings,
			BasicPay:       emp.BasicPay,
			OvertimePay:    emp.OvertimePay,
			BasicHours:     emp.BasicHours,
			OvertimeHours:  emp.OvertimeHours,
			EmployerPRSI:   emp.EmployerPRSI,
			Bonuses:        emp.Bonuses,
			Allowances:     emp.Allowances,
			ShiftPremiums:  emp.ShiftPremiums,
			OtherSubsidies: emp.OtherSubsidies,
		})
	}
	out, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("xml marshal: %w", err)
	}
	return append([]byte(xml.Header), out...), nil
}

// ── XML structs ───────────────────────────────────────────────────────────────

type ehecs_xml_doc struct {
	XMLName       xml.Name        `xml:"EHECSReturn"`
	Xmlns         string          `xml:"xmlns,attr"`
	HoldingNumber string          `xml:"HoldingNumber,attr"`
	Quarter       int             `xml:"Quarter,attr"`
	Year          int             `xml:"Year,attr"`
	ReturnType    string          `xml:"ReturnType,attr"`
	Employees     ehecs_xml_emps  `xml:"Employees"`
}

type ehecs_xml_emps struct {
	Records []ehecs_xml_emp `xml:"Employee"`
}

type ehecs_xml_emp struct {
	PPSN           string  `xml:"PPSN"`
	EmploymentID   string  `xml:"EmploymentID"`
	OccupationCode int     `xml:"OccupationCode"`
	EmploymentType string  `xml:"EmploymentType"`
	GrossEarnings  float64 `xml:"GrossEarnings"`
	BasicPay       float64 `xml:"BasicPay"`
	OvertimePay    float64 `xml:"OvertimePay"`
	BasicHours     float64 `xml:"BasicHours"`
	OvertimeHours  float64 `xml:"OvertimeHours"`
	EmployerPRSI   float64 `xml:"EmployerPRSI"`
	Bonuses        float64 `xml:"Bonuses"`
	Allowances     float64 `xml:"Allowances"`
	ShiftPremiums  float64 `xml:"ShiftPremiums"`
	OtherSubsidies float64 `xml:"OtherSubsidies"`
}
