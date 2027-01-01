// Package gpg calculates Ireland's gender pay gap figures.
//
// Like EHECS it reports totals only: employee rows are read and dropped locally.
//
// The calculations follow the Employment Equality Act 1998 (Section 20A)
// (Gender Pay Gap Information) Regulations 2022 (S.I. 264/2022) as amended by
// S.I. 259/2024 and S.I. 212/2025. No upload format for the government's Gender
// Pay Gap Portal was found when this was written, so the output is a plain JSON
// report to copy from, not a portal file. The written statement explaining any
// gap is the employer's own work.
package gpg

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/CathalByrneGit/corncrake-sdk/tenant"
)

const ID = "ie-gender-pay-gap"

// SmallGroup is the group size under which a figure may reveal someone's pay.
const SmallGroup = 10

var quartiles = []string{"Lower", "LowerMiddle", "UpperMiddle", "Upper"}

var totals = func() []string {
	out := []string{"Employees", "EmployeesMale", "EmployeesFemale"}
	for _, g := range []string{"HourlyGap", "PartTimeHourlyGap", "TemporaryHourlyGap", "BonusGap"} {
		out = append(out, "Mean"+g, "Median"+g)
	}
	out = append(out, "BonusMalePct", "BonusFemalePct", "BenefitInKindMalePct", "BenefitInKindFemalePct")
	for _, q := range quartiles {
		out = append(out, "Quartile"+q+"MalePct", "Quartile"+q+"FemalePct")
	}
	return out
}()

func init() {
	yesNo := map[string]string{"Y": "YES", "N": "NO", "TRUE": "YES", "FALSE": "NO", "1": "YES", "0": "NO"}
	flag := func(id, label string, aliases ...string) tenant.FieldDef {
		return tenant.FieldDef{ID: id, Label: label, Required: true, Aliases: aliases, Values: []string{"YES", "NO"}, Synonyms: yesNo}
	}
	tenant.Register(&tenant.Config{
		ID:         ID,
		Name:       "Ireland gender pay gap report",
		Version:    "S.I. 264/2022 as amended to S.I. 212/2025",
		PeriodKind: tenant.Yearly,
		Fields: []tenant.FieldDef{
			{ID: "EmployeeRef", Label: "Employee reference", Required: true, Aliases: []string{"employee_ref", "employee_id", "staff_no", "emp_ref", "employment_id"}},
			{ID: "Gender", Label: "Gender", Required: true, Aliases: []string{"gender", "sex"},
				Values: []string{"MALE", "FEMALE", "OTHER"}, Synonyms: map[string]string{"M": "MALE", "F": "FEMALE", "MAN": "MALE", "WOMAN": "FEMALE", "X": "OTHER", "NON_BINARY": "OTHER"}},
			{ID: "OrdinaryPay", Label: "Ordinary pay in the 12 months (€): basic pay, allowances, shift premium, overtime", Type: tenant.Number, Required: true, Aliases: []string{"ordinary_pay", "annual_ordinary_pay"}},
			{ID: "Bonus", Label: "Bonus pay in the 12 months (€)", Type: tenant.Number, Aliases: []string{"bonus", "bonus_pay", "bonuses"}},
			{ID: "BonusDays", Label: "Days the bonus covers, if not the 12 months", Type: tenant.Number, Aliases: []string{"bonus_days", "bonus_period_days"}},
			{ID: "WorkingHours", Label: "Working hours in the 12 months", Type: tenant.Number, Required: true, Aliases: []string{"working_hours", "annual_hours", "hours_worked"}},
			flag("PartTime", "Part-time (yes/no)", "part_time", "is_part_time"),
			flag("Temporary", "On a temporary contract (yes/no)", "temporary", "is_temporary", "temporary_contract"),
			flag("BenefitInKind", "Received a benefit in kind (yes/no)", "benefit_in_kind", "bik"),
		},
		Totals:        totals,
		Info:          []tenant.InfoDef{{ID: "SnapshotDate", Label: "Snapshot date, a day in June (YYYY-MM-DD)"}, {ID: "CompanyName", Label: "Company name"}},
		CheckRecords:  checkRecords,
		Prepare:       prepare,
		CheckReturn:   checkReturn,
		Format:        format,
		ContentType:   "application/json",
		FileExtension: "json",
	})
}

func snapshot(s *tenant.Submission) (time.Time, error) {
	d, err := time.Parse("2006-01-02", s.Info["SnapshotDate"])
	if err != nil || d.Month() != time.June || d.Year() != s.Period.Year {
		return d, fmt.Errorf("give SnapshotDate in the inputs file as a day in June %d, such as %d-06-15", s.Period.Year, s.Period.Year)
	}
	return d, nil
}

