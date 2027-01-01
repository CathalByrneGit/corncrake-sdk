package tenant

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// PeriodKind is the length of a reporting period.
type PeriodKind string

const (
	Quarterly PeriodKind = "quarter"
	Monthly   PeriodKind = "month"
	Yearly    PeriodKind = "year"
)

// Period is one reporting period. Its text form is "2026-Q1", "2026-M03" or
// "2026", and that form is used in URLs, JSON and file names.
type Period struct {
	Kind  PeriodKind
	Year  int
	Index int // quarter 1–4 or month 1–12; 0 for a year
}

// Quarter returns a quarterly period.
func Quarter(year, q int) Period { return Period{Quarterly, year, q} }

// Month returns a monthly period.
func Month(year, m int) Period { return Period{Monthly, year, m} }

// Year returns a yearly period.
func Year(year int) Period { return Period{Yearly, year, 0} }

// ParsePeriod reads the text form of a period.
func ParsePeriod(s string) (Period, error) {
	bad := fmt.Errorf("invalid period %q: use 2026-Q1, 2026-M03 or 2026", s)
	y, rest, more := strings.Cut(s, "-")
	year, err := strconv.Atoi(y)
	if err != nil || len(y) != 4 || year < 2000 || year > 2099 {
		return Period{}, bad
	}
	if !more {
		return Year(year), nil
	}
	if len(rest) < 2 {
		return Period{}, bad
	}
	n, err := strconv.Atoi(rest[1:])
	if err != nil {
		return Period{}, bad
	}
	var p Period
	switch rest[0] {
	case 'Q':
		p = Quarter(year, n)
	case 'M':
		p = Month(year, n)
	default:
		return Period{}, bad
	}
	// The round trip rejects out-of-range and oddly written numbers.
	if p.check() != nil || p.String() != s {
		return Period{}, bad
	}
	return p, nil
}

func (p Period) check() error {
	ok := p.Year >= 2000 && p.Year <= 2099
	switch p.Kind {
	case Quarterly:
		ok = ok && p.Index >= 1 && p.Index <= 4
	case Monthly:
		ok = ok && p.Index >= 1 && p.Index <= 12
	case Yearly:
		ok = ok && p.Index == 0
	default:
		ok = false
	}
	if !ok {
		return fmt.Errorf("invalid period %+v", struct {
			Kind        PeriodKind
			Year, Index int
		}{p.Kind, p.Year, p.Index})
	}
	return nil
}

func (p Period) String() string {
	switch p.Kind {
	case Quarterly:
		return fmt.Sprintf("%04d-Q%d", p.Year, p.Index)
	case Monthly:
		return fmt.Sprintf("%04d-M%02d", p.Year, p.Index)
	case Yearly:
		return fmt.Sprintf("%04d", p.Year)
	}
	return ""
}

// First and Last are the first and last calendar days of the period.
func (p Period) First() time.Time {
	m := 1
	switch p.Kind {
	case Quarterly:
		m = (p.Index-1)*3 + 1
	case Monthly:
		m = p.Index
	}
	return time.Date(p.Year, time.Month(m), 1, 0, 0, 0, 0, time.UTC)
}

func (p Period) Last() time.Time {
	n := 12
	switch p.Kind {
	case Quarterly:
		n = 3
	case Monthly:
		n = 1
	}
	return p.First().AddDate(0, n, -1)
}

// Days is the number of calendar days in the period.
func (p Period) Days() int { return int(p.Last().Sub(p.First()).Hours()/24) + 1 }

// Containing returns the period of the given kind that contains t.
func Containing(kind PeriodKind, t time.Time) Period {
	switch kind {
	case Quarterly:
		return Quarter(t.Year(), (int(t.Month())-1)/3+1)
	case Monthly:
		return Month(t.Year(), int(t.Month()))
	}
	return Year(t.Year())
}

// Previous returns the period immediately before p.
func (p Period) Previous() Period { return Containing(p.Kind, p.First().AddDate(0, 0, -1)) }

func (p Period) MarshalJSON() ([]byte, error) {
	if err := p.check(); err != nil {
		return nil, err
	}
	return json.Marshal(p.String())
}

func (p *Period) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	v, err := ParsePeriod(s)
	if err == nil {
		*p = v
	}
	return err
}
