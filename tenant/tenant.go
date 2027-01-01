// Package tenant defines what a reporting scheme ("tenant") is, and holds the
// registry of schemes. The mapper, validator, formatter, client, command line
// and API all work from a registered Config, so a scheme is described once.
package tenant

import (
	"fmt"
	"net/url"
	"sort"
	"sync"
)

const (
	Original = "ORIGINAL"
	Amended  = "AMENDED"
)

// Config describes one reporting scheme. Treat it as read-only once registered.
type Config struct {
	// ID is used in URLs, tokens and mapping files. It is the same everywhere.
	ID      string
	Name    string
	Version string // version of the published format or rules this targets

	// PeriodKind is the reporting period the scheme uses.
	PeriodKind PeriodKind

	// Fields are the columns read from a source file.
	Fields []FieldDef

	// NullTokens are cell values that mean "blank" in this scheme's templates.
	NullTokens []string

	// CheckRecords applies the scheme's rules to source rows. Required fields,
	// allowed values and unreadable cells are checked generically before it.
	CheckRecords func(s *Submission) (errors, warnings []Issue)

	// Prepare turns source rows into what is actually reported, and returns a
	// new Submission. Schemes that report totals compute them here and drop the
	// rows, so personal data never leaves the machine. Nil means the rows
	// themselves are reported.
	Prepare func(s *Submission) (*Submission, []Issue, error)

	// Totals and Info list the keys a prepared return may carry. Unknown keys
	// are rejected.
	Totals []string
	Info   []InfoDef

	// CheckReturn applies the scheme's rules to a prepared return. The client
	// and the API both run it.
	CheckReturn func(s *Submission) (errors, warnings []Issue)

	// Format writes a prepared return in the agency's own file format.
	Format        func(s *Submission) ([]byte, error)
	ContentType   string
	FileExtension string

	// Lookups are named reference lists served by the API.
	Lookups map[string]func(q url.Values) any
}

// ReportsTotals is true when the scheme reports totals and no individual rows.
func (c *Config) ReportsTotals() bool { return c.Prepare != nil }

// Field returns the definition of a field, or nil.
func (c *Config) Field(id string) *FieldDef {
	for i := range c.Fields {
		if c.Fields[i].ID == id {
			return &c.Fields[i]
		}
	}
	return nil
}

// FieldType says how a cell is read.
type FieldType int

const (
	Text FieldType = iota
	Number
	Date // stored as YYYY-MM-DD
)

// FieldDef describes one column of source data.
type FieldDef struct {
	ID       string
	Label    string
	Type     FieldType
	Required bool

	// Aliases are other names for the column, best first.
	Aliases []string

	// Values, if set, are the only accepted values. Synonyms maps other
	// spellings onto them. Both are compared in upper case with spaces and
	// hyphens as underscores.
	Values   []string
	Synonyms map[string]string
}

// InfoDef describes one piece of return-level text, such as a company name.
type InfoDef struct{ ID, Label string }

// Submission is one return, before or after Prepare. Its JSON form is the
// request body the API accepts.
type Submission struct {
	TenantID      string             `json:"tenantId"`
	HoldingNumber string             `json:"holdingNumber"`
	Period        Period             `json:"period"`
	ReturnType    string             `json:"returnType"`
	Amends        string             `json:"amends,omitempty"` // submission ID this return corrects
	Records       []Record           `json:"records,omitempty"`
	Totals        map[string]float64 `json:"totals,omitempty"`
	Info          map[string]string  `json:"info,omitempty"`
	Comments      string             `json:"comments,omitempty"`

	// The fields below travel in the URL, not the body.
	SubmissionID string `json:"-"`
	RunReference string `json:"-"`
	SoftwareUsed string `json:"-"`
	SoftwareVer  string `json:"-"`

	// ReadIssues are cells the mapper could not read. They block submission.
	ReadIssues []Issue `json:"-"`
}

// Issue is one error or warning.
type Issue struct {
	Code    string `json:"code"`
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
}

// ValidationResult groups the outcome of validation.
type ValidationResult struct {
	SchemaErrors []Issue
	LogicErrors  []Issue
	Warnings     []Issue
}

// OK is true if nothing blocks the return.
func (r ValidationResult) OK() bool { return len(r.SchemaErrors) == 0 && len(r.LogicErrors) == 0 }

// Errors returns every blocking error.
func (r ValidationResult) Errors() []Issue {
	return append(append([]Issue{}, r.SchemaErrors...), r.LogicErrors...)
}

// ── Registry ──────────────────────────────────────────────────────────────────

var (
	mu       sync.RWMutex
	registry = map[string]*Config{}
)

// Register adds a scheme. Call it from init() in the tenant's package.
// It panics on a duplicate or incomplete Config, which is a programming error.
func Register(cfg *Config) {
	mu.Lock()
	defer mu.Unlock()
	if cfg.ID == "" || cfg.PeriodKind == "" || cfg.Format == nil {
		panic("tenant: ID, PeriodKind and Format are required")
	}
	if registry[cfg.ID] != nil {
		panic("tenant: duplicate ID " + cfg.ID)
	}
	registry[cfg.ID] = cfg
}

// Get returns a scheme by ID, or nil.
func Get(id string) *Config {
	mu.RLock()
	defer mu.RUnlock()
	return registry[id]
}

// Find is Get with an error that lists the valid IDs.
func Find(id string) (*Config, error) {
	if c := Get(id); c != nil {
		return c, nil
	}
	return nil, fmt.Errorf("unknown tenant %q (available: %v)", id, List())
}

// List returns the registered IDs in order.
func List() []string {
	mu.RLock()
	defer mu.RUnlock()
	ids := make([]string, 0, len(registry))
	for id := range registry {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
