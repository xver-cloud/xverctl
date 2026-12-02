package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/xver-cloud/xverctl/internal/credstore"
	"github.com/xver-cloud/xverctl/internal/exitcode"
)

var update = flag.Bool("update", false, "rewrite the golden files")

const (
	srvID  = "9a3b2c1d-4e5f-4a6b-8c7d-9e0f1a2b3c4d"
	srv2ID = "1a3b2c1d-4e5f-4a6b-8c7d-9e0f1a2b3c4d"
	projID = "0b0f3f2e-6a0d-4a53-9a57-0d1c7c9f2a11"
	opID   = "5f9b7a70-0b7c-4f5e-8f3d-0c2b8d1a9e44"
	bkpID  = "7c1c1d5e-3b0c-4a3a-8d0f-2f7f5f1f6b10"
	volID  = "3c1c1d5e-3b0c-4a3a-8d0f-2f7f5f1f6b10"
	keyID  = "4c1c1d5e-3b0c-4a3a-8d0f-2f7f5f1f6b10"
)

var serverJSON = `{"id":"` + srvID + `","project_id":"` + projID + `","hostname":"web-01","status":"running","plan":"g-2vcpu-8gb","image":"ubuntu-24-04-lts","vcpu":2,"memory_mb":8192,"disk_gb":60,"ipv4":"198.51.100.10","has_password":true,"termination_protection":false,"agent":{"state":"none","online":false,"version":null,"last_seen_at":null},"price":{"currency":"THB","hourly":"1.220000","monthly_max":"880.00"},"access":"delete","created_at":"2026-11-25T00:00:00Z"}`

func withServers(f *fakeAPI, extra ...string) {
	items := append([]string{serverJSON}, extra...)
	f.json("GET /v2/servers", 200, `{"data":[`+strings.Join(items, ",")+`],"next_cursor":null}`)
	f.json("GET /v2/servers/"+srvID, 200, serverJSON)
}

func dryRunJSON(can bool, warnings ...string) string {
	w, _ := json.Marshal(warnings)
	blockers := "[]"
	if !can {
		blockers = `[{"code":"termination_protected","detail":"Termination protection is on."}]`
	}
	return `{"dry_run":true,"can_execute":` + map[bool]string{true: "true", false: "false"}[can] + `,"destructive":true,"warnings":` + string(w) + `,"blockers":` + blockers + `,"price":null}`
}

func opJSON(status string) string {
	return `{"id":"` + opID + `","kind":"server.delete","status":"` + status + `","project_id":"` + projID + `","resource":{"type":"server","id":"` + srvID + `","name":"web-01"},"origin":"xverctl","error":null,"created_at":"2026-11-25T00:00:00Z","finished_at":null}`
}

// Without a terminal and without --yes, every command that asks fails with 6 and sends nothing.
func TestConfirmationWithoutTerminal(t *testing.T) {
	for _, args := range [][]string{
		{"server", "delete", "web-01"},
		{"server", "shutdown", "web-01"},
		{"server", "stop", "web-01"},
		{"server", "reboot", "web-01"},
		{"server", "resize", "web-01", "--plan", "g-4vcpu-16gb"},
		{"volume", "delete", "data-01"},
		{"backup", "delete", bkpID},
		{"backup", "restore", bkpID},
		{"ssh-key", "delete", "laptop"},
		{"api", "DELETE", "/servers/" + srvID},
		{"api", "POST", "/backups/" + bkpID + "/restore"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f := newFakeAPI(t)
			r := f.run(t, runOpts{}, args...)
			if r.code != exitcode.Confirm {
				t.Fatalf("exit %d, want 6\n%s", r.code, r.stderr)
			}
			if n := len(f.sent("")); n != 0 {
				t.Fatalf("%d requests were sent", n)
			}
			if !strings.Contains(r.stderr, "--yes") {
				t.Fatalf("stderr does not say how: %s", r.stderr)
			}
		})
	}
}