func checkRecords(s *tenant.Submission) (errs, warns []tenant.Issue) {
	if _, err := snapshot(s); err != nil {
		errs = append(errs, tenant.Issue{Code: "REQUIRED", Field: "info.SnapshotDate", Message: err.Error()})
	}
	seen := map[string]bool{}
	other := 0
	for i, r := range s.Records {
		bad := func(code, field, msg string) {
			errs = append(errs, tenant.Issue{Code: code, Field: fmt.Sprintf("records[%d].%s", i, field), Message: tenant.Where(i, r) + ": " + msg})
		}
		if seen[r.Text["EmployeeRef"]] {
			bad("DUPLICATE_RECORD", "EmployeeRef", "this employee is already in the file")
		}
		seen[r.Text["EmployeeRef"]] = true
		for _, f := range []string{"OrdinaryPay", "Bonus"} {
			if r.Num[f] < 0 {
				bad("INVALID_VALUE", f, f+" cannot be negative")
			}
		}
		if r.Num["WorkingHours"] <= 0 || r.Num["WorkingHours"] > 366*24 {
			bad("INVALID_VALUE", "WorkingHours", "working hours must be more than 0 and no more than the hours in a year")
		}
		if r.Has("BonusDays") && r.Num["BonusDays"] < 1 {
			bad("INVALID_VALUE", "BonusDays", "the days the bonus covers must be 1 or more")
		}
		if r.Text["Gender"] == "OTHER" {
			other++
		}
	}
	if other > 0 {
		warns = append(warns, tenant.Issue{Code: "NOT_COMPARED", Field: "Gender",
			Message: fmt.Sprintf("%d employee(s) are recorded as neither male nor female. The regulations compare men and women only, so they count in the headcount and the quartiles but not in the gaps", other)})
	}
	return errs, warns
}

type person struct {
	male, female, partTime, temporary, bik bool
	hourly, bonus                          float64
}

func prepare(s *tenant.Submission) (*tenant.Submission, []tenant.Issue, error) {
	snap, err := snapshot(s)
	if err != nil {
		return nil, nil, err
	}
	year := snap.Sub(snap.AddDate(-1, 0, 0)).Hours() / 24 // days in the 12 months to the snapshot

	var all []person
	for _, r := range s.Records {
		bonus := r.Num["Bonus"]
		if d := r.Num["BonusDays"]; d > 0 {
			bonus = bonus / d * year
		}
		all = append(all, person{
			male: r.Text["Gender"] == "MALE", female: r.Text["Gender"] == "FEMALE",
			partTime: r.Text["PartTime"] == "YES", temporary: r.Text["Temporary"] == "YES", bik: r.Text["BenefitInKind"] == "YES",
			bonus: bonus, hourly: (r.Num["OrdinaryPay"] + bonus) / r.Num["WorkingHours"],
		})
	}
	var warns []tenant.Issue
	t := map[string]float64{}

	gap := func(name, what string, in func(person) bool, value func(person) float64) {
		var m, f []float64
		for _, p := range all {
			if in(p) && p.male {
				m = append(m, value(p))
			} else if in(p) && p.female {
				f = append(f, value(p))
			}
		}
		if len(m) == 0 || len(f) == 0 || mean(m) == 0 || median(m) == 0 {
			warns = append(warns, tenant.Issue{Code: "NOT_CALCULABLE", Field: "totals.Mean" + name,
				Message: fmt.Sprintf("the gap for %s cannot be worked out: %d men and %d women", what, len(m), len(f))})
			return
		}
		t["Mean"+name] = pct(mean(m)-mean(f), mean(m))
		t["Median"+name] = pct(median(m)-median(f), median(m))
		if len(m) < SmallGroup || len(f) < SmallGroup {
			warns = append(warns, tenant.Issue{Code: "SMALL_GROUP", Field: "totals.Mean" + name,
				Message: fmt.Sprintf("the gap for %s rests on %d men and %d women, so it may reveal what someone earns: take advice before publishing", what, len(m), len(f))})
		}
	}
	hourly := func(p person) float64 { return p.hourly }
	gap("HourlyGap", "all employees", func(person) bool { return true }, hourly)
	gap("PartTimeHourlyGap", "part-time employees", func(p person) bool { return p.partTime }, hourly)
	gap("TemporaryHourlyGap", "temporary employees", func(p person) bool { return p.temporary }, hourly)
	gap("BonusGap", "employees paid a bonus", func(p person) bool { return p.bonus > 0 }, func(p person) float64 { return p.bonus })

	count := func(in func(person) bool) (n float64) {
		for _, p := range all {
			if in(p) {
				n++
			}
		}
		return n
	}
	men, women := count(func(p person) bool { return p.male }), count(func(p person) bool { return p.female })
	t["Employees"], t["EmployeesMale"], t["EmployeesFemale"] = float64(len(all)), men, women
	if men > 0 {
		t["BonusMalePct"] = pct(count(func(p person) bool { return p.male && p.bonus > 0 }), men)
		t["BenefitInKindMalePct"] = pct(count(func(p person) bool { return p.male && p.bik }), men)
	}
	if women > 0 {
		t["BonusFemalePct"] = pct(count(func(p person) bool { return p.female && p.bonus > 0 }), women)
		t["BenefitInKindFemalePct"] = pct(count(func(p person) bool { return p.female && p.bik }), women)
	}

	male, female, size := bands(all)
	for i, q := range quartiles {
		if size[i] > 0 {
			t["Quartile"+q+"MalePct"] = pct(float64(male[i]), float64(size[i]))
			t["Quartile"+q+"FemalePct"] = pct(float64(female[i]), float64(size[i]))
		}
	}
	if len(all)%4 != 0 {
		warns = append(warns, tenant.Issue{Code: "UNEVEN_QUARTILES", Field: "totals",
			Message: fmt.Sprintf("%d employees do not divide into four equal bands, and the regulations do not say what to do: the bands here hold %v", len(all), size)})
	}
	if len(all) < 50 {
		warns = append(warns, tenant.Issue{Code: "BELOW_THRESHOLD", Field: "totals.Employees", Message: "reporting applies to employers with 50 or more employees"})
	}

	out := *s
	out.Records, out.Totals = nil, t
	return &out, warns, nil
}

