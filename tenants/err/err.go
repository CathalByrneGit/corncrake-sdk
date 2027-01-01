// Package err is Revenue's Enhanced Reporting Requirements: tax-free travel and
// subsistence, remote working allowance and small benefits paid to employees.
//
// The output is the JSON file that Revenue's ROS "file upload" accepts. Sending
// it straight to Revenue's web service needs a ROS digital certificate and a
// signed request, which this package does not do.
//
// Sources, from github.com/revenue-ie/paye-employers-documentation (PIT4):
//   - rest/paye-employers-rest-api-pit4.json, for names, types and limits
//   - data-items/ERR - Enhanced Reporting Submission Request Data Items.pdf
//   - examples/Screen_Upload_Examples/JSON, for the file envelope
package err

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/CathalByrneGit/corncrake-sdk/tenant"
)

const ID = "revenue-err"

const (
	travel  = "TRAVEL_AND_SUBSISTENCE"
	remote  = "REMOTE_WORKING_DAILY_ALLOWANCE"
	benefit = "SMALL_BENEFITS_EXEMPTION"
)

var yesNo = map[string]string{"Y": "YES", "N": "NO", "TRUE": "YES", "FALSE": "NO", "1": "YES", "0": "NO"}

func init() {
	text := func(id, label string, req bool, aliases ...string) tenant.FieldDef {
		return tenant.FieldDef{ID: id, Label: label, Required: req, Aliases: aliases}
	}
	tenant.Register(&tenant.Config{
		ID:         ID,
		Name:       "Revenue Enhanced Reporting Requirements (ERR)",
		Version:    "PIT4, data items 1.1",
		PeriodKind: tenant.Yearly,
		NullTokens: []string{"NULL"}, // used for blanks in Revenue's CSV template
		// The first alias of each field is its heading in Revenue's CSV template.
		Fields: []tenant.FieldDef{
			text("LineItemID", "Line item ID", true, "lineItemID", "line_id"),
			text("PreviousLineItemID", "Previous line item ID, when correcting", false, "previousLineItemID"),
			text("PPSN", "PPSN", false, "employeeID/employeePpsn", "ppsn", "pps_number", "pps_no"),
			text("EmploymentID", "Employment ID", false, "employeeID/employmentID", "employment_id"),
			text("EmployerReference", "Employer reference (staff number)", false, "employerReference", "staff_no", "employee_id", "emp_ref"),
			text("FirstName", "First name", true, "name/firstName", "first_name", "forename"),
			text("FamilyName", "Family name", true, "name/familyName", "family_name", "last_name", "surname"),
			text("AddressLine1", "Address line 1", false, "address/addressLines/0/addressLine", "address_1", "address_line_1"),
			text("AddressLine2", "Address line 2", false, "address/addressLines/1/addressLine", "address_2", "address_line_2"),
			text("AddressLine3", "Address line 3", false, "address/addressLines/2/addressLine", "address_3", "address_line_3"),
			text("County", "County", false, "address/county"),
			text("Eircode", "Eircode", false, "address/eircode"),
			text("CountryCode", "Country code (3 letters)", false, "address/countryCode"),
			{ID: "DateOfBirth", Label: "Date of birth", Type: tenant.Date, Aliases: []string{"dateOfBirth", "dob"}},
			{ID: "Category", Label: "Category", Required: true, Aliases: []string{"category", "expense_category"},
				Values: []string{travel, remote, benefit},
				Synonyms: map[string]string{"TRAVEL_&_SUBSISTENCE": travel, "SMALL_BENEFIT_EXEMPTION": benefit,
					"REMOTE_WORKING_ALLOWANCE": remote, "RWDA": remote, "SBE": benefit, "T&S": travel}},
			{ID: "SubCategory", Label: "Sub-category", Aliases: []string{"subCategory", "expense_type"},
				Values: []string{"TRAVEL_VOUCHED", "TRAVEL_UNVOUCHED", "SUBSISTENCE_VOUCHED", "SUBSISTENCE_UNVOUCHED",
					"SITE_BASED_EMPLOYEES", "EMERGENCY_TRAVEL", "EATING_ON_SITE", "ADVANCE_PAYMENT"}},
			{ID: "NumberOfDays", Label: "Number of days", Type: tenant.Number, Aliases: []string{"numberOfDays", "days"}},
			{ID: "PaymentDate", Label: "Payment date", Type: tenant.Date, Required: true, Aliases: []string{"paymentDate", "pay_date", "date_paid"}},
			{ID: "Amount", Label: "Amount (€)", Type: tenant.Number, Required: true, Aliases: []string{"amount", "value"}},
			{ID: "AdvancePaymentReconciliation", Label: "Reconciles an earlier advance payment", Aliases: []string{"advancePaymentReconciliation"},
				Values: []string{"YES", "NO"}, Synonyms: yesNo},
		},
		Info: []tenant.InfoDef{
			{ID: "LineItemIDsToDelete", Label: "Line item IDs to delete from this run, separated by commas"},
			{ID: "AgentTain", Label: "Agent TAIN, if an agent files for the employer"},
		},
		CheckReturn:   check,
		Format:        format,
		ContentType:   "application/json",
		FileExtension: "json",
	})
}