func TestDeleteAsksForTheName(t *testing.T) {
	f := newFakeAPI(t)
	withServers(f)
	f.on("DELETE /v2/servers/"+srvID, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("dry_run") == "true" {
			w.Write([]byte(dryRunJSON(true, "3 backups of this server will be deleted with it.")))
			return
		}
		w.WriteHeader(202)
		w.Write([]byte(`{"operation":` + opJSON("pending") + `}`))
	})
	// A wrong answer: nothing is deleted.
	r := f.run(t, runOpts{tty: true, stdin: "web-02\n"}, "server", "delete", "web-01")
	if r.code != exitcode.Confirm || len(realDeletes(f)) != 0 {
		t.Fatalf("exit %d, deletes %d\n%s", r.code, len(realDeletes(f)), r.stderr)
	}
	if !strings.Contains(r.stderr, "3 backups") || !strings.Contains(r.stderr, srvID) || !strings.Contains(r.stderr, projID) {
		t.Fatalf("the confirmation does not show what is lost:\n%s", r.stderr)
	}
	// The right name.
	r = f.run(t, runOpts{tty: true, stdin: "web-01\n"}, "server", "delete", "web-01")
	if r.code != 0 || len(realDeletes(f)) != 1 {
		t.Fatalf("exit %d, deletes %d\n%s", r.code, len(realDeletes(f)), r.stderr)
	}
	if k := realDeletes(f)[0].Header.Get("Idempotency-Key"); len(k) < 16 {
		t.Fatalf("Idempotency-Key %q", k)
	}
	// --yes: no question, no dry run.
	before := len(f.sent("DELETE"))
	r = f.run(t, runOpts{}, "server", "delete", srvID, "--yes", "--idempotency-key", "ci-job-1234567890-web-01")
	if r.code != 0 || len(f.sent("DELETE")) != before+1 {
		t.Fatalf("--yes: exit %d\n%s", r.code, r.stderr)
	}
	if k := realDeletes(f)[1].Header.Get("Idempotency-Key"); k != "ci-job-1234567890-web-01" {
		t.Fatalf("key %q", k)
	}
}

func realDeletes(f *fakeAPI) []recorded {
	var out []recorded
	for _, r := range f.sent("DELETE") {
		if r.Query["dry_run"] == nil {
			out = append(out, r)
		}
	}
	return out
}

func TestDeleteStopsOnABlocker(t *testing.T) {
	f := newFakeAPI(t)
	withServers(f)
	f.on("DELETE /v2/servers/"+srvID, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(dryRunJSON(false)))
	})
	r := f.run(t, runOpts{tty: true, stdin: "web-01\n"}, "server", "delete", "web-01")
	if r.code != exitcode.Conflict || len(realDeletes(f)) != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
	r = f.run(t, runOpts{}, "server", "delete", "web-01", "--dry-run", "-o", "json")
	var d map[string]any
	if r.code != exitcode.Conflict || json.Unmarshal([]byte(r.stdout), &d) != nil || d["can_execute"] != false {
		t.Fatalf("dry run: exit %d %s", r.code, r.stdout)
	}
}

func TestShutdownAsksYesNo(t *testing.T) {
	f := newFakeAPI(t)
	withServers(f)
	f.json("POST /v2/servers/"+srvID+"/shutdown", 202, `{"operation":`+opJSON("pending")+`}`)
	if r := f.run(t, runOpts{tty: true, stdin: "n\n"}, "server", "shutdown", "web-01"); r.code != exitcode.Confirm || len(f.sent("POST")) != 0 {
		t.Fatalf("no: exit %d", r.code)
	}
	if r := f.run(t, runOpts{tty: true, stdin: "y\n"}, "server", "shutdown", "web-01"); r.code != 0 || len(f.sent("POST")) != 1 {
		t.Fatalf("yes: exit %d %s", r.code, r.stderr)
	}
	// start does not ask.
	f.json("POST /v2/servers/"+srvID+"/start", 202, `{"operation":`+opJSON("pending")+`}`)
	if r := f.run(t, runOpts{}, "server", "start", "web-01"); r.code != 0 {
		t.Fatalf("start: exit %d %s", r.code, r.stderr)
	}
}

func TestWaitForOperation(t *testing.T) {
	f := newFakeAPI(t)
	withServers(f)
	f.json("POST /v2/servers/"+srvID+"/start", 202, `{"operation":`+opJSON("pending")+`}`)
	polls := 0
	f.on("GET /v2/operations/"+opID, func(w http.ResponseWriter, r *http.Request) {
		polls++
		status := "running"
		if polls >= 3 {
			status = "succeeded"
		}
		w.Header().Set("Retry-After", "2")
		w.Write([]byte(opJSON(status)))
	})
	r := f.run(t, runOpts{}, "server", "start", "web-01", "--wait", "-o", "json")
	var out struct {
		Operation struct{ Status string } `json:"operation"`
	}
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &out) != nil || out.Operation.Status != "succeeded" {
		t.Fatalf("exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	// A failed operation exits with the code of its error.
	f.on("GET /v2/operations/"+opID, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(strings.Replace(opJSON("failed"), `"error":null`, `"error":{"code":"capacity_unavailable","detail":"No capacity."}`, 1)))
	})
	if r := f.run(t, runOpts{}, "operation", "wait", opID); r.code != exitcode.General || !strings.Contains(r.stderr, "capacity_unavailable") {
		t.Fatalf("failed: exit %d %s", r.code, r.stderr)
	}
	// Running past the timeout is 9.
	f.on("GET /v2/operations/"+opID, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "15")
		w.Write([]byte(opJSON("running")))
	})
	if r := f.run(t, runOpts{}, "operation", "wait", opID, "--timeout", "10s"); r.code != exitcode.Timeout {
		t.Fatalf("timeout: exit %d %s", r.code, r.stderr)
	}
}

