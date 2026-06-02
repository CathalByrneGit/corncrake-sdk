# corncrake-sdk

[![CI](https://github.com/CathalByrneGit/corncrake-sdk/actions/workflows/ci.yml/badge.svg)](https://github.com/CathalByrneGit/corncrake-sdk/actions)
[![Go Reference](https://pkg.go.dev/badge/github.com/CathalByrneGit/corncrake-sdk.svg)](https://pkg.go.dev/github.com/CathalByrneGit/corncrake-sdk)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

A Go library for mapping, validating, formatting, and submitting statutory survey returns to national statistical institutes.

Ships with a built-in tenant for the **CSO EHECS** survey. Add your own scheme by implementing two small interfaces — the mapper, validator, formatter, and REST client work unchanged for any registered tenant.

> Independent open-source project. Not affiliated with or endorsed by the CSO.

Part of the [Corncrake toolchain](#ecosystem).

---

## What it does

Takes a CSV or Excel payroll export from any source system — SAP, Workday, Oracle, a bespoke ERP, a spreadsheet — and handles:

- **Column mapping** — Jaro-Winkler fuzzy matching of source headers to target fields, with manual override support
- **Validation** — two-layer checks: schema (field formats, required fields) and logic (cross-field consistency rules)
- **Formatting** — serialisation to the tenant's wire format (XML for EHECS)
- **Submission** — REST client following Revenue PAYE Modernisation endpoint conventions

---

## Tenant architecture

A **tenant** is a configuration bundle describing one statistical reporting scheme. The CSO EHECS scheme ships built in. Adding a second tenant means implementing two interfaces and calling `tenant.Register()`.

**Tenant-configurable:** API URL, field schema, column aliases, output format, file extension.

**Hardcoded per tenant:** Validation logic — statutory rules belong in versioned Go code, not in a config file.

```go
// Add a new tenant by implementing two interfaces:

type Validator interface {
    ValidateSchema(s *Submission) []ValidationItem
    ValidateLogic(s *Submission) (errors, warnings []ValidationItem)
}

type Formatter interface {
    Format(s *Submission) ([]byte, error)
    ContentType() string
    FileExtension() string
}

// Register in init():
func init() {
    tenant.Register(&tenant.Config{
        ID:          "my-survey",
        Name:        "My Statistical Survey",
        BaseURL:     "https://api.example.ie/survey/v1",
        FieldSchema: myFields,
        Validator:   &MySurveyValidator{},
        Formatter:   &MySurveyFormatter{},
    })
}
```

---

## Install

```bash
go get github.com/CathalByrneGit/corncrake-sdk
go get github.com/CathalByrneGit/corncrake-sdk/tenants/cso  # registers CSO EHECS tenant
```

---

## Quick start

```go
import (
    corncrake "github.com/CathalByrneGit/corncrake-sdk"
    _         "github.com/CathalByrneGit/corncrake-sdk/tenants/cso"
)

// 1. Auto-map CSV headers to EHECS fields (Jaro-Winkler)
plan, err := corncrake.AutoMap(csvReader, "cso-ehecs")

// 2. Override low-confidence matches
corncrake.ApplyOverrides(plan, map[string]string{
    "GrossEarnings": "total_gross_pay",
    "PPSN":          "pps_number",
})

// 3. Read rows into a Submission
sub, err := corncrake.ReadSubmission(csvReader, plan,
    tenant.SubmissionMeta{},
    "CSO123456", 2026, 1, "ORIGINAL",
)

// 4. Validate
result, err := corncrake.Validate(sub)
if !result.OK() { /* handle errors */ }

// 5a. Submit to the API
c, _ := corncrake.NewClient("cso-ehecs", "MyPayroll", "1.0")
res, err := c.Submit(ctx, sub, token)

// 5b. Or export XML for manual upload / archiving
xmlBytes, err := corncrake.Format(sub)

// 5c. Retrieve a previous submission
result, err := c.GetSubmission(ctx, "CSO123456", 2026, 1, "RUN-001", submissionID, token)
xmlBytes, _ = corncrake.Format(result.Submission)
```

---

## Packages

```
corncrake-sdk/
├── corncrake.go        Top-level facade — single import for common usage
├── tenant/             Tenant interfaces + registry
├── tenants/cso/        CSO EHECS v5 — validator, XML formatter, field schema
├── mapper/             CSV reader + Jaro-Winkler column matching
├── validator/          Delegates to tenant.Validator
├── formatter/          Delegates to tenant.Formatter
└── client/             REST client — Revenue-style URL pattern, Bearer JWT
```

---

## Validation rules (CSO EHECS tenant)

Source: *CSO Notes for Payroll Software Providers on EHECS Requirements v4.0*

**Schema (blocking):**

| Field | Rule |
|-------|------|
| `PPSN` | 7 digits + 1–2 uppercase letters |
| `occupationCode` | 1–9 (CSO SOC-2010) |
| `employmentType` | `FULL_TIME` \| `PART_TIME` \| `TRAINEE` \| `APPRENTICE` \| `OTHER` |

**Logic (blocking):**

| Check | Rule |
|-------|------|
| Overtime | `overtimePay > 0` requires `overtimeHours > 0` |
| Earnings | `grossEarnings >= overtimePay` |
| Hours cap | `basicHours` ≤ 2,184 per quarter |

**Warnings (advisory):** Zero earnings · Zero PRSI for full-time employees.

---

## Client options

```go
// PIT (testing) environment
c, _ := corncrake.NewClient("cso-ehecs", "MyPayroll", "1.0",
    client.WithBaseURL("https://api-pit.cso.ie/corncrake/v1"),
)

// Custom HTTP client
c, _ := corncrake.NewClient("cso-ehecs", "MyPayroll", "1.0",
    client.WithHTTPClient(&http.Client{Timeout: 60 * time.Second}),
)
```

---

## Cryptography note

No cryptographic operations in the SDK. Authentication is handled by the Bearer JWT passed to client methods, verified server-side by the Corncrake API.

---

## Testing

```bash
go test ./...           # 12 tests
go test -race ./...     # with race detector
```

---

## Ecosystem

| Repo | Description |
|------|-------------|
| [`corncrake`](https://github.com/CathalByrneGit/corncrake) | REST API server |
| [`corncrake-sdk`](https://github.com/CathalByrneGit/corncrake-sdk) | This library |
| [`corncrake-cli`](https://github.com/CathalByrneGit/corncrake-cli) | CLI tool |

---

## Licence

MIT — Independent open-source project, not affiliated with the CSO.
