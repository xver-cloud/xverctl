package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func noSleep(context.Context, time.Duration) error { return nil }

func newTestClient(t *testing.T, url, token string) *Client {
	t.Helper()
	c, err := New(Options{BaseURL: url + "/v2", Token: token, UserAgent: "test", ClientHeader: "xverctl/test; mode=cli"})
	if err != nil {
		t.Fatal(err)
	}
	c.Sleep = noSleep
	return c
}

func TestValidToken(t *testing.T) {
	good := TokenPrefix + strings.Repeat("a", secretLength)
	good += checksum(good)
	if !ValidToken(good) {
		t.Fatalf("%s should be valid", good)
	}
	for _, bad := range []string{
		"", "xver_pat_", good[:len(good)-1], good + "a",
		good[:len(good)-1] + string(rune(good[len(good)-1]^1)),             // checksum off by one bit
		strings.Replace(good, "xver_pat_", "xver_xyz_", 1),                 // wrong prefix
		TokenPrefix + strings.Repeat("a", secretLength-1) + "!" + "000000", // not base62
	} {
		if ValidToken(bad) {
			t.Errorf("%q should be invalid", bad)
		}
	}
	if DisplayPrefix(good) != good[:13] {
		t.Errorf("display prefix %q", DisplayPrefix(good))
	}
}

func TestParseBaseURL(t *testing.T) {
	for _, ok := range []string{"https://api.xver.cloud/v2", "http://127.0.0.1:5001/v2", "http://localhost/v2/", "http://[::1]:8080/v2"} {
		if _, err := ParseBaseURL(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"http://api.xver.cloud/v2", "ftp://x/v2", "https://user:pw@api.xver.cloud/v2", "https://api.xver.cloud/v2?x=1", "not a url", "http://127.0.0.1.example.com/v2"} {
		if _, err := ParseBaseURL(bad); err == nil {
			t.Errorf("%s should be refused", bad)
		}
	}
}

func TestCheckPath(t *testing.T) {
	for _, ok := range []string{"/servers", "/servers/abc/backups"} {
		if err := CheckPath(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"servers", "https://evil.example/servers", "//evil.example/servers", "/servers/../token", "/servers?x=1", "/a#b", "/x/http://y"} {
		if err := CheckPath(bad); err == nil {
			t.Errorf("%s should be refused", bad)
		}
	}
}

func TestHeadersAndProblem(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/servers/x" || r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get("X-Xver-Client") != "xverctl/test; mode=cli" || r.Header.Get("User-Agent") != "test" {
			t.Errorf("request: %s %v", r.URL, r.Header)
		}
		w.Header().Set("Content-Type", "application/problem+json")
		w.Header().Set("X-Request-Id", "rid-1")
		w.WriteHeader(403)
		io.WriteString(w, `{"type":"t","title":"Insufficient scope","status":403,"code":"insufficient_scope","detail":"This token needs servers:manage.","required_scope":"servers:manage","request_id":"rid-1"}`)
	}))
	defer srv.Close()
	_, err := newTestClient(t, srv.URL, "tok").Do(context.Background(), Request{Method: "GET", Path: "/servers/x"})
	var pe *ProblemError
	if !errors.As(err, &pe) || pe.Status != 403 || pe.Problem.Code != "insufficient_scope" || pe.Problem.RequiredScope != "servers:manage" || pe.Raw == nil {
		t.Fatalf("err = %#v", err)
	}
	if pe.Error() != "Insufficient scope: This token needs servers:manage." {
		t.Errorf("message %q", pe.Error())
	}
}

func TestNonProblemError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		io.WriteString(w, "<html>\x1b[31mboom</html>")
	}))
	defer srv.Close()
	_, err := newTestClient(t, srv.URL, "").Do(context.Background(), Request{Method: "POST", Path: "/x"})
	var pe *ProblemError
	if !errors.As(err, &pe) || pe.Raw != nil || strings.ContainsRune(pe.Problem.Detail, 0x1b) {
		t.Fatalf("err = %#v", err)
	}
}

// A token is never sent where a redirect points, and the redirect is not followed.
func TestNoRedirect(t *testing.T) {
	var leaked atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			leaked.Store(true)
		}
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	_, err := newTestClient(t, srv.URL, "tok").Do(context.Background(), Request{Method: "GET", Path: "/token"})
	var pe *ProblemError
	if !errors.As(err, &pe) || pe.Problem.Code != "unexpected_redirect" {
		t.Fatalf("err = %v", err)
	}
	if leaked.Load() {
		t.Fatal("the token was sent to the redirect target")
	}
}