func TestExitCodesFromTheAPI(t *testing.T) {
	cases := []struct {
		status int
		code   string
		want   int
	}{
		{401, "token_expired", 4}, {403, "insufficient_scope", 5}, {404, "resource_not_found", 3},
		{409, "resource_busy", 8}, {422, "quota_exceeded", 7}, {422, "validation_failed", 2},
		{402, "insufficient_credit", 7}, {429, "rate_limited", 10}, {500, "internal_error", 1},
	}
	for _, c := range cases {
		f := newFakeAPI(t)
		f.json("GET /v2/servers/"+srvID, c.status, `{"type":"t","title":"T","status":`+itoa(c.status)+`,"code":"`+c.code+`","detail":"D","request_id":"rid","required_scope":"servers:read"}`)
		r := f.run(t, runOpts{}, "server", "get", srvID, "-o", "json")
		if r.code != c.want {
			t.Errorf("%d %s: exit %d, want %d", c.status, c.code, r.code, c.want)
		}
		var p map[string]any
		if err := json.Unmarshal([]byte(r.stdout), &p); err != nil || p["code"] != c.code {
			t.Errorf("%d: stdout is not the problem: %q", c.status, r.stdout)
		}
		if !strings.Contains(r.stderr, "rid") {
			t.Errorf("%d: no request id on stderr: %s", c.status, r.stderr)
		}
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestNamesAreNotGuessed(t *testing.T) {
	f := newFakeAPI(t)
	twin := strings.Replace(serverJSON, srvID, srv2ID, 1)
	withServers(f, twin)
	r := f.run(t, runOpts{}, "server", "get", "web-01")
	if r.code != exitcode.Usage || !strings.Contains(r.stderr, srvID) || !strings.Contains(r.stderr, srv2ID) {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}
	if r := f.run(t, runOpts{}, "server", "get", "nope"); r.code != exitcode.NotFound {
		t.Fatalf("missing: exit %d", r.code)
	}
	// A destructive command with a name that two servers have never sends a DELETE.
	if r := f.run(t, runOpts{}, "server", "delete", "web-01", "--yes"); r.code != exitcode.Usage || len(f.sent("DELETE")) != 0 {
		t.Fatalf("delete twin: exit %d", r.code)
	}
}

func TestProtectOffIsWebOnly(t *testing.T) {
	f := newFakeAPI(t)
	r := f.run(t, runOpts{}, "server", "protect", "off", "web-01", "-o", "json")
	if r.code != exitcode.Forbidden || len(f.sent("")) != 0 || !strings.Contains(r.stderr, "my.xver.cloud") {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}
	var p map[string]any
	if json.Unmarshal([]byte(r.stdout), &p) != nil || p["code"] != "termination_protection_web_only" {
		t.Fatalf("stdout %s", r.stdout)
	}
	withServers(f)
	f.on("PATCH /v2/servers/"+srvID, func(w http.ResponseWriter, r *http.Request) {
		r.Body.Close()
		w.Write([]byte(serverJSON))
	})
	if r := f.run(t, runOpts{}, "server", "protect", "on", "web-01"); r.code != 0 {
		t.Fatalf("on: exit %d %s", r.code, r.stderr)
	}
	if got := string(f.sent("PATCH")[0].Body); got != `{"termination_protection":true}` {
		t.Fatalf("body %s", got)
	}
}

func TestPasswordIsNotPrintedToAPipe(t *testing.T) {
	f := newFakeAPI(t)
	withServers(f)
	f.json("POST /v2/servers/"+srvID+"/password/reveal", 200, `{"username":"xver","password":"s3cret"}`)
	if r := f.run(t, runOpts{}, "server", "password", "web-01"); r.code != exitcode.Usage || len(f.sent("POST")) != 0 {
		t.Fatalf("pipe: exit %d", r.code)
	}
	if r := f.run(t, runOpts{}, "server", "password", "web-01", "--reveal"); r.code != 0 || !strings.Contains(r.stdout, "s3cret") {
		t.Fatalf("--reveal: exit %d %s", r.code, r.stdout)
	}
	if r := f.run(t, runOpts{outTTY: true}, "server", "password", "web-01"); r.code != 0 || !strings.Contains(r.stdout, "s3cret") {
		t.Fatalf("terminal: exit %d", r.code)
	}
}

func TestCreateSendsWhatWasAsked(t *testing.T) {
	f := newFakeAPI(t)
	f.json("GET /v2/ssh-keys", 200, `{"data":[{"id":"`+keyID+`","name":"laptop","type":"ssh-ed25519","fingerprint":"f","public_key":"k","created_at":"2026-11-25T00:00:00Z"}],"next_cursor":null}`)
	f.on("POST /v2/servers", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("dry_run") == "true" {
			w.Write([]byte(`{"dry_run":true,"can_execute":true,"destructive":false,"warnings":[],"blockers":[],"price":{"currency":"THB","hourly":"1.220000","monthly_max":"880.00"}}`))
			return
		}
		w.WriteHeader(202)
		w.Write([]byte(`{"server":` + serverJSON + `,"operation":` + opJSON("pending") + `}`))
	})
	r := f.run(t, runOpts{}, "server", "create", "-p", projID, "--hostname", "web-01", "--plan", "g-2vcpu-8gb", "--image", "ubuntu-24-04-lts", "--ssh-key", "laptop", "--dry-run")
	if r.code != 0 || !strings.Contains(r.stdout, "880.00") {
		t.Fatalf("dry run: exit %d %s %s", r.code, r.stdout, r.stderr)
	}
	posts := f.sent("POST")
	if len(posts[0].Header.Get("Idempotency-Key")) < 16 {
		t.Fatal("the API wants an idempotency key on a dry run too")
	}
	var body map[string]any
	json.Unmarshal(posts[0].Body, &body)
	if body["project_id"] != projID || body["hostname"] != "web-01" || body["ssh_key_ids"].([]any)[0] != keyID {
		t.Fatalf("body %v", body)
	}
	r = f.run(t, runOpts{}, "server", "create", "-p", projID, "--hostname", "web-01", "--plan", "g-2vcpu-8gb", "--image", "ubuntu-24-04-lts", "-o", "json")
	if r.code != 0 || f.sent("POST")[1].Header.Get("Idempotency-Key") == "" {
		t.Fatalf("create: exit %d %s", r.code, r.stderr)
	}
	var out map[string]any
	if json.Unmarshal([]byte(r.stdout), &out) != nil || out["server"] == nil || out["operation"] == nil {
		t.Fatalf("stdout %s", r.stdout)
	}
	// No project: refused before anything is sent.
	before := len(f.sent(""))
	if r := f.run(t, runOpts{}, "server", "create", "--hostname", "web-01", "--plan", "p", "--image", "i"); r.code != exitcode.Usage || len(f.sent("")) != before {
		t.Fatalf("no project: exit %d", r.code)
	}
}

func TestOutcomeUnknownPrintsTheKey(t *testing.T) {
	f := newFakeAPI(t)
	withServers(f)
	f.on("POST /v2/servers/"+srvID+"/start", func(w http.ResponseWriter, r *http.Request) {
		conn, _, _ := w.(http.Hijacker).Hijack()
		conn.Close()
	})
	r := f.run(t, runOpts{}, "server", "start", "web-01", "--idempotency-key", "my-key-0123456789abcdef")
	if r.code != exitcode.General || !strings.Contains(r.stderr, "--idempotency-key my-key-0123456789abcdef") {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}
	keys := map[string]bool{}
	for _, p := range f.sent("POST") {
		keys[p.Header.Get("Idempotency-Key")] = true
	}
	// net/http may itself replay a request that carries Idempotency-Key once on a reused connection.
	if n := len(f.sent("POST")); n < 3 || n > 6 || len(keys) != 1 {
		t.Fatalf("retries %d with keys %v", len(f.sent("POST")), keys)
	}
}

func TestRawAPI(t *testing.T) {
	f := newFakeAPI(t)
	withServers(f)
	if r := f.run(t, runOpts{}, "api", "GET", "/servers", "-f", "limit=5", "-o", "json"); r.code != 0 || f.sent("GET")[0].Query["limit"][0] != "5" {
		t.Fatalf("GET: exit %d", r.code)
	}
	for _, bad := range []string{"https://evil.example/v2/servers", "//evil.example/servers", "servers", "/servers/../token"} {
		if r := f.run(t, runOpts{}, "api", "GET", bad); r.code != exitcode.Usage {
			t.Errorf("%s: exit %d", bad, r.code)
		}
	}
	f.json("PATCH /v2/servers/"+srvID, 403, `{"type":"t","title":"Web only","status":403,"code":"termination_protection_web_only","detail":"Turn it off in the console.","action_url":"https://my.xver.cloud/compute/servers/1","request_id":"r"}`)
	r := f.run(t, runOpts{}, "api", "PATCH", "/servers/"+srvID, "-F", "termination_protection=false")
	if r.code != exitcode.Forbidden || !strings.Contains(r.stderr, "https://my.xver.cloud/compute/servers/1") {
		t.Fatalf("protect off through api: exit %d %s", r.code, r.stderr)
	}
	if got := string(f.sent("PATCH")[0].Body); got != `{"termination_protection":false}` {
		t.Fatalf("typed field body %s", got)
	}
	// A dry run of a DELETE needs no confirmation.
	f.json("DELETE /v2/servers/"+srvID, 200, dryRunJSON(true))
	if r := f.run(t, runOpts{}, "api", "DELETE", "/servers/"+srvID, "-f", "dry_run=true"); r.code != 0 {
		t.Fatalf("dry run DELETE: exit %d %s", r.code, r.stderr)
	}
}

func TestLoginWithToken(t *testing.T) {
	tokenJSON := `{"id":"` + opID + `","name":"laptop","kind":"personal","display_prefix":"xver_pat_aaaa","scopes":["servers:read"],"project_ids":["` + projID + `"],"expires_at":"2099-01-01T00:00:00Z","created_at":"2026-11-25T00:00:00Z","last_used_at":null}`
	t.Run("keychain", func(t *testing.T) {
		f := newFakeAPI(t)
		f.json("GET /v2/token", 200, tokenJSON)
		kc := &memStore{kind: credstore.Keychain, tokens: map[string]string{}}
		stores := map[string]credstore.Store{credstore.Keychain: kc}
		env := map[string]string{"XVER_TOKEN": ""}
		if r := f.run(t, runOpts{stdin: "xver_pat_short\n", stores: stores, env: env}, "auth", "login", "--with-token"); r.code != exitcode.Usage || len(f.sent("")) != 0 {
			t.Fatalf("bad token: exit %d", r.code)
		}
		r := f.run(t, runOpts{stdin: testToken + "\n", stores: stores, env: env}, "auth", "login", "--with-token")
		if r.code != 0 || kc.tokens["default"] != testToken {
			t.Fatalf("exit %d %s", r.code, r.stderr)
		}
		if got := f.sent("GET")[0].Header.Get("Authorization"); got != "Bearer "+testToken {
			t.Fatalf("auth header %q", got)
		}
		cfg, _ := os.ReadFile(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "xver", "config.yaml"))
		if strings.Contains(string(cfg), "xver_pat_") || !strings.Contains(string(cfg), "credential_ref: keychain") || !strings.Contains(string(cfg), projID) {
			t.Fatalf("config:\n%s", cfg)
		}
		info, err := os.Stat(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "xver", "config.yaml"))
		if err != nil {
			t.Fatalf("stat config: %v", err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Fatalf("config mode %v", info.Mode())
		}
		// The stored token is used.
		if r := f.run(t, runOpts{stores: stores, env: env}, "token", "show"); r.code != 0 {
			t.Fatalf("token show: exit %d %s", r.code, r.stderr)
		}
		// logout revokes and forgets.
		f.on("DELETE /v2/token", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
		if r := f.run(t, runOpts{stores: stores, env: env}, "auth", "logout"); r.code != 0 || len(kc.tokens) != 0 || len(f.sent("DELETE")) != 1 {
			t.Fatalf("logout: exit %d %s", r.code, r.stderr)
		}
	})
	t.Run("no keychain and no terminal", func(t *testing.T) {
		f := newFakeAPI(t)
		f.json("GET /v2/token", 200, tokenJSON)
		kc := &memStore{kind: credstore.Keychain, tokens: map[string]string{}, fail: errors.New("no secret service")}
		file := &memStore{kind: credstore.File, tokens: map[string]string{}}
		stores := map[string]credstore.Store{credstore.Keychain: kc, credstore.File: file}
		r := f.run(t, runOpts{stdin: testToken, stores: stores, env: map[string]string{"XVER_TOKEN": ""}}, "auth", "login", "--with-token")
		if r.code != exitcode.Confirm || len(file.tokens) != 0 {
			t.Fatalf("exit %d %s", r.code, r.stderr)
		}
		r = f.run(t, runOpts{stdin: testToken, stores: stores, env: map[string]string{"XVER_TOKEN": "", "XVER_CREDENTIAL_STORE": "file"}}, "auth", "login", "--with-token")
		if r.code != 0 || file.tokens["default"] != testToken {
			t.Fatalf("file store: exit %d %s", r.code, r.stderr)
		}
	})
	t.Run("file store on disk", func(t *testing.T) {
		f := newFakeAPI(t)
		f.json("GET /v2/token", 200, tokenJSON)
		dir := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", dir)
		r := f.run(t, runOpts{stdin: testToken, env: map[string]string{"XVER_TOKEN": "", "XVER_CREDENTIAL_STORE": "file"}}, "auth", "login", "--with-token")
		if r.code != 0 {
			t.Fatalf("exit %d %s", r.code, r.stderr)
		}
		info, err := os.Stat(filepath.Join(dir, "xver", "credentials", "default"))
		if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
			t.Fatalf("token file %v %v", info, err)
		}
	})
	t.Run("CI", func(t *testing.T) {
		f := newFakeAPI(t)
		if r := f.run(t, runOpts{stdin: testToken, env: map[string]string{"CI": "true"}}, "auth", "login", "--with-token"); r.code != exitcode.Usage || len(f.sent("")) != 0 {
			t.Fatalf("exit %d", r.code)
		}
	})
}

