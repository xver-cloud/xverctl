// Package api is a small client of XVer API /v2. It passes the JSON of the API through as it is, so
// that `-o json` prints exactly what the API answered, and keeps the rules about tokens, retries and
// idempotency in one place.
package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is the address of /v2.
const DefaultBaseURL = "https://api.xver.cloud/v2"

// maxBody is the most of an answer that is read.
const maxBody = 32 << 20

// Client talks to one API address with at most one token.
type Client struct {
	base   *url.URL
	token  string
	http   *http.Client
	header http.Header
	// Sleep waits between retries; tests replace it.
	Sleep func(context.Context, time.Duration) error
	// Attempts is how many times a request is sent at most when it may be retried.
	Attempts int
}

// Options configure a Client.
type Options struct {
	BaseURL      string
	Token        string
	UserAgent    string
	ClientHeader string
	Language     string
	Timeout      time.Duration
	Transport    http.RoundTripper
}

// ParseBaseURL checks an API address: https, or http only on this machine. It never carries a
// query, a fragment or user information.
func ParseBaseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("the API address %q is not a valid URL", raw)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("the API address %q must not contain user information, a query or a fragment", raw)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !isLoopback(u.Hostname()) {
			return nil, fmt.Errorf("the API address %q must use https (http is allowed for localhost only)", raw)
		}
	default:
		return nil, fmt.Errorf("the API address %q must use https", raw)
	}
	return u, nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// New makes a Client.
