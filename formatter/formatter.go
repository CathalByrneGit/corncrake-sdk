// Package formatter serialises a Submission to the tenant's wire format.
package formatter

import (
	"fmt"

	"github.com/CathalByrneGit/corncrake-sdk/tenant"
)

// Format serialises the submission using the tenant's Formatter.
func Format(s *tenant.Submission) ([]byte, error) {
	cfg := tenant.Get(s.TenantID)
	if cfg == nil {
		return nil, fmt.Errorf("unknown tenant %q", s.TenantID)
	}
	return cfg.Formatter.Format(s)
}

// ContentType returns the MIME type for the tenant's output format.
func ContentType(tenantID string) string {
	cfg := tenant.Get(tenantID)
	if cfg == nil {
		return "application/octet-stream"
	}
	return cfg.Formatter.ContentType()
}

// FileExtension returns the file extension for the tenant's output format.
func FileExtension(tenantID string) string {
	cfg := tenant.Get(tenantID)
	if cfg == nil {
		return "bin"
	}
	return cfg.Formatter.FileExtension()
}