func TestDeviceLoginUnavailable(t *testing.T) {
	f := newFakeAPI(t)
	r := f.run(t, runOpts{env: map[string]string{"XVER_TOKEN": ""}}, "auth", "login")
	if r.code != exitcode.General || !strings.Contains(r.stderr, "--with-token") {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}
}

func TestDeviceLogin(t *testing.T) {
	f := newFakeAPI(t)
	f.json("POST /v2/auth/device", 200, `{"device_code":"dc","user_code":"BCDF-GHJK","verification_uri":"https://my.xver.cloud/device","expires_in":600,"interval":5}`)
	polls := 0
	f.on("POST /v2/auth/device/token", func(w http.ResponseWriter, r *http.Request) {
		polls++
		if r.Header.Get("Authorization") != "" {
			t.Error("the device flow sent a token")
		}
		w.Header().Set("Content-Type", "application/json")
		switch polls {
		case 1:
			w.WriteHeader(400)
			w.Write([]byte(`{"error":"authorization_pending"}`))
		case 2:
			w.WriteHeader(400)
			w.Write([]byte(`{"error":"slow_down"}`))
		default:
			w.Write([]byte(`{"access_token":"` + testToken + `","token_type":"Bearer","expires_in":2592000,"token":{}}`))
		}
	})
	f.json("GET /v2/token", 200, `{"id":"`+opID+`","name":"cli","kind":"cli","display_prefix":"xver_pat_aaaa","scopes":[],"project_ids":["`+projID+`"],"expires_at":"2099-01-01T00:00:00Z","created_at":"2026-11-25T00:00:00Z"}`)
	kc := &memStore{kind: credstore.Keychain, tokens: map[string]string{}}
	r := f.run(t, runOpts{stores: map[string]credstore.Store{credstore.Keychain: kc}, env: map[string]string{"XVER_TOKEN": ""}}, "auth", "login")
	if r.code != 0 || kc.tokens["default"] != testToken || !strings.Contains(r.stderr, "BCDF-GHJK") {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}
	form := string(f.sent("POST")[0].Body)
	if !strings.Contains(form, "client_id=xverctl") {
		t.Fatalf("form %s", form)
	}
}