var (
	ppsn      = regexp.MustCompile(`^\d{7}[A-Za-z]{1,2}$`)
	idText    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,50}$`)
	country   = regexp.MustCompile(`^[A-Za-z]{3}$`)
	eircode   = regexp.MustCompile(`^[A-Za-z0-9 ]{7,8}$`)
	tain      = regexp.MustCompile(`^\d{5}[A-Wa-w]$`)
	regNumber = regexp.MustCompile(`^\d{7}[A-Wa-w][A-ITWXZa-itwxz]?$`)
)

func deletions(s *tenant.Submission) []string {
	return strings.FieldsFunc(s.Info["LineItemIDsToDelete"], func(r rune) bool { return r == ',' || r == ' ' })
}

func check(s *tenant.Submission) (errs, warns []tenant.Issue) {
	top := func(code, field, msg string) {
		errs = append(errs, tenant.Issue{Code: code, Field: field, Message: msg})
	}
	if !regNumber.MatchString(s.HoldingNumber) {
		top("INVALID_FORMAT", "holdingNumber", "for ERR the holding number is the employer registration number: 7 digits and 1 or 2 letters")
	}
	if s.Period.Year < 2024 {
		top("INVALID_VALUE", "period", "ERR starts with tax year 2024")
	}
	if t := s.Info["AgentTain"]; t != "" && !tain.MatchString(t) {
		top("INVALID_FORMAT", "info.AgentTain", "an agent TAIN is 5 digits and a letter")
	}
	dels := deletions(s)
	for _, id := range dels {
		if !idText.MatchString(id) {
			top("INVALID_FORMAT", "info.LineItemIDsToDelete", fmt.Sprintf("%q is not a line item ID", id))
		}
	}
	if len(s.Records) == 0 && len(dels) == 0 {
		top("REQUIRED", "records", "there is nothing to report or delete")
	}

	ids := map[string]bool{}
	maxDays := float64(s.Period.Days())
	for i, r := range s.Records {
		issue := func(list *[]tenant.Issue, code, field, format string, a ...any) {
			*list = append(*list, tenant.Issue{Code: code, Field: fmt.Sprintf("records[%d].%s", i, field),
				Message: tenant.Where(i, r) + ": " + fmt.Sprintf(format, a...)})
		}
		t := r.Text
		for _, f := range []string{"LineItemID", "PreviousLineItemID"} {
			if t[f] != "" && !idText.MatchString(t[f]) {
				issue(&errs, "INVALID_FORMAT", f, "%s can hold up to 50 letters, digits, - and _", f)
			}
		}
		if ids[t["LineItemID"]] {
			issue(&errs, "DUPLICATE_RECORD", "LineItemID", "this line item ID is already in the file")
		}
		ids[t["LineItemID"]] = true

		if t["PPSN"] != "" {
			if !ppsn.MatchString(t["PPSN"]) {
				issue(&errs, "INVALID_FORMAT", "PPSN", "a PPSN is 7 digits and 1 or 2 letters")
			}
			if t["EmploymentID"] == "" {
				issue(&errs, "REQUIRED", "EmploymentID", "an employment ID is needed with a PPSN")
			} else if len(t["EmploymentID"]) > 20 || !idText.MatchString(t["EmploymentID"]) {
				issue(&errs, "INVALID_FORMAT", "EmploymentID", "an employment ID can hold up to 20 letters, digits, - and _")
			}
		} else {
			for _, f := range []string{"EmployerReference", "AddressLine1", "DateOfBirth"} {
				if t[f] == "" {
					issue(&errs, "REQUIRED", f, "%s is needed when there is no PPSN", f)
				}
			}
			if t["EmploymentID"] != "" {
				issue(&errs, "INVALID_VALUE", "EmploymentID", "leave the employment ID blank when there is no PPSN")
			}
		}
		for f, limit := range map[string]int{"FirstName": 100, "FamilyName": 100, "AddressLine1": 100, "AddressLine2": 100, "AddressLine3": 100, "County": 35, "EmployerReference": 50} {
			if len([]rune(t[f])) > limit {
				issue(&errs, "TOO_LONG", f, "%s can hold up to %d characters", f, limit)
			}
		}
		if t["CountryCode"] != "" && !country.MatchString(t["CountryCode"]) {
			issue(&errs, "INVALID_FORMAT", "CountryCode", "use a 3-letter country code such as IRL")
		}
		if t["Eircode"] != "" && !eircode.MatchString(t["Eircode"]) {
			issue(&errs, "INVALID_FORMAT", "Eircode", "an Eircode has 7 characters")
		}
		if d := t["PaymentDate"]; !strings.HasPrefix(d, strconv.Itoa(s.Period.Year)+"-") {
			issue(&errs, "OUTSIDE_PERIOD", "PaymentDate", "the payment date is not in tax year %d", s.Period.Year)
		}
		amount := r.Num["Amount"]
		if math.Abs(amount*100-math.Round(amount*100)) > 1e-6 || math.Abs(amount) > 999999999 {
			issue(&errs, "INVALID_VALUE", "Amount", "the amount must have at most 2 decimal places")
		}
		days, hasDays := r.Num["NumberOfDays"]
		switch t["Category"] {
		case travel:
			if t["SubCategory"] == "" {
				issue(&errs, "REQUIRED", "SubCategory", "travel and subsistence needs a sub-category")
			}
		case remote:
			if !hasDays {
				issue(&errs, "REQUIRED", "NumberOfDays", "the remote working allowance needs a number of days")
			} else if math.Abs(amount) > math.Abs(days)*3.20+0.005 {
				issue(&warns, "OVER_DAILY_RATE", "Amount", "this is more than €3.20 a day, the most that can be paid tax-free")
			}
		}
		if t["Category"] != travel && t["SubCategory"] != "" {
			issue(&errs, "INVALID_VALUE", "SubCategory", "only travel and subsistence has sub-categories")
		}
		if t["AdvancePaymentReconciliation"] == "YES" && (t["Category"] != travel || t["SubCategory"] == "ADVANCE_PAYMENT") {
			issue(&errs, "INVALID_VALUE", "AdvancePaymentReconciliation", "only a travel or subsistence item can reconcile an advance payment")
		}
		if hasDays && (days != math.Trunc(days) || math.Abs(days) > maxDays) {
			issue(&errs, "INVALID_VALUE", "NumberOfDays", "the number of days must be whole and no more than the days in the year")
		}
	}
	return errs, warns
}

// ── ROS upload file ───────────────────────────────────────────────────────────

type employeeID struct {
	PPSN         string `json:"employeePpsn"`
	EmploymentID string `json:"employmentID"`
}
type name struct {
	First  string `json:"firstName"`
	Family string `json:"familyName"`
}
type line struct {
	Text string `json:"addressLine"`
}
type address struct {
	Lines   []line `json:"addressLines,omitempty"`
	County  string `json:"county,omitempty"`
	Eircode string `json:"eircode,omitempty"`
	Country string `json:"countryCode,omitempty"`
}
type item struct {
	ID          string      `json:"lineItemID"`
	Previous    string      `json:"previousLineItemID,omitempty"`
	Employee    *employeeID `json:"employeeID,omitempty"`
	Reference   string      `json:"employerReference,omitempty"`
	Name        name        `json:"name"`
	Address     *address    `json:"address,omitempty"`
	DOB         string      `json:"dateOfBirth,omitempty"`
	Category    string      `json:"category"`
	SubCategory string      `json:"subCategory,omitempty"`
	Date        string      `json:"paymentDate"`
	Days        *int        `json:"numberOfDays,omitempty"`
	Amount      json.Number `json:"amount"`
	Reconciles  bool        `json:"advancePaymentReconciliation,omitempty"`
}
type deletion struct {
	ID string `json:"lineItem"`
}
type body struct {
	Items   []item     `json:"expensesBenefits,omitempty"`
	Deletes []deletion `json:"lineItemIDsToDelete,omitempty"`
}
type file struct {
	RequestType string `json:"requestType"`
	Employer    string `json:"employerRegistrationNumber"`
	Agent       string `json:"agentTain,omitempty"`
	TaxYear     int    `json:"taxYear"`
	Software    string `json:"softwareUsed"`
	Version     string `json:"softwareVersion"`
	Run         string `json:"enhancedReportingRunReference"`
	Submission  string `json:"submissionID"`
	Body        body   `json:"requestBody"`
}

func format(s *tenant.Submission) ([]byte, error) {
	if s.RunReference == "" || s.SubmissionID == "" {
		return nil, errors.New("an ERR file needs a run reference and a submission ID")
	}
	f := file{"EnhancedReportingSubmission", s.HoldingNumber, s.Info["AgentTain"], s.Period.Year,
		s.SoftwareUsed, s.SoftwareVer, s.RunReference, s.SubmissionID, body{}}
	for _, r := range s.Records {
		t := r.Text
		it := item{ID: t["LineItemID"], Previous: t["PreviousLineItemID"], Reference: t["EmployerReference"],
			Name: name{t["FirstName"], t["FamilyName"]}, DOB: t["DateOfBirth"], Category: t["Category"],
			SubCategory: t["SubCategory"], Date: t["PaymentDate"],
			Amount:     json.Number(strconv.FormatFloat(r.Num["Amount"], 'f', 2, 64)),
			Reconciles: t["AdvancePaymentReconciliation"] == "YES"}
		if t["PPSN"] != "" {
			it.Employee = &employeeID{t["PPSN"], t["EmploymentID"]}
		}
		a := address{County: t["County"], Eircode: t["Eircode"], Country: t["CountryCode"]}
		for _, k := range []string{"AddressLine1", "AddressLine2", "AddressLine3"} {
			if t[k] != "" {
				a.Lines = append(a.Lines, line{t[k]})
			}
		}
		if len(a.Lines) > 0 {
			it.Address = &a
		}
		if d, ok := r.Num["NumberOfDays"]; ok {
			n := int(d)
			it.Days = &n
		}
		f.Body.Items = append(f.Body.Items, it)
	}
	for _, id := range deletions(s) {
		f.Body.Deletes = append(f.Body.Deletes, deletion{id})
	}
	out, err := json.MarshalIndent(f, "", "  ")
	return append(out, '\n'), err
}
