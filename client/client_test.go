package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/CathalByrneGit/corncrake-sdk/client"
	"github.com/CathalByrneGit/corncrake-sdk/tenant"
	"github.com/CathalByrneGit/corncrake-sdk/tenants/gpg"
)

func valid() *tenant.Submission {
	return &tenant.Submission{TenantID: gpg.ID, HoldingNumber: "1234567T", Period: tenant.Year(2026), ReturnType: tenant.Original,
		Totals: map[string]float64{"Employees": 60, "EmployeesMale": 30, "EmployeesFemale": 30, "MeanHourlyGap": 4}, Info: map[string]string{"SnapshotDate": "2026-06-15"}}
}

func TestSubmit(t *testing.T) {
	var path, body, auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		path, body, auth = r.URL.Path, string(b), r.Header.Get("Authorization")
		w.WriteHeader(201)
		io.WriteString(w, `{"status":201,"data":{"submissionId":"S","status":"RECEIVED","receivedAt":"2026-07-01T00:00:00Z","itemCount":3}}`)
	}))
	defer srv.Close()
	c, err := client.New(gpg.ID, "test", "1", client.WithBaseURL(srv.URL+"/corncrake/v1/"))
	if err != nil {
		t.Fatal(err)
	}
	s := valid()
	rec, err := c.Submit(context.Background(), s, "tok")
	if err != nil || rec.ItemCount != 3 {
		t.Fatal(rec, err)
	}
	if path != "/corncrake/v1/ie-gender-pay-gap/submissions/1234567T/2026/"+s.RunReference+"/"+s.SubmissionID || auth != "Bearer tok" {
		t.Errorf("%s %s", path, auth)
	}
	if !json.Valid([]byte(body)) || strings.Contains(body, "records") {
		t.Errorf("body: %s", body)
	}

	// A return that still holds rows never leaves the machine.
	path = ""
	s = valid()
	s.Records = []tenant.Record{tenant.NewRecord(map[string]any{"EmployeeRef": "1"})}
	if _, err := c.Submit(context.Background(), s, "tok"); err == nil || path != "" {
		t.Errorf("rows were sent: %v", err)
	}
}

func TestRefusals(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(409)
		io.WriteString(w, `{"status":409,"errors":[{"code":"SUBMISSION_ID_REUSED","message":"no"}]}`)
	}))
	defer srv.Close()
	c, _ := client.New(gpg.ID, "test", "1", client.WithBaseURL(srv.URL))
	_, err := c.Submit(context.Background(), valid(), "t")
	var e *client.Error
	if !errors.As(err, &e) || e.Status != 409 || e.Issues[0].Code != "SUBMISSION_ID_REUSED" {
		t.Errorf("%v", err)
	}
}

func TestAddress(t *testing.T) {
	for _, u := range []string{"", "http://returns.example.ie", "returns.example.ie", "ftp://x"} {
		if _, err := client.New(gpg.ID, "a", "1", client.WithBaseURL(u)); err == nil {
			t.Errorf("%q should be refused", u)
		}
	}
}