func TestNotSignedIn(t *testing.T) {
	f := newFakeAPI(t)
	r := f.run(t, runOpts{env: map[string]string{"XVER_TOKEN": ""}}, "server", "list", "-o", "json")
	var p map[string]any
	if r.code != exitcode.Unauthorized || json.Unmarshal([]byte(r.stdout), &p) != nil || p["code"] != "not_signed_in" {
		t.Fatalf("exit %d %q", r.code, r.stdout)
	}
}

func TestPlainHTTPOnlyToLocalhost(t *testing.T) {
	f := newFakeAPI(t)
	r := f.run(t, runOpts{env: map[string]string{"XVER_API_URL": "http://api.xver.cloud/v2"}}, "server", "list")
	if r.code != exitcode.Usage || !strings.Contains(r.stderr, "https") {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}
}

func TestListPaging(t *testing.T) {
	f := newFakeAPI(t)
	f.on("GET /v2/volumes", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("project_id") != projID {
			t.Errorf("project_id %q", r.URL.Query().Get("project_id"))
		}
		if r.URL.Query().Get("cursor") == "" {
			w.Write([]byte(`{"data":[{"id":"` + volID + `","name":"a"}],"next_cursor":"c2"}`))
			return
		}
		w.Write([]byte(`{"data":[{"id":"x","name":"b"}],"next_cursor":null}`))
	})
	r := f.run(t, runOpts{env: map[string]string{"XVER_PROJECT": projID}}, "volume", "list")
	if r.code != 0 || !strings.Contains(r.stderr, "--cursor c2") {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}
	r = f.run(t, runOpts{env: map[string]string{"XVER_PROJECT": projID}}, "volume", "list", "--all", "-o", "json")
	if r.code != 0 || !strings.Contains(r.stdout, `"next_cursor": null`) || strings.Count(r.stdout, `"name"`) != 2 {
		t.Fatalf("--all: %s", r.stdout)
	}
}

