package ehecs_test

import (
	"encoding/xml"
	"strings"
	"testing"
	"time"

	corncrake "github.com/CathalByrneGit/corncrake-sdk"
	"github.com/CathalByrneGit/corncrake-sdk/mapper"
	"github.com/CathalByrneGit/corncrake-sdk/tenant"
	"github.com/CathalByrneGit/corncrake-sdk/tenants/ehecs"
)

// The element names of CSO's EHECSTemplateV6.xml, in order, written out in full
// so that a mistake in the shorthand in ehecs.go shows up here.
const csoElements = `FstFtMg FstFtCl FstFtOt LstFtMg LstFtCl LstFtOt HireFtMg HireFtCl HireFtOt FstPtMg FstPtCl FstPtOt LstPtMg LstPtCl LstPtOt HirePtMg HirePtCl HirePtOt AppMg AppCl AppOt OtPerMg OtPerCl OtPerOt VacMg VacCl VacOt NMWMg NMWCl NMWOt RegWgFtMg RegWgFtCl RegWgFtOt OvrtFtMg OvrtFtCl OvrtFtOt IrrBFtMg IrrBFtCl IrrBFtOt RegWgPtMg RegWgPtCl RegWgPtOt OvrtPtMg OvrtPtCl OvrtPtOt IrrBPtMg IrrBPtCl IrrBPtOt AppWgMg AppWgCl AppWgOt CHrsFtMg CHrsFtCl CHrsFtOt OTHrFtMg OTHrFtCl OTHrFtOt CHrsPtMg CHrsPtCl CHrsPtOt OTHrPtMg OTHrPtCl OTHrPtOt CHrsApMg CHrsApCl CHrsApOt OTHrApMg OTHrApCl OTHrApOt ALFtMg ALFtCl ALFtOt MatFtMg MatFtCl MatFtOt SicFtMg SicFtCl SicFtOt OtLFtMg OtLFtCl OtLFtOt ALPtMg ALPtCl ALPtOt MatPtMg MatPtCl MatPtOt SicPtMg SicPtCl SicPtOt OtLPtMg OtLPtCl OtLPtOt LApMg LApCl LApOt PenMg PenCl PenOt LibIns PRSIMg PRSICl PRSIOt IncCtMg IncCtCl IncCtOt RedMg RedCl RedOt OtSocMg OtSocCl OtSocOt SSecApMg SSecApCl SSecApOt CarMg CarCl CarOt StksMg StksCl StksOt VHIMg VHICl VHIOt HseMg HseCl HseOt OtBenMg OtBenCl OtBenOt TrExp OtExp TrSub OtSub Rfund`

// Columns are deliberately not in field order, with one that is not used.
const payroll = `employee_name,gross_pay,emp_ref,hire_date,end_date,occ_code,contract_type,basic_pay,ot_pay,hours_worked,ot_hours,employer_prsi,bonus
Aoife Murphy,16250,E1,2019-04-01,,4,FT,14000,1250,480,25,1967.25,1000
Brian Kelly,8000.40,E2,2026-02-02,,2,PT,8000.40,0,312,0,1032,
Cian Walsh,5000,E3,2015-01-05,2026-01-30,9,Full-time,5000,,160,,550,
Dara Ryan,3000,E4,2025-09-01,,5,Apprentice,3000,,400,,90,
`

func prepared(t *testing.T, csv string, info map[string]string, totals map[string]float64) (*tenant.Submission, tenant.ValidationResult) {
	t.Helper()
	plan, err := corncrake.AutoMap(strings.NewReader(csv), ehecs.ID)
	if err != nil {
		t.Fatal(err)
	}
	s, err := corncrake.ReadSubmission(strings.NewReader(csv), plan, mapper.Target{HoldingNumber: "EN0038909", Period: tenant.Quarter(2026, 1)})
	if err != nil {
		t.Fatal(err)
	}
	s.Info, s.Totals = info, totals
	out, res, err := corncrake.Prepare(s)
	if err != nil {
		t.Fatal(err)
	}
	return out, res
}

func has(list []tenant.Issue, code string) bool {
	for _, i := range list {
		if i.Code == code {
			return true
		}
	}
	return false
}

func TestTotals(t *testing.T) {
	s, res := prepared(t, payroll, nil, nil)
	if !res.OK() {
		t.Fatalf("errors: %+v", res.Errors())
	}
	want := map[string]float64{
		"FstFtCl": 1, "LstFtCl": 1, "RegWgFtCl": 14000, "OvrtFtCl": 1250, "IrrBFtCl": 1000, "CHrsFtCl": 480, "OTHrFtCl": 25, "PRSICl": 1967,
		"LstPtMg": 1, "HirePtMg": 1, "RegWgPtMg": 8000, "CHrsPtMg": 312, "PRSIMg": 1032, // hired 2 February
		"FstFtOt": 1, "RegWgFtOt": 5000, "CHrsFtOt": 160, "PRSIOt": 550, // left 30 January
		"AppOt": 1, "AppWgOt": 3000, "CHrsApOt": 400, "SSecApOt": 90, // apprentice: own lines only
	}
	for k, v := range s.Totals {
		if v != want[k] {
			t.Errorf("%s = %v, want %v", k, v, want[k])
		}
	}
	if s.Records != nil {
		t.Error("individual rows must be dropped")
	}
	if !has(res.Warnings, "ASSUMED_ZERO") || !has(res.Warnings, "DECLARATION_INCOMPLETE") {
		t.Errorf("missing figures must be pointed out: %+v", res.Warnings)
	}
}