func TestRetries(t *testing.T) {
	cases := []struct {
		name     string
		req      Request
		status   int
		code     string
		attempts int32
	}{
		{"read retried on 503", Request{Method: "GET", Path: "/x"}, 503, "", 3},
		{"read retried on 502", Request{Method: "GET", Path: "/x"}, 502, "upstream_failed", 3},
		{"read not retried on 404", Request{Method: "GET", Path: "/x"}, 404, "resource_not_found", 1},
		{"write with key retried on 502", Request{Method: "POST", Path: "/x", IdempotencyKey: "k-0123456789abcdef"}, 502, "", 3},
		{"write with key retried while in progress", Request{Method: "POST", Path: "/x", IdempotencyKey: "k-0123456789abcdef"}, 409, "idempotency_in_progress", 3},
		{"write with key not retried on other conflicts", Request{Method: "POST", Path: "/x", IdempotencyKey: "k-0123456789abcdef"}, 409, "resource_busy", 1},
		{"write with key not retried on 500", Request{Method: "POST", Path: "/x", IdempotencyKey: "k-0123456789abcdef"}, 500, "internal_error", 1},
		{"write without key never retried", Request{Method: "POST", Path: "/x"}, 502, "", 1},
		{"paused service not retried", Request{Method: "POST", Path: "/x", IdempotencyKey: "k-0123456789abcdef"}, 503, "service_paused", 1},
		{"write not retried on 429", Request{Method: "POST", Path: "/x", IdempotencyKey: "k-0123456789abcdef"}, 429, "rate_limited", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var n atomic.Int32
			keys := map[string]bool{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n.Add(1)
				keys[r.Header.Get("Idempotency-Key")] = true
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(tc.status)
				json.NewEncoder(w).Encode(map[string]any{"title": "x", "status": tc.status, "code": tc.code})
			}))
			defer srv.Close()
			_, err := newTestClient(t, srv.URL, "tok").Do(context.Background(), tc.req)
			if err == nil {
				t.Fatal("no error")
			}
			if got := n.Load(); got != tc.attempts {
				t.Fatalf("attempts = %d, want %d", got, tc.attempts)
			}
			if len(keys) != 1 {
				t.Fatalf("keys = %v: a retry must reuse the key", keys)
			}
		})
	}
}

func TestOutcomeUnknown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, _ := w.(http.Hijacker)
		conn, _, _ := hj.Hijack()
		conn.Close() // the answer is lost
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, "tok")
	_, err := c.Do(context.Background(), Request{Method: "POST", Path: "/servers", IdempotencyKey: "xverctl-0123456789abcdef"})
	var unknown *OutcomeUnknownError
	if !errors.As(err, &unknown) || unknown.IdempotencyKey != "xverctl-0123456789abcdef" {
		t.Fatalf("err = %#v", err)
	}
	_, err = c.Do(context.Background(), Request{Method: "GET", Path: "/servers"})
	var netErr *NetworkError
	if !errors.As(err, &netErr) {
		t.Fatalf("read err = %#v", err)
	}
}

func TestListAll(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("project_id") != "p" {
			t.Errorf("query lost: %s", r.URL.RawQuery)
		}
		switch r.URL.Query().Get("cursor") {
		case "":
			io.WriteString(w, `{"data":[{"id":"1"},{"id":"2"}],"next_cursor":"c2"}`)
		case "c2":
			io.WriteString(w, `{"data":[{"id":"3"}],"next_cursor":null}`)
		}
	}))
	defer srv.Close()
	doc, err := newTestClient(t, srv.URL, "tok").ListAll(context.Background(), Request{Method: "GET", Path: "/servers", Query: map[string][]string{"project_id": {"p"}}})
	if err != nil {
		t.Fatal(err)
	}
	if string(doc) != `{"data":[{"id":"1"},{"id":"2"},{"id":"3"}],"next_cursor":null}` {
		t.Fatalf("doc = %s", doc)
	}
}

func TestIdempotencyKeyShape(t *testing.T) {
	a, b := NewIdempotencyKey(), NewIdempotencyKey()
	if a == b || len(a) < 16 || len(a) > 100 {
		t.Fatalf("%s %s", a, b)
	}
}
