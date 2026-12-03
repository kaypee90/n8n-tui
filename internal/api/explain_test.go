package api

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/kaypee90/n8n-tui/internal/config"
)

func TestExplainStatusCodes(t *testing.T) {
	cases := []struct {
		err      error
		summary  string
		hintPart string
	}{
		{&Error{StatusCode: 401, Path: "/workflows"}, "rejected the API key", "Settings → n8n API"},
		{&Error{StatusCode: 403, Path: "/credentials"}, "not allowed", "scopes"},
		{&Error{StatusCode: 404, Path: "/workflows"}, "public API was not found", "root URL"},
		{&Error{StatusCode: 404, Path: "/executions/9"}, "Not found", "refresh"},
		{&Error{StatusCode: 502, Path: "/workflows", Message: "Bad Gateway"}, "server error (502) (Bad Gateway)", "server logs"},
		{fmt.Errorf("GET /workflows: %w", errors.New("request timed out")), "did not respond in time", "timeout"},
		{errors.New("x509: certificate signed by unknown authority"), "not trusted", "insecure_skip_verify"},
	}
	for _, c := range cases {
		p := Explain(c.err)
		assert.Contains(t, p.Summary, c.summary, c.err.Error())
		assert.Contains(t, p.Hint, c.hintPart, c.err.Error())
	}
	assert.Equal(t, Problem{Summary: "weird"}, Explain(errors.New("weird")))
	assert.Equal(t, Problem{}, Explain(nil))
}

func TestExplainRetry(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		summary  string
		hintPart string
	}{
		{"forbidden",
			&Error{StatusCode: 403, Path: "/executions/5/retry", Message: "Forbidden"},
			"not allowed to retry executions (Forbidden)", "execution:retry"},
		{"missing execution",
			&Error{StatusCode: 404, Path: "/executions/deleted/retry", Message: "Execution not found"},
			"not found, or retry is not available (Execution not found)", "may have been deleted"},
		{"endpoint unavailable",
			&Error{StatusCode: 404, Path: "/executions/5/retry"},
			"not found, or retry is not available", "added in n8n 1.112"},
		{"method not allowed",
			&Error{StatusCode: 405, Path: "/executions/5/retry", Message: "Method Not Allowed"},
			"does not accept retry requests (Method Not Allowed)", "1.112 or newer"},
		{"conflict",
			&Error{StatusCode: 409, Path: "/executions/5/retry", Message: "The execution is queued"},
			"current state (The execution is queued)", "Queued and aborted"},
		{"server error falls back to Explain",
			&Error{StatusCode: 500, Path: "/executions/5/retry", Message: "boom"},
			"server error (500) (boom)", "server logs"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := ExplainRetry(c.err)
			assert.Contains(t, p.Summary, c.summary)
			assert.Contains(t, p.Hint, c.hintPart)
			if e := c.err.(*Error); e.StatusCode == 404 {
				assert.NotContains(t, p.Summary, "version", "a 404 never asserts an old version")
				assert.Contains(t, p.Hint, "may not", "the version is only a possible cause")
			}
		})
	}
	assert.Equal(t, Explain(errors.New("weird")), ExplainRetry(errors.New("weird")))
	assert.Equal(t, Problem{}, ExplainRetry(nil))
}

func TestExplainRealTransportErrors(t *testing.T) {
	// A closed port gives "connection refused".
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	c := New(config.Instance{Name: "x", URL: url, APIKey: "k"}, time.Second)
	_, err := c.ListWorkflows(context.Background())
	assert.Contains(t, Explain(err).Summary, "Connection refused")

	c = New(config.Instance{Name: "x", URL: "http://does-not-exist.invalid", APIKey: "k"}, 2*time.Second)
	_, err = c.ListWorkflows(context.Background())
	assert.Contains(t, Explain(err).Summary, "could not be found")
}

// opaqueErr hides the wrapped error's text, so only typed matching can find it.
type opaqueErr struct{ err error }

func (o opaqueErr) Error() string { return "handshake failed" }
func (o opaqueErr) Unwrap() error { return o.err }

func TestExplainUnknownAuthorityByType(t *testing.T) {
	err := opaqueErr{x509.UnknownAuthorityError{}}
	assert.Contains(t, Explain(err).Summary, "TLS certificate")
}
