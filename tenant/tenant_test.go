package tenant

import (
	"encoding/json"
	"testing"
)

func TestPeriods(t *testing.T) {
	for in, want := range map[string][2]string{"2026-Q1": {"2026-01-01", "2026-03-31"}, "2024-M02": {"2024-02-01", "2024-02-29"}, "2026": {"2026-01-01", "2026-12-31"}, "2026-Q4": {"2026-10-01", "2026-12-31"}} {
		p, err := ParsePeriod(in)
		if err != nil || p.String() != in || p.First().Format("2006-01-02") != want[0] || p.Last().Format("2006-01-02") != want[1] {
			t.Errorf("%s: %v %v %v", in, p, p.Last(), err)
		}
	}
	for _, in := range []string{"", "banana", "2026-Q5", "2026-Q0", "2026-M13", "2026-M3", "2026-Q01", "99", "1999", "2026-", "2026-Q", "2026-q1", "+026"} {
		if _, err := ParsePeriod(in); err == nil {
			t.Errorf("%q should be refused", in)
		}
	}
	if p := Quarter(2026, 1).Previous(); p != Quarter(2025, 4) {
		t.Error(p)
	}
}

func TestSubmissionJSONRoundTrip(t *testing.T) {
	in := `{"tenantId":"x","holdingNumber":"EN1","period":"2026-Q1","returnType":"ORIGINAL","records":[{"A":"1","B":2.5}]}`
	var s Submission
	if err := json.Unmarshal([]byte(in), &s); err != nil {
		t.Fatal(err)
	}
	if s.Records[0].Text["A"] != "1" || s.Records[0].Num["B"] != 2.5 {
		t.Errorf("%+v", s.Records)
	}
	if out, _ := json.Marshal(s); string(out) != in {
		t.Errorf("%s", out)
	}
	for _, bad := range []string{`{"period":"2026-Q9"}`, `{"records":[{"A":{}}]}`} {
		if json.Unmarshal([]byte(bad), &s) == nil {
			t.Errorf("%s should be refused", bad)
		}
	}
}
