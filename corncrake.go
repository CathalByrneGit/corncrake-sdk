// Package corncrake maps, checks, formats and submits statutory returns.
//
//	import (
//	    corncrake "github.com/CathalByrneGit/corncrake-sdk"
//	    _ "github.com/CathalByrneGit/corncrake-sdk/tenants/all"
//	)
//
//	plan, err := corncrake.AutoMap(file, "cso-ehecs")       // headings → fields
//	src, err := corncrake.ReadSubmission(file, plan, target) // rows
//	ret, result, err := corncrake.Prepare(src)               // check, add up, check again
//	out, err := corncrake.Format(ret)                        // agency file, or:
//	c, err := corncrake.NewClient("cso-ehecs", "MyPayroll", "1.0", client.WithBaseURL(url))
//	receipt, err := c.Submit(ctx, ret, token)
package corncrake

import (
	"io"

	"github.com/CathalByrneGit/corncrake-sdk/client"
	"github.com/CathalByrneGit/corncrake-sdk/formatter"
	"github.com/CathalByrneGit/corncrake-sdk/mapper"
	"github.com/CathalByrneGit/corncrake-sdk/tenant"
	"github.com/CathalByrneGit/corncrake-sdk/validator"
)

// AutoMap proposes a mapping from a file's headings. The file may be CSV, TSV or .xlsx.
func AutoMap(r io.Reader, tenantID string) (*mapper.MappingPlan, error) {
	return mapper.AutoMap(r, tenantID)
}

// ApplyOverrides sets explicit field → column choices.
func ApplyOverrides(p *mapper.MappingPlan, overrides map[string]string) error {
	return mapper.ApplyOverrides(p, overrides)
}

// ReadSubmission reads the file's rows using a mapping.
func ReadSubmission(r io.Reader, p *mapper.MappingPlan, t mapper.Target) (*tenant.Submission, error) {
	return mapper.ReadSubmission(r, p, t)
}

// Prepare checks the rows and turns them into the return to be filed.
func Prepare(s *tenant.Submission) (*tenant.Submission, tenant.ValidationResult, error) {
	return validator.Prepare(s)
}

// Validate checks a prepared return.
func Validate(s *tenant.Submission) (tenant.ValidationResult, error) { return validator.Return(s) }

// Format writes a prepared return in the agency's file format.
func Format(s *tenant.Submission) ([]byte, error) { return formatter.Format(s) }

// NewClient creates a client for a Corncrake server.
func NewClient(tenantID, softwareUsed, softwareVersion string, opts ...client.Option) (*client.Client, error) {
	return client.New(tenantID, softwareUsed, softwareVersion, opts...)
}

// ListTenants returns the registered tenant IDs.
func ListTenants() []string { return tenant.List() }
