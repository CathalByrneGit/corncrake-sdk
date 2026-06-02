// Package client provides the REST client for submitting to a tenant's API.
//
// The client reads the tenant's BaseURL from the registry but allows the
// caller to override it — enabling use against PIT (staging) environments.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"

	"github.com/CathalByrneGit/corncrake-sdk/tenant"
)

// Client submits EHECS returns to the REST API.
type Client struct {
	tenantID     string
	baseURL      string
	softwareUsed string
	softwareVer  string
	httpClient   *http.Client
}

// Option configures a Client.
type Option func(*Client)

// WithBaseURL overrides the tenant's default API base URL.
// Use this to target PIT environments:
//
//	client.WithBaseURL("https://api-pit.cso.ie/ehecs/v1")
func WithBaseURL(u string) Option {
	return func(c *Client) { c.baseURL = u }
}

// WithHTTPClient replaces the default HTTP client.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) { c.httpClient = hc }
}

// New creates a Client for the given tenant.
// softwareUsed and softwareVersion are required by the API (mirrors Revenue).
func New(tenantID, softwareUsed, softwareVer string, opts ...Option) (*Client, error) {
	cfg := tenant.Get(tenantID)
	if cfg == nil {
		return nil, fmt.Errorf("unknown tenant %q", tenantID)
	}
	c := &Client{
		tenantID:     tenantID,
		baseURL:      cfg.BaseURL,
		softwareUsed: softwareUsed,
		softwareVer:  softwareVer,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
	for _, o := range opts {
		o(c)
	}
	return c, nil
}

// Submit serialises and POSTs a submission to the tenant API.
// token is the Bearer JWT issued to the software provider.
func (c *Client) Submit(ctx context.Context, s *tenant.Submission, token string) (*tenant.SubmitResult, error) {
	cfg := tenant.Get(c.tenantID)
	if cfg == nil {
		return nil, fmt.Errorf("unknown tenant %q", c.tenantID)
	}

	body, err := cfg.Formatter.Format(s)
	if err != nil {
		return nil, fmt.Errorf("formatting submission: %w", err)
	}

	// Generate submission and run IDs (idempotency keys)
	subID := uuid.New().String()
	runRef := fmt.Sprintf("RUN-%d-Q%d-%s", s.TaxYear, s.Quarter, subID[:8])

	endpoint := c.submissionURL(s, runRef, subID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", cfg.Formatter.ContentType())
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("POST %s: %w", endpoint, err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)

	if resp.StatusCode == http.StatusCreated {
		var envelope struct {
			Data struct {
				SubmissionID  string                  `json:"submissionId"`
				RunReference  string                  `json:"runReference"`
				Status        string                  `json:"status"`
				EmployeeCount int                     `json:"employeeCount"`
				Warnings      []tenant.ValidationItem `json:"warnings"`
			} `json:"data"`
		}
		if err := json.Unmarshal(respBody, &envelope); err != nil {
			return nil, fmt.Errorf("decoding response: %w", err)
		}
		return &tenant.SubmitResult{
			SubmissionID:  envelope.Data.SubmissionID,
			RunReference:  envelope.Data.RunReference,
			Status:        envelope.Data.Status,
			EmployeeCount: envelope.Data.EmployeeCount,
			Warnings:      envelope.Data.Warnings,
		}, nil
	}

	// Parse error body
	var errEnv struct {
		Errors []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	_ = json.Unmarshal(respBody, &errEnv)
	if len(errEnv.Errors) > 0 {
		return nil, fmt.Errorf("API error %d: [%s] %s",
			resp.StatusCode, errEnv.Errors[0].Code, errEnv.Errors[0].Message)
	}
	return nil, fmt.Errorf("API returned status %d: %s", resp.StatusCode, string(respBody))
}

// GetSubmission fetches a full submission record from the API and reconstructs
// a tenant.Submission so it can be formatted to XML or inspected.
//
// Path: GET /submissions/{holdingNumber}/{taxYear}/{quarter}/{runRef}/{subId}
func (c *Client) GetSubmission(ctx context.Context,
	holdingNumber string, taxYear, quarter int,
	runReference, submissionID, token string,
) (*tenant.GetResult, error) {
	q := url.Values{}
	q.Set("softwareUsed", c.softwareUsed)
	q.Set("softwareVersion", c.softwareVer)
	endpoint := fmt.Sprintf("%s/submissions/%s/%d/%d/%s/%s?%s",
		c.baseURL,
		url.PathEscape(holdingNumber),
		taxYear, quarter,
		url.PathEscape(runReference),
		url.PathEscape(submissionID),
		q.Encode(),
	)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", endpoint, err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusOK {
		var errEnv struct {
			Errors []struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"errors"`
		}
		_ = json.Unmarshal(respBody, &errEnv)
		if len(errEnv.Errors) > 0 {
			return nil, fmt.Errorf("API error %d: [%s] %s",
				resp.StatusCode, errEnv.Errors[0].Code, errEnv.Errors[0].Message)
		}
		return nil, fmt.Errorf("API returned status %d", resp.StatusCode)
	}

	// Inline struct matching the API's SubmissionRecord JSON shape
	var envelope struct {
		Data struct {
			SubmissionID    string                  `json:"submissionId"`
			RunReference    string                  `json:"runReference"`
			HoldingNumber   string                  `json:"holdingNumber"`
			TaxYear         int                     `json:"taxYear"`
			Quarter         int                     `json:"quarter"`
			ReturnType      string                  `json:"returnType"`
			Status          string                  `json:"status"`
			ReceivedAt      string                  `json:"receivedAt"`
			SoftwareUsed    string                  `json:"softwareUsed"`
			SoftwareVersion string                  `json:"softwareVersion"`
			EmployeeCount   int                     `json:"employeeCount"`
			Warnings        []tenant.ValidationItem `json:"warnings"`
			Employees       []struct {
				PPSN           string  `json:"ppsn"`
				EmploymentID   string  `json:"employmentId"`
				OccupationCode int     `json:"occupationCode"`
				EmploymentType string  `json:"employmentType"`
				GrossEarnings  float64 `json:"grossEarnings"`
				BasicPay       float64 `json:"basicPay"`
				OvertimePay    float64 `json:"overtimePay"`
				BasicHours     float64 `json:"basicHours"`
				OvertimeHours  float64 `json:"overtimeHours"`
				EmployerPRSI   float64 `json:"employerPRSI"`
				Bonuses        float64 `json:"bonuses"`
				Allowances     float64 `json:"allowances"`
				ShiftPremiums  float64 `json:"shiftPremiums"`
				OtherSubsidies float64 `json:"otherSubsidies"`
			} `json:"employees"`
		} `json:"data"`
	}
	if err := json.Unmarshal(respBody, &envelope); err != nil {
		return nil, fmt.Errorf("decoding response: %w", err)
	}
	d := envelope.Data

	// Reconstruct Submission for formatting
	sub := &tenant.Submission{
		TenantID:      c.tenantID,
		HoldingNumber: d.HoldingNumber,
		TaxYear:       d.TaxYear,
		Quarter:       d.Quarter,
		ReturnType:    d.ReturnType,
	}
	for _, e := range d.Employees {
		sub.Employees = append(sub.Employees, tenant.EmployeeRecord{
			PPSN:           e.PPSN,
			EmploymentID:   e.EmploymentID,
			OccupationCode: e.OccupationCode,
			EmploymentType: e.EmploymentType,
			GrossEarnings:  e.GrossEarnings,
			BasicPay:       e.BasicPay,
			OvertimePay:    e.OvertimePay,
			BasicHours:     e.BasicHours,
			OvertimeHours:  e.OvertimeHours,
			EmployerPRSI:   e.EmployerPRSI,
			Bonuses:        e.Bonuses,
			Allowances:     e.Allowances,
			ShiftPremiums:  e.ShiftPremiums,
			OtherSubsidies: e.OtherSubsidies,
		})
	}

	return &tenant.GetResult{
		SubmissionID:    d.SubmissionID,
		RunReference:    d.RunReference,
		HoldingNumber:   d.HoldingNumber,
		TaxYear:         d.TaxYear,
		Quarter:         d.Quarter,
		ReturnType:      d.ReturnType,
		Status:          d.Status,
		ReceivedAt:      d.ReceivedAt,
		SoftwareUsed:    d.SoftwareUsed,
		SoftwareVersion: d.SoftwareVersion,
		EmployeeCount:   d.EmployeeCount,
		Warnings:        d.Warnings,
		Submission:      sub,
	}, nil
}

// CheckStatus retrieves the current status of a submitted record.
func (c *Client) CheckStatus(ctx context.Context, submissionID, token string) (*tenant.StatusResult, error) {
	u := c.baseURL + "/submissions/status/" + url.PathEscape(submissionID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API returned status %d", resp.StatusCode)
	}

	var envelope struct {
		Data struct {
			SubmissionID  string `json:"submissionId"`
			Status        string `json:"status"`
			EmployeeCount int    `json:"employeeCount"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		return nil, fmt.Errorf("decoding status response: %w", err)
	}
	return &tenant.StatusResult{
		SubmissionID:  envelope.Data.SubmissionID,
		Status:        envelope.Data.Status,
		EmployeeCount: envelope.Data.EmployeeCount,
	}, nil
}

// submissionURL builds the path following the Revenue-style URL pattern:
// /submissions/{holdingNumber}/{taxYear}/{quarter}/{runRef}/{subId}
func (c *Client) submissionURL(s *tenant.Submission, runRef, subID string) string {
	q := url.Values{}
	q.Set("softwareUsed", c.softwareUsed)
	q.Set("softwareVersion", c.softwareVer)
	return fmt.Sprintf("%s/submissions/%s/%d/%d/%s/%s?%s",
		c.baseURL,
		url.PathEscape(s.HoldingNumber),
		s.TaxYear,
		s.Quarter,
		url.PathEscape(runRef),
		url.PathEscape(subID),
		q.Encode(),
	)
}
