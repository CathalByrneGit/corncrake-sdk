// Package validator runs the tenant's validation rules against a Submission
// and returns a structured ValidationResult.
package validator

import (
	"fmt"

	"github.com/CathalByrneGit/corncrake-sdk/tenant"
)

// Validate runs both schema and logic checks for the submission's tenant.
// Returns a ValidationResult — check .OK() before submitting.
func Validate(s *tenant.Submission) (tenant.ValidationResult, error) {
	cfg := tenant.Get(s.TenantID)
	if cfg == nil {
		return tenant.ValidationResult{}, fmt.Errorf("unknown tenant %q", s.TenantID)
	}

	schemaErrs := cfg.Validator.ValidateSchema(s)
	var logicErrs, warnings []tenant.ValidationItem

	// Only run logic checks if schema is clean — cross-field checks
	// on malformed data can produce confusing secondary errors.
	if len(schemaErrs) == 0 {
		logicErrs, warnings = cfg.Validator.ValidateLogic(s)
	}

	return tenant.ValidationResult{
		SchemaErrors: schemaErrs,
		LogicErrors:  logicErrs,
		Warnings:     warnings,
	}, nil
}
