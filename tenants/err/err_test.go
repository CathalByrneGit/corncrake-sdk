package err_test

import (
	"encoding/json"
	"strings"
	"testing"

	corncrake "github.com/CathalByrneGit/corncrake-sdk"
	"github.com/CathalByrneGit/corncrake-sdk/mapper"
	"github.com/CathalByrneGit/corncrake-sdk/tenant"
	errt "github.com/CathalByrneGit/corncrake-sdk/tenants/err"
)

// The headings and NULL blanks of Revenue's own CSV template.
const head = "lineItemID,previousLineItemID,employeeID/employeePpsn,employeeID/employmentID,employerReference,name/firstName,name/familyName,address/addressLines/0/addressLine,address/addressLines/1/addressLine,address/addressLines/2/addressLine,address/county,address/eircode,address/countryCode,dateOfBirth,category,subCategory,numberOfDays,paymentDate,amount\n"

func prepare(t *testing.T, rows string) (*tenant.Submission, tenant.ValidationResult) {
	t.Helper()
	plan, err := corncrake.AutoMap(strings.NewReader(head+rows), errt.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Assignments) != 19 {
		t.Fatalf("every template column should map, got %d", len(plan.Assignments))
	}
	s, err := corncrake.ReadSubmission(strings.NewReader(head+rows), plan, mapper.Target{HoldingNumber: "1234567T", Period: tenant.Year(2026)})
	if err != nil {
		t.Fatal(err)
	}
	out, res, err := corncrake.Prepare(s)
	if err != nil {
		t.Fatal(err)
	}
	return out, res
}

func TestUploadFile(t *testing.T) {
	s, res := prepare(t, "Line1,NULL,1234567X,1,RefX,Alpha,Bloggs,LaneX,NULL,NULL,Dublin,A12B3C4,IRL,01/02/1960,TRAVEL_AND_SUBSISTENCE,TRAVEL_VOUCHED,NULL,13/01/2026,100.7\n"+
		"Line2,NULL,NULL,NULL,RefY,Bravo,Bloggs,LaneY,NULL,NULL,Galway,NULL,IRL,1961-03-04,REMOTE_WORKING_DAILY_ALLOWANCE,NULL,5,2026-02-01,16\n")
	if !res.OK() {
		t.Fatal(res.Errors())
	}
	s.SubmissionID, s.RunReference, s.SoftwareUsed, s.SoftwareVer = "Sub01", "Run01", "test", "1"
	b, err := corncrake.Format(s)
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	json.Unmarshal(b, &got)
	json.Unmarshal([]byte(`{"requestType":"EnhancedReportingSubmission","employerRegistrationNumber":"1234567T","taxYear":2026,"softwareUsed":"test","softwareVersion":"1","enhancedReportingRunReference":"Run01","submissionID":"Sub01","requestBody":{"expensesBenefits":[
	{"lineItemID":"Line1","employeeID":{"employeePpsn":"1234567X","employmentID":"1"},"employerReference":"RefX","name":{"firstName":"Alpha","familyName":"Bloggs"},"address":{"addressLines":[{"addressLine":"LaneX"}],"county":"Dublin","eircode":"A12B3C4","countryCode":"IRL"},"dateOfBirth":"1960-02-01","category":"TRAVEL_AND_SUBSISTENCE","subCategory":"TRAVEL_VOUCHED","paymentDate":"2026-01-13","amount":100.70},
	{"lineItemID":"Line2","employerReference":"RefY","name":{"firstName":"Bravo","familyName":"Bloggs"},"address":{"addressLines":[{"addressLine":"LaneY"}],"county":"Galway","countryCode":"IRL"},"dateOfBirth":"1961-03-04","category":"REMOTE_WORKING_DAILY_ALLOWANCE","numberOfDays":5,"paymentDate":"2026-02-01","amount":16}]}}`), &want)
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Errorf("got  %s\nwant %s", g, w)
	}
}

func TestRules(t *testing.T) {
	const person = "1234567X,1,R,A,B,L,NULL,NULL,D,NULL,IRL,NULL,"
	for row, code := range map[string]string{
		"L1,NULL," + person + "TRAVEL_AND_SUBSISTENCE,NULL,NULL,2026-01-01,5":                                       "REQUIRED",       // no sub-category
		"L1,NULL," + person + "REMOTE_WORKING_DAILY_ALLOWANCE,NULL,NULL,2026-01-01,5":                               "REQUIRED",       // no days
		"L1,NULL," + person + "SMALL_BENEFITS_EXEMPTION,TRAVEL_VOUCHED,NULL,2026-01-01,5":                           "INVALID_VALUE",  // sub-category not allowed
		"L1,NULL," + person + "SMALL_BENEFITS_EXEMPTION,NULL,NULL,2025-12-31,5":                                     "OUTSIDE_PERIOD", // wrong year
		"L1,NULL," + person + "SMALL_BENEFITS_EXEMPTION,NULL,NULL,2026-01-01,5.005":                                 "INVALID_VALUE",  // 3 decimals
		"L1,NULL,NULL,NULL,NULL,A,B,NULL,NULL,NULL,D,NULL,IRL,NULL,SMALL_BENEFITS_EXEMPTION,NULL,NULL,2026-01-01,5": "REQUIRED",       // no PPSN and no address
		"L1,NULL,123X,1,R,A,B,L,NULL,NULL,D,NULL,IRL,NULL,SMALL_BENEFITS_EXEMPTION,NULL,NULL,2026-01-01,5":          "INVALID_FORMAT", // PPSN
		"L1,NULL," + person + "GIFTS,NULL,NULL,2026-01-01,5":                                                        "UNREADABLE",     // category
	} {
		_, res := prepare(t, row+"\n")
		found := false
		for _, e := range res.Errors() {
			found = found || e.Code == code
			if strings.Contains(e.Message, "1234567X") {
				t.Error("messages must not contain a PPSN")
			}
		}
		if !found {
			t.Errorf("%s: want %s, got %+v", row, code, res.Errors())
		}
	}
}

func TestDeleteOnly(t *testing.T) {
	s := &tenant.Submission{TenantID: errt.ID, HoldingNumber: "1234567T", Period: tenant.Year(2026), ReturnType: tenant.Original,
		SubmissionID: "S", RunReference: "R", Info: map[string]string{"LineItemIDsToDelete": "a1, a2"}}
	if res, err := corncrake.Validate(s); err != nil || !res.OK() {
		t.Fatal(err, res.Errors())
	}
	b, _ := corncrake.Format(s)
	if !strings.Contains(strings.Join(strings.Fields(string(b)), ""), `"lineItemIDsToDelete":[{"lineItem":"a1"},{"lineItem":"a2"}]`) {
		t.Errorf("%s", b)
	}
}
