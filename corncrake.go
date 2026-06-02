// Package corncrake is the top-level entry point for the Corncrake SDK.
//
// It re-exports the most commonly used types and functions so that
// library users only need one import in simple cases:
//
//	import "github.com/CathalByrneGit/corncrake-sdk"
//	import _ "github.com/CathalByrneGit/corncrake-sdk/tenants/cso" // register CSO tenant
//
// # Typical workflow
//
//	// 1. Auto-map columns from a CSV file
//	plan, err := ehecs.AutoMap(csvReader, "cso-ehecs")
//
//	// 2. (Optional) override specific mappings
//	ehecs.ApplyOverrides(plan, map[string]string{
//	    "GrossEarnings": "total_gross_pay",
//	})
//
//	// 3. Read the full submission
//	sub, err := ehecs.ReadSubmission(csvReader, plan, meta,
//	    "CSO123456", 2026, 1, "ORIGINAL")
//
//	// 4. Validate
//	result, err := ehecs.Validate(sub)
//	if !result.OK() { /* handle errors */ }
//
//	// 5a. Submit via API
//	c, _ := ehecs.NewClient("cso-ehecs", "MyPayroll", "1.0")
//	res, err := c.Submit(ctx, sub, token)
//
//	// 5b. Or export to XML
//	xml, err := ehecs.Format(sub)
package ehecs

import (
	"io"

	"github.com/CathalByrneGit/corncrake-sdk/client"
	"github.com/CathalByrneGit/corncrake-sdk/formatter"
	"github.com/CathalByrneGit/corncrake-sdk/mapper"
	"github.com/CathalByrneGit/corncrake-sdk/tenant"
	"github.com/CathalByrneGit/corncrake-sdk/validator"
)

// ── Mapper ────────────────────────────────────────────────────────────────────

// AutoMap reads the header row of a CSV and auto-assigns columns to fields.
func AutoMap(r io.Reader, tenantID string) (*mapper.MappingPlan, error) {
	return mapper.AutoMap(r, tenantID)
}

// ApplyOverrides merges explicit column→field overrides into a mapping plan.
func ApplyOverrides(plan *mapper.MappingPlan, overrides map[string]string) {
	mapper.ApplyOverrides(plan, overrides)
}

// ReadSubmission reads data rows and applies the mapping plan to produce a Submission.
func ReadSubmission(r io.Reader, plan *mapper.MappingPlan, meta tenant.SubmissionMeta,
	holdingNumber string, taxYear, quarter int, returnType string) (*tenant.Submission, error) {
	return mapper.ReadSubmission(r, plan, meta, holdingNumber, taxYear, quarter, returnType)
}

// ── Validator ─────────────────────────────────────────────────────────────────

// Validate runs schema and logic checks for the submission's tenant.
func Validate(s *tenant.Submission) (tenant.ValidationResult, error) {
	return validator.Validate(s)
}

// ── Formatter ─────────────────────────────────────────────────────────────────

// Format serialises a submission to the tenant's wire format.
func Format(s *tenant.Submission) ([]byte, error) {
	return formatter.Format(s)
}

// ── Client ────────────────────────────────────────────────────────────────────

// NewClient creates a REST client for the given tenant.
func NewClient(tenantID, softwareUsed, softwareVer string, opts ...client.Option) (*client.Client, error) {
	return client.New(tenantID, softwareUsed, softwareVer, opts...)
}

// ── Tenant registry passthrough ───────────────────────────────────────────────

// ListTenants returns the IDs of all registered tenants.
func ListTenants() []string {
	return tenant.List()
}