func TestHelpJSONGolden(t *testing.T) {
	f := newFakeAPI(t)
	r := f.run(t, runOpts{}, "help", "--json")
	if r.code != 0 {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}
	golden := filepath.Join("testdata", "help.golden.json")
	if *update {
		os.MkdirAll("testdata", 0o755)
		os.WriteFile(golden, []byte(r.stdout), 0o644)
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/cli -update)", err)
	}
	if r.stdout != string(want) {
		t.Fatalf("help --json changed; if that is intended, run go test ./internal/cli -update and review the diff")
	}
}

func TestUnknownCommandIsUsage(t *testing.T) {
	f := newFakeAPI(t)
	if r := f.run(t, runOpts{}, "servr", "list"); r.code != exitcode.Usage {
		t.Fatalf("exit %d", r.code)
	}
	if r := f.run(t, runOpts{}, "server", "get"); r.code != exitcode.Usage {
		t.Fatalf("missing arg: exit %d", r.code)
	}
	if r := f.run(t, runOpts{}, "server", "list", "-o", "xml"); r.code != exitcode.Usage {
		t.Fatalf("bad output: exit %d", r.code)
	}
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"1.2.0", "1.1.9", true}, {"1.1.9", "1.2.0", false}, {"1.0.0", "1.0.0-rc.1", true}, {"1.0.0", "1.0.0", false}, {"0.1.0", "0.0.0-dev", true}} {
		if got := newer(c.a, c.b); got != c.want {
			t.Errorf("newer(%s, %s) = %v", c.a, c.b, got)
		}
	}
}