func TestFileMatchesCSOTemplate(t *testing.T) {
	ehecs.Now = func() time.Time { return time.Date(2026, 4, 7, 0, 0, 0, 0, time.UTC) }
	s, _ := prepared(t, payroll, map[string]string{"CompanyName": "Murphy & Sons", "Contact": "A"}, map[string]float64{"VacMg": 2})
	s.ReturnType = tenant.Amended
	b, err := corncrake.Format(s)
	if err != nil {
		t.Fatal(err)
	}
	type node struct {
		XMLName xml.Name
		Attrs   []xml.Attr `xml:",any,attr"`
		Text    string     `xml:",chardata"`
		Kids    []node     `xml:",any"`
	}
	var root node
	if err := xml.Unmarshal(b, &root); err != nil {
		t.Fatal(err)
	}
	names := func(n node) (out []string) {
		for _, k := range n.Kids {
			out = append(out, k.XMLName.Local)
		}
		return out
	}
	attrs := map[string]string{}
	for _, a := range root.Attrs {
		attrs[a.Name.Local] = a.Value
	}
	if root.XMLName.Local != "EHECS" || root.XMLName.Space != "" || attrs["Yr"] != "2026" || attrs["Qtr"] != "1" || attrs["TypRt"] != "A" || len(attrs) != 7 {
		t.Errorf("root: %v %v", root.XMLName, attrs)
	}
	if got := strings.Join(names(root), " "); got != "Company Declaration Data Comment" {
		t.Errorf("sections: %s", got)
	}
	if got := strings.Join(names(root.Kids[0]), " "); got != "Name Addr1 Addr2 Addr3 Addr4 Addr5 ChgAd CBR" {
		t.Errorf("Company: %s", got)
	}
	if got := strings.Join(names(root.Kids[1]), " "); got != "Contact Phone Email Date Position" || root.Kids[1].Kids[3].Text != "07042026" {
		t.Errorf("Declaration: %s", got)
	}
	if got := strings.Join(names(root.Kids[2]), " "); got != csoElements || len(root.Kids[2].Kids) != 135 {
		t.Errorf("Data has %d elements, or the wrong order: %s", len(root.Kids[2].Kids), got)
	}
	for _, k := range root.Kids[2].Kids {
		if k.XMLName.Local == "VacMg" && k.Text != "2" {
			t.Errorf("VacMg = %q", k.Text)
		}
	}
	for _, private := range []string{"Aoife", "E1"} {
		if strings.Contains(string(b), private) {
			t.Errorf("the file must not identify anyone: found %q", private)
		}
	}
}

func TestHeadcountsNeedDates(t *testing.T) {
	csv := "emp_ref,occ_code,emp_type,basic_pay,hours,prsi\nE1,4,FT,100,10,5\n"
	_, res := prepared(t, csv, nil, nil)
	if !has(res.LogicErrors, "MISSING_TOTAL") {
		t.Fatalf("expected MISSING_TOTAL, got %+v", res)
	}
	heads := map[string]float64{}
	for _, e := range strings.Fields(csoElements)[:18] {
		heads[e] = 0
	}
	heads["FstFtCl"], heads["LstFtCl"] = 1, 1
	if _, res := prepared(t, csv, nil, heads); !res.OK() {
		t.Errorf("headcounts from the inputs file should be enough: %+v", res.Errors())
	}
}

func TestRowErrors(t *testing.T) {
	const head = "emp_ref,hire_date,end_date,occ_code,emp_type,basic_pay,ot_pay,hours,ot_hours,prsi,gross\n"
	for name, c := range map[string]struct{ rows, code string }{
		"overtime without hours": {"E1,2020-01-01,,4,FT,100,50,10,,5,150", "OVERTIME_INCONSISTENCY"},
		"too many hours":         {"E1,2020-01-01,,4,FT,100,,2200,,5,100", "HOURS_EXCEEDED"}, // 90 days × 24 = 2160
		"bad occupation":         {"E1,2020-01-01,,4.5,FT,100,,10,,5,100", "INVALID_VALUE"},
		"negative pay":           {"E1,2020-01-01,,4,FT,-100,,10,,5,-100", "INVALID_VALUE"},
		"repeated employee":      {"E1,2020-01-01,,4,FT,1,,1,,1,1\nE1,2020-01-01,,4,FT,1,,1,,1,1", "DUPLICATE_RECORD"},
		"dates reversed":         {"E1,2026-03-01,2026-02-01,4,FT,1,,1,,1,1", "DATE_ORDER"},
		"missing start date":     {"E1,2026-03-01,,4,FT,1,,1,,1,1\nE2,,,4,FT,1,,1,,1,1", "REQUIRED"},
		"missing PRSI":           {"E1,2020-01-01,,4,FT,100,,10,,,100", "REQUIRED"},
		"unknown type":           {"E1,2020-01-01,,4,Permanent,100,,10,,5,100", "UNREADABLE"},
		"not a number":           {"E1,2020-01-01,,4,FT,N/A,,10,,5,100", "UNREADABLE"},
	} {
		if s, res := prepared(t, head+c.rows+"\n", nil, nil); s != nil || !has(res.Errors(), c.code) {
			t.Errorf("%s: want %s, got %+v", name, c.code, res.Errors())
		}
	}
	if _, res := prepared(t, head+"E1,2020-01-01,,4,FT,100,,10,,5,900\n", nil, nil); !has(res.Warnings, "GROSS_MISMATCH") {
		t.Error("expected GROSS_MISMATCH")
	}
}
