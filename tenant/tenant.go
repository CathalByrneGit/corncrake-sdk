// Package tenant defines the core interfaces that make the SDK tenant-agnostic.
//
// A Tenant is a configuration bundle describing one statistical reporting
// scheme — e.g. CSO EHECS, Eurostat LCI, Revenue ERR. Any organisation that
// implements these three interfaces can use the full SDK toolchain (mapper,
// validator, formatter, REST client) against their own scheme without
// modifying SDK core code.
//
// # Design principle
//
// Tenant-configurable: API URL, auth scheme, field schema, output namespace.
// Hardcoded per tenant: Validation logic — those rules are statutory and belong
// in versioned Go code, not in a config file someone can misconfigure.
package tenant

import "context"

// ── Core interfaces ────────────────────────────────────────────────────────────

// Validator performs schema and business-logic validation on a submission.
// Implementations carry the statutory rules for their specific scheme.
type Validator interface {
	// ValidateSchema checks field types, formats, and required fields.
	// Returns errors that should produce HTTP 400.
	ValidateSchema(s *Submission) []ValidationItem

	// ValidateLogic checks cross-field consistency rules.
	// Returns errors (blocking) and warnings (advisory).
	ValidateLogic(s *Submission) (errors, warnings []ValidationItem)
}

// Formatter serialises a submission to the wire format required by the tenant.
// For EHECS this produces XML; a different tenant might produce JSON or CSV.
type Formatter interface {
	// Format serialises the submission to bytes.
	Format(s *Submission) ([]byte, error)

	// ContentType returns the MIME type of the formatted output.
	ContentType() string

	// FileExtension returns the preferred file extension (e.g. "xml", "json").
	FileExtension() string
}

// Transport sends a serialised submission to the tenant's API endpoint.
// Decoupling transport from formatting means tests can use a no-op transport.
type Transport interface {
	// Submit sends the submission and returns the server's response body.
	Submit(ctx context.Context, s *Submission, token string) (*SubmitResult, error)

	// CheckStatus retrieves the current status of a previously submitted record.
	CheckStatus(ctx context.Context, submissionID string, token string) (*StatusResult, error)
}

// ── Tenant config ──────────────────────────────────────────────────────────────

// Config is the static description of a reporting scheme.
// It is registered once at startup and treated as immutable.
type Config struct {
	// ID is a stable machine-readable identifier, e.g. "cso-ehecs".
	ID string

	// Name is the human-readable display name.
	Name string

	// Version is the schema version this config targets, e.g. "v5".
	Version string

	// BaseURL is the API root, e.g. "https://api.cso.ie/ehecs/v1".
	// May be overridden per-client for PIT/staging environments.
	BaseURL string

	// FieldSchema describes the expected columns in an input file.
	// Used by the mapper to perform fuzzy auto-matching.
	FieldSchema []FieldDef

	// Validator carries the statutory validation rules for this scheme.
	Validator Validator

	// Formatter serialises submissions to the scheme's wire format.
	Formatter Formatter
}

// FieldDef describes one expected field in the input file.
type FieldDef struct {
	// ID is the canonical EHECS/scheme field name, e.g. "GrossEarnings".
	ID string

	// Label is the human-readable name shown in UI and CLI output.
	Label string

	// Required flags fields that must be present for a valid submission.
	Required bool

	// Numeric flags fields that should be coerced to float64 after mapping.
	Numeric bool

	// Aliases are alternative column header names that should auto-match.
	// Jaro-Winkler fuzzy matching supplements these exact aliases.
	Aliases []string
}

// ── Submission model ───────────────────────────────────────────────────────────

// Submission is the tenant-agnostic in-memory representation of one quarterly
// return. Concrete tenants work with this type; the formatter converts it to
// the wire format.
type Submission struct {
	// TenantID ties this submission to a registered tenant config.
	TenantID string

	// HoldingNumber / EntityID is the enterprise's identifier with the
	// receiving agency (e.g. CSO holding number, Revenue employer reg).
	HoldingNumber string

	// Period identifies the reporting period.
	TaxYear int
	Quarter int // 1–4; use 0 for tenants with non-quarterly periods

	// ReturnType distinguishes original from amended returns.
	ReturnType string // "ORIGINAL" | "AMENDED"

	// Employees is the list of employee payroll records.
	Employees []EmployeeRecord

	// Meta carries optional submission-level metadata.
	Meta SubmissionMeta
}

// EmployeeRecord holds payroll data for one employee. Fields use canonical
// EHECS names; tenants that use different names map to these at read time.
type EmployeeRecord struct {
	PPSN           string
	EmploymentID   string
	OccupationCode int
	EmploymentType string
	GrossEarnings  float64
	BasicPay       float64
	OvertimePay    float64
	BasicHours     float64
	OvertimeHours  float64
	EmployerPRSI   float64
	Bonuses        float64
	Allowances     float64
	ShiftPremiums  float64
	OtherSubsidies float64
}

// SubmissionMeta carries optional envelope-level fields.
type SubmissionMeta struct {
	ContactEmail string
	ContactPhone string
	Comments     string
	SoftwareUsed string
	SoftwareVer  string
}

// ── Validation result types ────────────────────────────────────────────────────

// ValidationItem is a single error or warning.
type ValidationItem struct {
	Code    string
	Field   string
	Message string
}

// ValidationResult groups schema errors, logic errors, and warnings.
type ValidationResult struct {
	SchemaErrors []ValidationItem
	LogicErrors  []ValidationItem
	Warnings     []ValidationItem
}

// OK returns true if there are no blocking errors.
func (r ValidationResult) OK() bool {
	return len(r.SchemaErrors) == 0 && len(r.LogicErrors) == 0
}

// ── Submit / status result types ──────────────────────────────────────────────

// SubmitResult is the parsed response from a successful submission.
type SubmitResult struct {
	SubmissionID  string
	RunReference  string
	Status        string
	EmployeeCount int
	Warnings      []ValidationItem
}

// StatusResult is the parsed response from a status check.
type StatusResult struct {
	SubmissionID  string
	Status        string
	EmployeeCount int
}

// GetResult is the full submission record returned by GetSubmission.
// It carries enough information to reconstruct and re-format the original return.
type GetResult struct {
	SubmissionID    string
	RunReference    string
	HoldingNumber   string
	TaxYear         int
	Quarter         int
	ReturnType      string
	Status          string
	ReceivedAt      string
	SoftwareUsed    string
	SoftwareVersion string
	EmployeeCount   int
	Warnings        []ValidationItem
	// Submission is the reconstructed payload, ready to pass to Format().
	Submission *Submission
}

// ── Registry ──────────────────────────────────────────────────────────────────

var registry = map[string]*Config{}

// Register makes a tenant config available by ID.
// Call from init() in each tenant package.
func Register(cfg *Config) {
	registry[cfg.ID] = cfg
}

// Get retrieves a registered tenant config by ID.
// Returns nil if the tenant is not registered.
func Get(id string) *Config {
	return registry[id]
}

// List returns the IDs of all registered tenants.
func List() []string {
	ids := make([]string, 0, len(registry))
	for id := range registry {
		ids = append(ids, id)
	}
	return ids
}