// Every operation the commands may call is in the pinned contract.
func TestContractCoversTheCommands(t *testing.T) {
	for _, call := range []string{
		"GET /v2/plans", "GET /v2/images", "GET /v2/pricing", "POST /v2/auth/device", "POST /v2/auth/device/token",
		"GET /v2/token", "DELETE /v2/token", "GET /v2/projects", "GET /v2/projects/x", "GET /v2/billing/balance",
		"GET /v2/servers", "POST /v2/servers", "GET /v2/servers/x", "PATCH /v2/servers/x", "DELETE /v2/servers/x",
		"POST /v2/servers/x/start", "POST /v2/servers/x/shutdown", "POST /v2/servers/x/reboot", "GET /v2/servers/x/resize-options",
		"POST /v2/servers/x/resize", "POST /v2/servers/x/password/reveal", "GET /v2/servers/x/backups", "POST /v2/servers/x/backups",
		"GET /v2/servers/x/backup-policy", "PUT /v2/servers/x/backup-policy", "GET /v2/backups/x", "DELETE /v2/backups/x",
		"POST /v2/backups/x/restore", "GET /v2/volumes", "POST /v2/volumes", "GET /v2/volumes/x", "PATCH /v2/volumes/x",
		"DELETE /v2/volumes/x", "POST /v2/volumes/x/attach", "POST /v2/volumes/x/detach", "GET /v2/ssh-keys", "POST /v2/ssh-keys",
		"GET /v2/ssh-keys/x", "DELETE /v2/ssh-keys/x", "GET /v2/operations", "GET /v2/operations/x", "GET /v2/audit-events",
		"GET /v2/reserved-ips/features", "GET /v2/reserved-ips", "POST /v2/reserved-ips", "GET /v2/reserved-ips/x", "DELETE /v2/reserved-ips/x",
		"POST /v2/reserved-ips/x/attach", "POST /v2/reserved-ips/x/move", "POST /v2/reserved-ips/x/detach", "GET /v2/reserved-ips/x/activity",
		"GET /v2/storage", "POST /v2/storage/enable", "PUT /v2/storage/cap", "GET /v2/storage/usage", "GET /v2/storage/buckets",
		"POST /v2/storage/buckets", "GET /v2/storage/buckets/x", "PATCH /v2/storage/buckets/x", "DELETE /v2/storage/buckets/x",
		"GET /v2/storage/buckets/x/cors", "PUT /v2/storage/buckets/x/cors", "GET /v2/storage/keys", "POST /v2/storage/keys",
		"GET /v2/storage/keys/x", "DELETE /v2/storage/keys/x", "GET /v2/tokens", "POST /v2/tokens", "DELETE /v2/tokens/x",
	} {
		m, p, _ := strings.Cut(call, " ")
		if !inContract(t, m, p) {
			t.Errorf("%s is not in the contract", call)
		}
	}
}