// bands splits employees into four pay bands, lowest first. People on the same
// hourly rate who fall across a boundary are shared out so that each band gets,
// as nearly as possible, the same mix of men and women (Regulation 10(3)).
func bands(all []person) (male, female, size [4]int) {
	ps := append([]person{}, all...)
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].hourly < ps[j].hourly })
	n := len(ps)
	bandEnd := func(b int) int { return (b + 1) * n / 4 }
	band := 0
	for i := 0; i < n; {
		j, m, f := i, 0, 0
		for ; j < n && ps[j].hourly == ps[i].hourly; j++ {
			if ps[j].male {
				m++
			} else if ps[j].female {
				f++
			}
		}
		total, done, mDone, fDone := j-i, 0, 0, 0
		for done < total {
			for bandEnd(band) <= i+done {
				band++
			}
			take := min(total-done, bandEnd(band)-i-done)
			done += take
			// Cumulative shares, rounded, so the counts add up exactly.
			mTo := int(math.Round(float64(m) * float64(done) / float64(total)))
			mfTo := int(math.Round(float64(m+f) * float64(done) / float64(total)))
			male[band] += mTo - mDone
			female[band] += (mfTo - mTo) - fDone
			size[band] += take
			mDone, fDone = mTo, mfTo-mTo
		}
		i = j
	}
	return male, female, size
}

func mean(v []float64) float64 {
	sum := 0.0
	for _, x := range v {
		sum += x
	}
	return sum / float64(len(v))
}

func median(v []float64) float64 {
	s := append([]float64{}, v...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

// pct is a as a percentage of b, to two decimal places.
func pct(a, b float64) float64 {
	v := math.Round(a*10000/b) / 100
	if v == 0 {
		return 0 // not -0
	}
	return v
}

func checkReturn(s *tenant.Submission) (errs, warns []tenant.Issue) {
	add := func(code, field, msg string) {
		errs = append(errs, tenant.Issue{Code: code, Field: field, Message: msg})
	}
	if _, err := snapshot(s); err != nil {
		add("REQUIRED", "info.SnapshotDate", err.Error())
	}
	t := s.Totals
	if t["Employees"] < 1 || t["EmployeesMale"]+t["EmployeesFemale"] > t["Employees"] {
		add("INVALID_VALUE", "totals.Employees", "the headcounts do not add up")
	}
	for k, v := range t {
		if strings.HasSuffix(k, "Pct") && (v < 0 || v > 100) {
			add("INVALID_VALUE", "totals."+k, k+" must be between 0 and 100")
		}
		if strings.HasSuffix(k, "Gap") && v > 100 {
			add("INVALID_VALUE", "totals."+k, k+" cannot be more than 100")
		}
	}
	for _, q := range quartiles {
		if t["Quartile"+q+"MalePct"]+t["Quartile"+q+"FemalePct"] > 100.02 {
			add("INVALID_VALUE", "totals.Quartile"+q+"MalePct", "the "+q+" quartile adds up to more than 100%")
		}
	}
	return errs, warns
}

func format(s *tenant.Submission) ([]byte, error) {
	out, err := json.MarshalIndent(struct {
		Report       string             `json:"report"`
		Note         string             `json:"note"`
		Company      string             `json:"companyName,omitempty"`
		Employer     string             `json:"employer"`
		SnapshotDate string             `json:"snapshotDate"`
		Figures      map[string]float64 `json:"figures"`
	}{"Ireland gender pay gap", "Gaps are percentages of men's pay; a positive gap means men are paid more. This is not a portal upload file.",
		s.Info["CompanyName"], s.HoldingNumber, s.Info["SnapshotDate"], s.Totals}, "", "  ")
	return append(out, '\n'), err
}