func New(o Options) (*Client, error) {
	base, err := ParseBaseURL(o.BaseURL)
	if err != nil {
		return nil, err
	}
	if o.Timeout == 0 {
		o.Timeout = 60 * time.Second
	}
	transport := o.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	h := http.Header{}
	h.Set("Accept", "application/json, application/problem+json")
	if o.UserAgent != "" {
		h.Set("User-Agent", o.UserAgent)
	}
	if o.ClientHeader != "" {
		h.Set("X-Xver-Client", o.ClientHeader)
	}
	if o.Language != "" {
		h.Set("Accept-Language", o.Language)
	}
	return &Client{
		base:  base,
		token: o.Token,
		http: &http.Client{
			Timeout:   o.Timeout,
			Transport: transport,
			// A token is never sent to where a redirect points, so no redirect is followed.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		header:   h,
		Sleep:    sleep,
		Attempts: 3,
	}, nil
}

// BaseURL is the address the client talks to.
func (c *Client) BaseURL() string { return c.base.String() }

// HasToken reports whether the client sends a token.
func (c *Client) HasToken() bool { return c.token != "" }

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Request is one call of the API.
type Request struct {
	Method string
	// Path is under the base address, such as /servers/ID. It is never a full URL.
	Path  string
	Query url.Values
	// Body is sent as JSON when it is not nil. RawBody with ContentType is sent as it is.
	Body        any
	RawBody     []byte
	ContentType string
	// IdempotencyKey is sent in Idempotency-Key. Writes are only retried when it is set.
	IdempotencyKey string
	// NoAuth sends no token.
	NoAuth bool
}

// Response is an answer of the API with a 2xx status.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

// RetryAfter is the Retry-After of the answer in seconds, or 0.
func (r *Response) RetryAfter() time.Duration { return retryAfter(r.Header) }

// Problem is an error of the API (RFC 9457).
type Problem struct {
	Type          string       `json:"type"`
	Title         string       `json:"title"`
	Status        int          `json:"status"`
	Code          string       `json:"code"`
	Detail        string       `json:"detail"`
	RequestID     string       `json:"request_id"`
	Errors        []FieldError `json:"errors,omitempty"`
	RequiredScope string       `json:"required_scope,omitempty"`
	ActionURL     string       `json:"action_url,omitempty"`
	RetryAfter    int          `json:"retry_after,omitempty"`
}

// FieldError is one invalid field of a request.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// ProblemError is an answer of the API that is not 2xx.
type ProblemError struct {
	Status  int
	Problem Problem
	// Raw is the body when it is a problem, for -o json.
	Raw []byte
	// Body is the body, whatever it is.
	Body []byte
}

func (e *ProblemError) Error() string {
	p := e.Problem
	msg := p.Title
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	if p.Detail != "" && p.Detail != p.Title {
		msg += ": " + p.Detail
	}
	return msg
}

// OutcomeUnknownError means a write was sent and no answer came back: it may or may not have been
// carried out.
type OutcomeUnknownError struct {
	IdempotencyKey string
	Err            error
}

func (e *OutcomeUnknownError) Error() string {
	return fmt.Sprintf("no answer from the API, so it is not known whether the request was carried out: %v", e.Err)
}

func (e *OutcomeUnknownError) Unwrap() error { return e.Err }

// NetworkError is a request that never reached the API or whose answer was lost, when nothing was
// changed by it (reads).
type NetworkError struct{ Err error }

func (e *NetworkError) Error() string { return fmt.Sprintf("cannot reach the API: %v", e.Err) }
func (e *NetworkError) Unwrap() error { return e.Err }

// URL is where a request goes.
func (c *Client) URL(path string, query url.Values) (*url.URL, error) {
	if err := CheckPath(path); err != nil {
		return nil, err
	}
	u := *c.base
	u.Path = strings.TrimRight(c.base.Path, "/") + path
	u.RawPath = ""
	if len(query) > 0 {
		u.RawQuery = query.Encode()
	}
	return &u, nil
}

// CheckPath accepts a path under the API address and nothing else: no scheme, no host, no going up.
func CheckPath(path string) error {
	switch {
	case path == "" || path[0] != '/':
		return fmt.Errorf("the path %q must start with /", path)
	case strings.HasPrefix(path, "//"), strings.Contains(path, "://"):
		return fmt.Errorf("give a path such as /servers, not a full URL")
	case strings.ContainsAny(path, "?#"):
		return fmt.Errorf("the path %q must not contain ? or #; use -f for query parameters", path)
	}
	for _, seg := range strings.Split(path, "/") {
		if seg == ".." || seg == "." {
			return fmt.Errorf("the path %q must not contain . or .. segments", path)
		}
	}
	return nil
}

// retryable reports whether an answer may be tried again.
func retryable(read bool, status int, code string) bool {
	switch status {
	case http.StatusBadGateway, http.StatusServiceUnavailable:
		return code != "service_paused" && code != "maintenance" && code != "capacity_unavailable"
	case http.StatusGatewayTimeout:
		return read
	case http.StatusConflict:
		return code == "idempotency_in_progress"
	case http.StatusTooManyRequests:
		return read
	}
	return false
}

// Do sends a request, retrying what is safe to retry, and returns the answer when it is 2xx.
func (c *Client) Do(ctx context.Context, r Request) (*Response, error) {
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	canRetry := read || r.IdempotencyKey != ""
	attempts := 1
	if canRetry && c.Attempts > 1 {
		attempts = c.Attempts
	}
	var body []byte
	contentType := r.ContentType
	switch {
	case r.Body != nil:
		var err error
		if body, err = json.Marshal(r.Body); err != nil {
			return nil, err
		}
		contentType = "application/json"
	case r.RawBody != nil:
		body = r.RawBody
	}
	var lastErr error
	for i := 0; i < attempts; i++ {
		if i > 0 {
			wait := time.Duration(i) * time.Second
			var pe *ProblemError
			if errors.As(lastErr, &pe) {
				if ra := time.Duration(pe.Problem.RetryAfter) * time.Second; ra > 0 {
					wait = ra
				}
			}
			if wait > 30*time.Second {
				break
			}
			if err := c.Sleep(ctx, wait); err != nil {
				return nil, err
			}
		}
		res, err := c.once(ctx, r, body, contentType)
		if err == nil {
			return res, nil
		}
		lastErr = err
		var pe *ProblemError
		if errors.As(err, &pe) {
			if !retryable(read, pe.Status, pe.Problem.Code) {
				return nil, err
			}
			continue
		}
		if ctx.Err() != nil {
			break
		}
	}
	var pe *ProblemError
	if errors.As(lastErr, &pe) {
		return nil, lastErr
	}
	if read || r.Method == "" {
		return nil, &NetworkError{Err: lastErr}
	}
	return nil, &OutcomeUnknownError{IdempotencyKey: r.IdempotencyKey, Err: lastErr}
}

func (c *Client) once(ctx context.Context, r Request, body []byte, contentType string) (*Response, error) {
	u, err := c.URL(r.Path, r.Query)
	if err != nil {
		return nil, err
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, u.String(), reader)
	if err != nil {
		return nil, err
	}
	for k, v := range c.header {
		req.Header[k] = v
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if r.IdempotencyKey != "" {
		req.Header.Set("Idempotency-Key", r.IdempotencyKey)
	}
	if c.token != "" && !r.NoAuth {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		return nil, &ProblemError{Status: res.StatusCode, Problem: Problem{
			Status: res.StatusCode, Code: "unexpected_redirect", Title: "Unexpected redirect",
			Detail: "The API answered with a redirect, which xverctl does not follow so that the token stays with the API. Check the API address.",
		}}
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, problemFrom(res, data)
	}
	return &Response{Status: res.StatusCode, Header: res.Header, Body: data}, nil
}

func problemFrom(res *http.Response, data []byte) *ProblemError {
	pe := &ProblemError{Status: res.StatusCode, Body: data}
	if json.Unmarshal(data, &pe.Problem) == nil && (pe.Problem.Code != "" || pe.Problem.Title != "") {
		pe.Raw = data
	} else {
		pe.Problem = Problem{Title: http.StatusText(res.StatusCode), Detail: summary(data)}
	}
	if pe.Problem.Status == 0 {
		pe.Problem.Status = res.StatusCode
	}
	if pe.Problem.RequestID == "" {
		pe.Problem.RequestID = res.Header.Get("X-Request-Id")
	}
	if pe.Problem.RetryAfter == 0 {
		pe.Problem.RetryAfter = int(retryAfter(res.Header) / time.Second)
	}
	return pe
}

// summary is a short, printable part of a body that is not a problem.
func summary(data []byte) string {
	s := strings.TrimSpace(string(data))
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
}

func retryAfter(h http.Header) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if n, err := strconv.Atoi(v); err == nil && n >= 0 {
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d.Round(time.Second)
		}
	}
	return 0
}