// With -o json a timeout still prints exactly one JSON document: the operation as it is.
func TestTimeoutPrintsOneDocument(t *testing.T) {
	f := newFakeAPI(t)
	f.on("GET /v2/operations/"+opID, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "15")
		w.Write([]byte(opJSON("running")))
	})
	r := f.run(t, runOpts{}, "operation", "wait", opID, "--timeout", "5s", "-o", "json")
	dec := json.NewDecoder(strings.NewReader(r.stdout))
	var first, second map[string]any
	if r.code != exitcode.Timeout || dec.Decode(&first) != nil || first["status"] != "running" || dec.Decode(&second) == nil {
		t.Fatalf("exit %d stdout %q", r.code, r.stdout)
	}
}

func TestSkillInstall(t *testing.T) {
	Skill = []byte("---\nname: xverctl\n---\nbody\n")
	t.Cleanup(func() { Skill = nil })
	f := newFakeAPI(t)
	dir := t.TempDir()
	if r := f.run(t, runOpts{}, "skill", "install", "--dir", dir); r.code != 0 {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "SKILL.md")); string(got) != string(Skill) {
		t.Fatalf("SKILL.md %q", got)
	}
	other := t.TempDir()
	os.WriteFile(filepath.Join(other, "SKILL.md"), []byte("---\nname: mine\n---\n"), 0o644)
	if r := f.run(t, runOpts{}, "skill", "install", "--dir", other); r.code != exitcode.Usage {
		t.Fatalf("someone else's skill: exit %d", r.code)
	}
	if r := f.run(t, runOpts{}, "skill", "install", "--dir", other, "--force"); r.code != 0 {
		t.Fatalf("--force: exit %d", r.code)
	}
}

// server create --wait on a new Windows server waits while its desktop in the browser is being prepared, then ends;
// --wait-desktop=false does not; a server without the desktop field ends at once.
func TestServerCreateWaitsForTheDesktop(t *testing.T) {
	f := newFakeAPI(t)
	f.json("POST /v2/servers", 202, `{"server":{"id":"`+srvID+`","hostname":"win-01"},"operation":`+opJSON("pending")+`}`)
	f.json("GET /v2/operations/"+opID, 200, opJSON("succeeded"))
	gets := 0
	f.on("GET /v2/servers/"+srvID, func(w http.ResponseWriter, r *http.Request) {
		gets++
		state, reason := "provisioning", "agent_provisioning"
		if gets >= 3 {
			state, reason = "ready", ""
		}
		w.Write([]byte(`{"id":"` + srvID + `","desktop":{"available":` + fmt.Sprint(state == "ready") + `,"reason":"` + reason + `","state":"` + state + `"}}`))
	})
	create := []string{"server", "create", "-p", projID, "--hostname", "win-01", "--plan", "g-2", "--image", "windows-server-2022", "--wait", "-o", "json"}
	if r := f.run(t, runOpts{}, create...); r.code != 0 || gets != 3 || !strings.Contains(r.stderr, "preparing its desktop") {
		t.Fatalf("exit %d after %d reads\n%s", r.code, gets, r.stderr)
	}
	gets = 0
	if r := f.run(t, runOpts{}, append(create, "--wait-desktop=false")...); r.code != 0 || gets != 0 {
		t.Fatalf("--wait-desktop=false: exit %d after %d reads", r.code, gets)
	}
	f.json("GET /v2/servers/"+srvID, 200, `{"id":"`+srvID+`"}`)
	if r := f.run(t, runOpts{}, create...); r.code != 0 {
		t.Fatalf("no desktop field: exit %d %s", r.code, r.stderr)
	}
	// Still preparing when --timeout is over: 9.
	f.json("GET /v2/servers/"+srvID, 200, `{"id":"`+srvID+`","desktop":{"available":false,"reason":"agent_provisioning","state":"provisioning"}}`)
	if r := f.run(t, runOpts{}, append(create, "--timeout", "3s")...); r.code != exitcode.Timeout {
		t.Fatalf("timeout: exit %d %s", r.code, r.stderr)
	}
}
