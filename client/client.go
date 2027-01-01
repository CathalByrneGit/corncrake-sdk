// Package client sends prepared returns to a Corncrake API and reads them back.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/CathalByrneGit/corncrake-sdk/internal/id"
	"github.com/CathalByrneGit/corncrake-sdk/tenant"
	"github.com/CathalByrneGit/corncrake-sdk/validator"
)

// Client talks to one tenant on one Corncrake server.
type Client struct {
	tenantID, baseURL, software, version string
	http                                 *http.Client
}

// Option configures a Client.
type Option func(*Client)

// WithBaseURL sets the server address, such as https://returns.example.ie/corncrake/v1.
// It is required: Corncrake has no public server, and CSO and Revenue do not run one.
func WithBaseURL(u string) Option { return func(c *Client) { c.baseURL = strings.TrimRight(u, "/") } }

// WithHTTPClient replaces the default HTTP client.
func WithHTTPClient(h *http.Client) Option { return func(c *Client) { c.http = h } }

// New creates a client. Software name and version are sent with each request.
func New(tenantID, softwareUsed, softwareVersion string, opts ...Option) (*Client, error) {
	if _, err := tenant.Find(tenantID); err != nil {
		return nil, err
	}
	c := &Client{tenantID: tenantID, software: softwareUsed, version: softwareVersion, http: &http.Client{Timeout: 30 * time.Second}}
	for _, o := range opts {
		o(c)
	}
	u, err := url.Parse(c.baseURL)
	if err != nil || u.Host == "" {
		return nil, errors.New("no API address: give the address of the Corncrake server you use")
	}
	// The token and the return must not cross a network in the clear.
	switch host := u.Hostname(); {
	case u.Scheme == "https":
	case u.Scheme == "http" && (host == "localhost" || host == "127.0.0.1" || host == "::1"):
	default:
		return nil, fmt.Errorf("the API address must start with https:// (got %q)", c.baseURL)
	}
	return c, nil
}

// Error is a refusal from the API.
type Error struct {
	Status int
	Issues []tenant.Issue
}

func (e *Error) Error() string {
	parts := make([]string, len(e.Issues))
	for i, x := range e.Issues {
		parts[i] = fmt.Sprintf("[%s] %s", x.Code, x.Message)
	}
	return fmt.Sprintf("API error %d: %s", e.Status, strings.Join(parts, "; "))
}

// Receipt is the API's answer to a submission.
type Receipt struct {
	SubmissionID string         `json:"submissionId"`
	RunReference string         `json:"runReference"`
	Status       string         `json:"status"`
	ReceivedAt   time.Time      `json:"receivedAt"`
	ItemCount    int            `json:"itemCount"`
	Duplicate    bool           `json:"duplicate"` // true if this exact return had already been received
	Warnings     []tenant.Issue `json:"warnings"`
}

// Record is a stored return.
type Record struct {
	Receipt
	TenantID        string             `json:"tenantId"`
	HoldingNumber   string             `json:"holdingNumber"`
	Period          tenant.Period      `json:"period"`
	ReturnType      string             `json:"returnType"`
	Amends          string             `json:"amends"`
	SoftwareUsed    string             `json:"softwareUsed"`
	SoftwareVersion string             `json:"softwareVersion"`
	Submission      *tenant.Submission `json:"body"`
}

// AssignIDs fills in a submission ID and run reference if they are blank. The
// submission ID makes a retry safe: keep it and send the same return again.
func AssignIDs(s *tenant.Submission) {
	if s.SubmissionID == "" {
		s.SubmissionID = id.UUID()
	}
	if s.RunReference == "" {
		s.RunReference = "RUN-" + s.Period.String() + "-" + s.SubmissionID[:min(8, len(s.SubmissionID))]
	}
}

// Submit sends a prepared return (see validator.Prepare). It assigns IDs if
// needed and refuses a return that does not pass validation.
func (c *Client) Submit(ctx context.Context, s *tenant.Submission, token string) (*Receipt, error) {
	if s.TenantID != c.tenantID {
		return nil, fmt.Errorf("this return is for %s, not %s", s.TenantID, c.tenantID)
	}
	res, err := validator.Return(s)
	if err != nil {
		return nil, err
	}
	if !res.OK() {
		e := res.Errors()
		return nil, fmt.Errorf("the return is not valid (%d errors, first: %s)", len(e), e[0].Message)
	}
	AssignIDs(s)
	body, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	var out Receipt
	return &out, c.do(ctx, http.MethodPost, token, body, &out, s.HoldingNumber, s.Period.String(), s.RunReference, s.SubmissionID)
}

// Get fetches one stored return.
func (c *Client) Get(ctx context.Context, holding string, p tenant.Period, run, submissionID, token string) (*Record, error) {
	var out Record
	if err := c.do(ctx, http.MethodGet, token, nil, &out, holding, p.String(), run, submissionID); err != nil {
		return nil, err
	}
	if s := out.Submission; s != nil {
		s.SubmissionID, s.RunReference, s.SoftwareUsed, s.SoftwareVer = out.SubmissionID, out.RunReference, out.SoftwareUsed, out.SoftwareVersion
	}
	return &out, nil
}

// Summary is one entry in a submission's history.
type Summary struct {
	SubmissionID string    `json:"submissionId"`
	RunReference string    `json:"runReference"`
	ReturnType   string    `json:"returnType"`
	Amends       string    `json:"amends"`
	ReceivedAt   time.Time `json:"receivedAt"`
	ItemCount    int       `json:"itemCount"`
	Current      bool      `json:"current"` // nothing later amends it
}

// History lists an original return and everything that amends it, oldest first.
func (c *Client) History(ctx context.Context, holding string, p tenant.Period, run, submissionID, token string) ([]Summary, error) {
	var out []Summary
	err := c.do(ctx, http.MethodGet, token, nil, &out, holding, p.String(), run, submissionID, "history")
	return out, err
}

func (c *Client) do(ctx context.Context, method, token string, body []byte, out any, path ...string) error {
	for i := range path {
		path[i] = url.PathEscape(path[i])
	}
	endpoint := c.baseURL + "/" + c.tenantID + "/submissions/" + strings.Join(path, "/") + "?" +
		url.Values{"softwareUsed": {c.software}, "softwareVersion": {c.version}}.Encode()
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 200<<20))
	if err != nil {
		return fmt.Errorf("reading the API's answer: %w", err)
	}
	var env struct {
		Data   json.RawMessage `json:"data"`
		Errors []tenant.Issue  `json:"errors"`
	}
	jsonErr := json.Unmarshal(b, &env)
	if resp.StatusCode >= 300 {
		if len(env.Errors) == 0 {
			env.Errors = []tenant.Issue{{Code: "HTTP", Message: "the server did not explain why"}}
		}
		return &Error{resp.StatusCode, env.Errors}
	}
	if jsonErr == nil {
		jsonErr = json.Unmarshal(env.Data, out)
	}
	if jsonErr != nil {
		return fmt.Errorf("the API's answer could not be read: %w", jsonErr)
	}
	return nil
}
