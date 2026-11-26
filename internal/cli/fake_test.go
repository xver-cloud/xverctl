package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xver-cloud/xverctl/internal/credstore"
)

// contract is every operation of the pinned API: what it serves now (api/openapi.json) and the
// agreed operations it does not serve yet (api/pending.json).
type contractOp struct {
	method string
	re     *regexp.Regexp
	built  bool
}

var (
	contractOnce sync.Once
	contractOps  []contractOp
)

func loadContract(t *testing.T) []contractOp {
	contractOnce.Do(func() {
		add := func(paths map[string]map[string]any, built bool) {
			for p, methods := range paths {
				segs := strings.Split(p, "/")
				for i, s := range segs {
					if strings.HasPrefix(s, "{") {
						segs[i] = "[^/]+"
					} else {
						segs[i] = regexp.QuoteMeta(s)
					}
				}
				re := regexp.MustCompile("^/v2" + strings.Join(segs, "/") + "$")
				for m := range methods {
					switch m {
					case "get", "post", "put", "patch", "delete":
						contractOps = append(contractOps, contractOp{strings.ToUpper(m), re, built})
					}
				}
			}
		}
		var served struct {
			Paths map[string]map[string]any `json:"paths"`
		}
		data, err := os.ReadFile("../../api/openapi.json")
		if err != nil || json.Unmarshal(data, &served) != nil {
			panic("api/openapi.json cannot be read")
		}
		add(served.Paths, true)
		var pending struct {
			Operations []struct {
				Method string `json:"method"`
				Path   string `json:"path"`
			} `json:"operations"`
		}
		data, err = os.ReadFile("../../api/pending.json")
		if err != nil || json.Unmarshal(data, &pending) != nil {
			panic("api/pending.json cannot be read")
		}
		pendingPaths := map[string]map[string]any{}
		for _, op := range pending.Operations {
			if pendingPaths[op.Path] == nil {
				pendingPaths[op.Path] = map[string]any{}
			}
			pendingPaths[op.Path][strings.ToLower(op.Method)] = true
		}
		add(pendingPaths, false)
	})
	return contractOps
}

func inContract(t *testing.T, method, path string) bool {
	for _, op := range loadContract(t) {
		if op.method == method && op.re.MatchString(path) {
			return true
		}
	}
	return false
}

type recorded struct {
	Method, Path string
	Query        map[string][]string
	Header       http.Header
	Body         []byte
}

// fakeAPI answers like /v2 and refuses any request outside the contract.
type fakeAPI struct {
	t        *testing.T
	srv      *httptest.Server
	mu       sync.Mutex
	routes   map[string]http.HandlerFunc
	requests []recorded
}

func newFakeAPI(t *testing.T) *fakeAPI {
	f := &fakeAPI{t: t, routes: map[string]http.HandlerFunc{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

// on adds an answer for "METHOD /v2/path"; the path may end in * to match a prefix.
func (f *fakeAPI) on(route string, h http.HandlerFunc) { f.routes[route] = h }

// json answers with a status and a JSON body.
func (f *fakeAPI) json(route string, status int, body string) {
	f.on(route, func(w http.ResponseWriter, r *http.Request) {
		ct := "application/json"
		if status >= 400 {
			ct = "application/problem+json"
		}
		w.Header().Set("Content-Type", ct)
		w.WriteHeader(status)
		io.WriteString(w, body)
	})
}

func (f *fakeAPI) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.requests = append(f.requests, recorded{r.Method, r.URL.Path, r.URL.Query(), r.Header.Clone(), body})
	f.mu.Unlock()
	if !inContract(f.t, r.Method, r.URL.Path) {
		f.t.Errorf("%s %s is not in the contract", r.Method, r.URL.Path)
	}
	key := r.Method + " " + r.URL.Path
	h := f.routes[key]
	if h == nil {
		for route, rh := range f.routes {
			if strings.HasSuffix(route, "*") && strings.HasPrefix(key, strings.TrimSuffix(route, "*")) {
				h = rh
			}
		}
	}
	if h == nil {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(404)
		io.WriteString(w, `{"type":"t","title":"Not found","status":404,"code":"not_found","request_id":"r"}`)
		return
	}
	h(w, r)
}

func (f *fakeAPI) sent(method string) []recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []recorded
	for _, r := range f.requests {
		if method == "" || r.Method == method {
			out = append(out, r)
		}
	}
	return out
}

// memStore is a credential store in memory.
type memStore struct {
	kind   string
	tokens map[string]string
	fail   error
}

func (m *memStore) Kind() string { return m.kind }
func (m *memStore) Get(p string) (string, error) {
	if t, ok := m.tokens[p]; ok {
		return t, nil
	}
	return "", credstore.ErrNotFound
}
func (m *memStore) Set(p, t string) error {
	if m.fail != nil {
		return m.fail
	}
	m.tokens[p] = t
	return nil
}
func (m *memStore) Delete(p string) error { delete(m.tokens, p); return nil }

const testToken = "xver_pat_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa1wKcQW"

type runOpts struct {
	stdin  string
	tty    bool
	outTTY bool
	env    map[string]string
	stores map[string]credstore.Store
}

type runResult struct {
	code           int
	stdout, stderr string
}

func (f *fakeAPI) run(t *testing.T, o runOpts, args ...string) runResult {
	t.Helper()
	if os.Getenv("XDG_CONFIG_HOME") == "" || !strings.HasPrefix(os.Getenv("XDG_CONFIG_HOME"), os.TempDir()) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	}
	env := map[string]string{"XVER_API_URL": f.srv.URL + "/v2", "XVER_TOKEN": testToken}
	for k, v := range o.env {
		env[k] = v
	}
	var out, errb bytes.Buffer
	e := Env{
		In: strings.NewReader(o.stdin), Out: &out, Err: &errb, InTTY: o.tty, OutTTY: o.outTTY,
		Getenv: func(k string) string { return env[k] },
		Environ: func() []string {
			var kv []string
			for k, v := range env {
				kv = append(kv, k+"="+v)
			}
			return kv
		},
		Sleep: func(context.Context, time.Duration) error { return nil },
		ReadSecret: func() (string, error) {
			return strings.TrimSpace(o.stdin), nil
		},
	}
	if o.stores != nil {
		e.Store = func(kind string) (credstore.Store, error) { return o.stores[kind], nil }
	}
	code := Run(context.Background(), e, args)
	return runResult{code, out.String(), errb.String()}
}
