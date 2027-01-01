# corncrake-sdk

A Go library that turns a payroll or expenses export into a statutory return: it
maps the columns, checks the rows, works out the figures, writes the agency's
file, and can send the return to a [Corncrake](https://github.com/CathalByrneGit/corncrake) server.

> Independent open-source project. Not affiliated with or endorsed by the CSO,
> Revenue or any government department. Check the output against the agency's
> own guidance before filing.

## Tenants

A tenant is one reporting scheme. The same ID is used in code, mapping files,
URLs and tokens.

| ID | Return | Period | What is reported | File |
|----|--------|--------|------------------|------|
| `cso-ehecs` | CSO Earnings, Hours and Employment Costs Survey | `2026-Q1` | 135 totals, no individuals | XML, laid out as CSO's `EHECSTemplateV6.xml` |
| `revenue-err` | Revenue Enhanced Reporting Requirements | `2026` | one line per payment | JSON for ROS file upload |
| `ie-gender-pay-gap` | Ireland gender pay gap report | `2026` | percentages, no individuals | JSON report (not a portal file) |

For schemes that report totals, rows are added up locally and dropped.
`client.Submit` refuses a return that still contains rows, and so does the server.

## Use

```bash
go get github.com/CathalByrneGit/corncrake-sdk
```

```go
import (
    corncrake "github.com/CathalByrneGit/corncrake-sdk"
    "github.com/CathalByrneGit/corncrake-sdk/client"
    "github.com/CathalByrneGit/corncrake-sdk/mapper"
    "github.com/CathalByrneGit/corncrake-sdk/tenant"
    _ "github.com/CathalByrneGit/corncrake-sdk/tenants/all"
)

plan, err := corncrake.AutoMap(bytes.NewReader(data), "cso-ehecs") // CSV, TSV or .xlsx
err = corncrake.ApplyOverrides(plan, map[string]string{"BasicPay": "salary_q1"})

src, err := corncrake.ReadSubmission(bytes.NewReader(data), plan, mapper.Target{
    HoldingNumber: "EN0038909", Period: tenant.Quarter(2026, 1),
})
src.Info = map[string]string{"CompanyName": "Example Ltd", "Contact": "A. Byrne"}
src.Totals = map[string]float64{"VacMg": 2} // figures payroll does not hold

ret, result, err := corncrake.Prepare(src) // check rows, add up, check the return
if !result.OK() { /* result.Errors() */ }

file, err := corncrake.Format(ret) // the agency's file

c, err := corncrake.NewClient("cso-ehecs", "MyPayroll", "1.0",
    client.WithBaseURL("https://returns.example.ie/corncrake/v1"))
receipt, err := c.Submit(ctx, ret, token)
```

## What to expect from the mapper

- Columns are found by name, so order does not matter and extra columns are ignored.
- One column feeds one field. Nothing is counted twice.
- A heading with no convincing match is left unmapped.
- A cell that cannot be read with certainty (`N/A`, `15.250,00`, `#REF!`) is an
  error naming the line. It never becomes zero.
- Dates may be `2026-01-31`, `31/01/2026` or Excel dates.
- Messages name lines, never PPSNs or people.

## EHECS notes

One row per employment for the quarter.

- Start and leaving dates give the headcounts. Without them, put the headcounts in `Totals`.
- SOC 2010 major groups 1–3 count as managers and professionals, 4, 6 and 7 as
  clerical, sales and service, and 5, 8 and 9 as production and other manual.
- Regular pay is basic pay, allowances and shift premiums. Bonuses are the irregular ones.
- Apprentices have their own lines and are left out of the full-time and part-time figures.
- Average apprentices and other persons are weighted by days employed, then rounded.
- Figures with no data are reported as zero, with a warning that lists them.

CSO's *Notes for Payroll Software Providers* (version 5.1) has not been checked
line by line against this package. Do that, or ask CSO, before filing for real.

## ERR notes

The output is the file for ROS upload. Sending to Revenue's web service directly
needs a ROS certificate and signed requests, which this library does not do.

## Gender pay gap notes

Follows S.I. 264/2022 as amended by S.I. 259/2024 and 212/2025. `WorkingHours` is
yours to supply, worked out as Regulation 4 says. Groups under 10 get a warning,
because the figure may reveal someone's pay.

## Adding a tenant

Register a `tenant.Config` from `init()`. It holds the source fields, the rules,
an optional `Prepare` step, the allowed totals and the file writer. The mapper,
client, command line and server then work with it unchanged.
`tenants/gpg` is a compact example.

## Licence

MIT