// NewIdempotencyKey is a random key for a write.
func NewIdempotencyKey() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return fmt.Sprintf("xverctl-%x", b[:])
}

// List is a page of a list endpoint.
type List struct {
	Data       []json.RawMessage `json:"data"`
	NextCursor *string           `json:"next_cursor"`
}

// ListAll follows next_cursor and returns every item, as one list whose next_cursor is null.
func (c *Client) ListAll(ctx context.Context, r Request) ([]byte, error) {
	all := List{Data: []json.RawMessage{}}
	q := url.Values{}
	for k, v := range r.Query {
		q[k] = v
	}
	if q.Get("limit") == "" {
		q.Set("limit", "100")
	}
	for page := 0; ; page++ {
		if page >= 1000 {
			return nil, errors.New("stopped after 1000 pages")
		}
		r.Query = q
		res, err := c.Do(ctx, r)
		if err != nil {
			return nil, err
		}
		var l List
		if err := json.Unmarshal(res.Body, &l); err != nil {
			return nil, fmt.Errorf("the API answered with something that is not a list: %w", err)
		}
		all.Data = append(all.Data, l.Data...)
		if l.NextCursor == nil || *l.NextCursor == "" {
			break
		}
		q.Set("cursor", *l.NextCursor)
	}
	return json.Marshal(all)
}
