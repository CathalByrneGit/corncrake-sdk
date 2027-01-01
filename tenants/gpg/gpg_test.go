package gpg

import (
	"fmt"
	"testing"

	"github.com/CathalByrneGit/corncrake-sdk/tenant"
	"github.com/CathalByrneGit/corncrake-sdk/validator"
)

func row(ref int, gender string, pay, bonus, hours float64, partTime string) tenant.Record {
	return tenant.NewRecord(map[string]any{"EmployeeRef": fmt.Sprint(ref), "Gender": gender, "OrdinaryPay": pay, "Bonus": bonus,
		"WorkingHours": hours, "PartTime": partTime, "Temporary": "NO", "BenefitInKind": "NO"})
}

func TestFigures(t *testing.T) {
	s := &tenant.Submission{TenantID: ID, HoldingNumber: "1234567T", Period: tenant.Year(2026), ReturnType: tenant.Original,
		Info: map[string]string{"SnapshotDate": "2026-06-15"},
		Records: []tenant.Record{
			// Hourly: men 20, 30, 40 (mean 30, median 30); women 10, 25 and, with bonus, 22.
			row(1, "MALE", 20000, 0, 1000, "NO"), row(2, "MALE", 30000, 0, 1000, "NO"), row(3, "MALE", 39000, 1000, 1000, "NO"),
			row(4, "FEMALE", 10000, 0, 1000, "YES"), row(5, "FEMALE", 25000, 0, 1000, "NO"), row(6, "FEMALE", 21500, 500, 1000, "NO"),
			row(7, "MALE", 10000, 0, 500, "YES"), row(8, "FEMALE", 50000, 0, 1000, "NO"),
		}}
	out, res, err := validator.Prepare(s)
	if err != nil || !res.OK() {
		t.Fatal(err, res.Errors())
	}
	// Men 20,30,40,20: mean 27.5, median 25. Women 10,25,22,50: mean 26.75, median 23.5.
	for k, want := range map[string]float64{
		"Employees": 8, "MeanHourlyGap": 2.73, "MedianHourlyGap": 6, "MeanPartTimeHourlyGap": 50, "MeanBonusGap": 50, "MedianBonusGap": 50,
		"BonusMalePct": 25, "BonusFemalePct": 25, "BenefitInKindMalePct": 0,
		"QuartileLowerMalePct": 50, "QuartileUpperMalePct": 50, // sorted: F10 M20 | M20 F22 | F25 M30 | M40 F50
	} {
		if got, ok := out.Totals[k]; !ok || got != want {
			t.Errorf("%s = %v (present %v), want %v", k, got, ok, want)
		}
	}
	if _, ok := out.Totals["MeanTemporaryHourlyGap"]; ok {
		t.Error("a gap with nobody in it must be left out, not reported as zero")
	}
	if out.Records != nil {
		t.Error("rows must be dropped")
	}
}

func TestBonusIsAdjustedToTheYear(t *testing.T) {
	r := row(1, "MALE", 0, 730, 1000, "NO")
	r.Num["BonusDays"] = 730
	s := &tenant.Submission{Period: tenant.Year(2026), Info: map[string]string{"SnapshotDate": "2026-06-15"}, Records: []tenant.Record{r, row(2, "FEMALE", 0, 365, 1000, "NO")}}
	out, _, err := prepare(s)
	if err != nil || out.Totals["MeanBonusGap"] != 0 {
		t.Errorf("a 2-year bonus counts half: gap %v, %v", out.Totals["MeanBonusGap"], err)
	}
}

func TestTiedRatesAreSharedAcrossBands(t *testing.T) {
	var ps []person
	for i := 0; i < 40; i++ {
		ps = append(ps, person{male: i < 20, female: i >= 20, hourly: 15}) // men first: the worst case
	}
	m, f, n := bands(ps)
	for b := 0; b < 4; b++ {
		if m[b] != 5 || f[b] != 5 || n[b] != 10 {
			t.Errorf("band %d: %d men, %d women of %d", b, m[b], f[b], n[b])
		}
	}
	for n := 1; n < 30; n++ { // counts always add up
		ps = nil
		for i := 0; i < n; i++ {
			ps = append(ps, person{male: i%3 == 0, female: i%3 == 1, hourly: float64(i / 5)})
		}
		m, f, size := bands(ps)
		if size[0]+size[1]+size[2]+size[3] != n || m[0]+m[1]+m[2]+m[3] != (n+2)/3 || f[0]+f[1]+f[2]+f[3] != (n+1)/3 {
			t.Errorf("n=%d: %v %v %v", n, m, f, size)
		}
	}
}
