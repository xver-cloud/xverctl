package cli

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/xver-cloud/xverctl/internal/exitcode"
)

const (
	n8nItem   = "5d1c3a4b-1111-4a6b-8c7d-9e0f1a2b3c4d"
	codexItem = "5d1c3a4b-2222-4a6b-8c7d-9e0f1a2b3c4d"
	termsItem = "5d1c3a4b-3333-4a6b-8c7d-9e0f1a2b3c4d"
	runID     = "7e2d4b5c-aaaa-4b7c-9d8e-0f1a2b3c4d5e"
)

func appRunJSON(status string, available bool) string {
	return `{"id":"` + runID + `","kind":"manual","status":"` + status + `","code":"","reason":null,"due_at":"2026-12-01T10:00:00Z","started_at":"2026-12-01T10:00:00Z",` +
		`"finished_at":"2026-12-01T10:05:00Z","snapshot":{"status":"ready","backup_id":"0c1d2e3f-4a5b-4c6d-8e7f-0a1b2c3d4e5f","taken_at":"2026-12-01T10:01:00Z",` +
		`"expires_at":"2026-12-08T10:01:00Z","kept":false},"rollback":{"status":"none","code":"","at":null,"available":` + map[bool]string{true: "true", false: "false"}[available] +
		`,"blocked_by":` + map[bool]string{true: "null", false: `{"code":"rollback_later_changes","detail":"An app was installed after the snapshot."}`}[available] +
		`},"items":[{"item_id":"` + n8nItem + `","app":"n8n","name":"n8n","from":"1.70.0","to":"1.71.2","reason":"minor","status":"updated","code":""}],"actions":["rollback","keep"]}`
}

func serverAppsJSON(runs ...string) string {
	return `{"window":{"weekday":"sun","hour":3,"timezone":"Asia/Bangkok","next_at":"2026-12-06T20:00:00Z"},"invite":true,"apps":[` +
		`{"item_id":"` + n8nItem + `","install_id":"` + n8nItem + `","app":"n8n","name":"n8n","version":"1.70.0","managed":"xver","auto_update":true,` +
		`"available":{"version":"1.71.2","kind":"security","consent_required":false,"terms_url":""},"advisories":[{"id":"GHSA-1","aliases":[],"summary":"x","severity":"medium","score":5,"url":"u","fixed_in":null},` +
		`{"id":"GHSA-2","aliases":[],"summary":"y","severity":"critical","score":9.8,"url":"u","fixed_in":"1.71.2"}],"skipped_version":null,"actions":["update","auto"]},` +
		`{"item_id":"` + codexItem + `","install_id":"` + codexItem + `","app":"codex","name":"Codex","version":"0.9.0","managed":"self","auto_update":false,"available":null,"advisories":[],"skipped_version":null,"actions":[]},` +
		`{"item_id":"` + termsItem + `","install_id":"` + termsItem + `","app":"plane","name":"Plane","version":"1.0.0","managed":"xver","auto_update":false,` +
		`"available":{"version":"2.0.0","kind":"major","consent_required":true,"terms_url":"https://example.test/terms"},"advisories":[],"skipped_version":null,"actions":["update","auto"]}` +
		`],"runs":[` + strings.Join(runs, ",") + `]}`
}

// The table: versions, the newer release and its kind, auto, the advisories with the worst; then the
// window and the latest run. -o json is the document as the API sent it.
func TestServerAppsList(t *testing.T) {
	f := newFakeAPI(t)
	withServers(f)
	f.json("GET /v2/servers/"+srvID+"/apps", 200, serverAppsJSON(appRunJSON("succeeded", true)))
	r := f.run(t, runOpts{}, "server", "apps", "web-01")
	if r.code != 0 {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}
	for _, want := range []string{"APP", "ADVISORIES", "n8n", "1.71.2", "security", "2 (critical)", "self-updating", "major (new terms)",
		"Update window: Sunday 03:00 Asia/Bangkok (next 2026-12-06T20:00:00Z)", "Latest run: " + runID + " manual succeeded", "n8n 1.70.0→1.71.2 updated", "can be rolled back"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("table lacks %q:\n%s", want, r.stdout)
		}
	}
	if !strings.Contains(r.stderr, "server apps auto web-01 <app> on") {
		t.Errorf("no invitation: %s", r.stderr)
	}
	j := f.run(t, runOpts{}, "server", "apps", srvID, "-o", "json")
	var doc map[string]any
	if j.code != 0 || json.Unmarshal([]byte(j.stdout), &doc) != nil || len(doc["apps"].([]any)) != 3 || doc["window"].(map[string]any)["weekday"] != "sun" {
		t.Fatalf("json: exit %d %s", j.code, j.stdout)
	}
	f.json("GET /v2/servers/"+srvID+"/apps", 404, `{"type":"t","title":"x","status":404,"code":"app_updates_not_enabled","request_id":"r"}`)
	if r := f.run(t, runOpts{}, "server", "apps", srvID); r.code != exitcode.NotFound {
		t.Fatalf("closed: exit %d", r.code)
	}
}

// update without apps sends every app with a newer release but those with new terms; with apps, the ones
// named (slug or ID); --wait follows the run.
func TestServerAppsUpdate(t *testing.T) {
	f := newFakeAPI(t)
	withServers(f)
	var reads atomic.Int32
	f.on("GET /v2/servers/"+srvID+"/apps", func(w http.ResponseWriter, r *http.Request) {
		status := "succeeded"
		if reads.Add(1) == 2 {
			status = "updating"
		}
		w.Write([]byte(serverAppsJSON(appRunJSON(status, true))))
	})
	f.json("POST /v2/servers/"+srvID+"/app-updates", 202, appRunJSON("snapshotting", false))
	r := f.run(t, runOpts{}, "server", "apps", "update", "web-01", "--idempotency-key", "ci-update-0000001", "--wait", "-o", "json")
	if r.code != 0 || !strings.Contains(r.stdout, `"status": "succeeded"`) || !strings.Contains(r.stderr, "plane 2.0.0 has new terms") {
		t.Fatalf("update all: exit %d %s %s", r.code, r.stdout, r.stderr)
	}
	sent := f.sent("POST")
	if len(sent) != 1 || string(sent[0].Body) != `{"apps":["`+n8nItem+`"]}` || sent[0].Header.Get("Idempotency-Key") != "ci-update-0000001" {
		t.Fatalf("sent %s %v", sent[0].Body, sent[0].Header)
	}
	if r := f.run(t, runOpts{}, "server", "apps", "update", "web-01", "plane", termsItem); r.code != 0 {
		t.Fatalf("named: exit %d %s", r.code, r.stderr)
	}
	if sent := f.sent("POST"); string(sent[1].Body) != `{"apps":["`+termsItem+`"]}` {
		t.Fatalf("named sent %s", sent[1].Body)
	}
	if r := f.run(t, runOpts{}, "server", "apps", "update", "web-01", "nope"); r.code != exitcode.NotFound || len(f.sent("POST")) != 2 {
		t.Fatalf("unknown app: exit %d", r.code)
	}
	f.json("POST /v2/servers/"+srvID+"/app-updates", 422, `{"type":"t","title":"x","status":422,"code":"consent_required","detail":"plane","action_url":"https://my.xver.cloud/compute/servers/7/apps","request_id":"r"}`)
	if r := f.run(t, runOpts{}, "server", "apps", "update", "web-01", "plane"); r.code != exitcode.Usage || !strings.Contains(r.stderr, "https://my.xver.cloud/compute/servers/7/apps") {
		t.Fatalf("consent: exit %d %s", r.code, r.stderr)
	}
}

func TestServerAppsSettings(t *testing.T) {
	f := newFakeAPI(t)
	withServers(f)
	f.json("GET /v2/servers/"+srvID+"/apps", 200, serverAppsJSON())
	f.json("PATCH /v2/servers/"+srvID+"/apps/"+n8nItem, 200, `{"item_id":"`+n8nItem+`","auto_update":false}`)
	f.json("PUT /v2/servers/"+srvID+"/app-update-window", 200, `{"weekday":"mon","hour":4,"timezone":"Asia/Bangkok","next_at":"2026-12-07T21:00:00Z"}`)
	f.json("POST /v2/servers/"+srvID+"/app-updates/"+runID+"/skip", 200, appRunJSON("cancelled", false))
	f.json("PUT /v2/servers/"+srvID+"/app-updates/"+runID+"/snapshot", 200, appRunJSON("succeeded", true))

	if r := f.run(t, runOpts{}, "server", "apps", "auto", "web-01", "n8n", "off", "-o", "json"); r.code != 0 {
		t.Fatalf("auto: exit %d %s", r.code, r.stderr)
	}
	if r := f.run(t, runOpts{}, "server", "apps", "auto", "web-01", "n8n", "maybe"); r.code != exitcode.Usage {
		t.Fatalf("auto maybe: exit %d", r.code)
	}
	if r := f.run(t, runOpts{}, "server", "apps", "window", "web-01", "--day", "Monday", "--hour", "4"); r.code != 0 {
		t.Fatalf("window: exit %d %s", r.code, r.stderr)
	}
	for _, args := range [][]string{{"--day", "someday", "--hour", "4"}, {"--day", "sun", "--hour", "24"}, {"--hour", "4"}} {
		if r := f.run(t, runOpts{}, append([]string{"server", "apps", "window", "web-01"}, args...)...); r.code != exitcode.Usage {
			t.Fatalf("window %v: exit %d", args, r.code)
		}
	}
	if r := f.run(t, runOpts{}, "server", "apps", "skip", "web-01", runID); r.code != 0 {
		t.Fatalf("skip: exit %d %s", r.code, r.stderr)
	}
	if r := f.run(t, runOpts{}, "server", "apps", "keep", "web-01", runID, "--off"); r.code != 0 {
		t.Fatalf("keep: exit %d %s", r.code, r.stderr)
	}
	bodies := map[string]string{}
	for _, s := range f.sent("") {
		if s.Method != http.MethodGet {
			bodies[s.Method+" "+s.Path] = string(s.Body)
		}
	}
	for route, want := range map[string]string{
		"PATCH /v2/servers/" + srvID + "/apps/" + n8nItem:                  `{"auto_update":false}`,
		"PUT /v2/servers/" + srvID + "/app-update-window":                  `{"hour":4,"weekday":"mon"}`,
		"POST /v2/servers/" + srvID + "/app-updates/" + runID + "/skip":    ``,
		"PUT /v2/servers/" + srvID + "/app-updates/" + runID + "/snapshot": `{"keep":false}`,
	} {
		if got, ok := bodies[route]; !ok || got != want {
			t.Errorf("%s sent %q, want %q", route, got, want)
		}
	}
}

// rollback asks for the hostname, says what is lost, refuses a run that cannot be rolled back before
// any request, and stops without a terminal.
func TestServerAppsRollbackAsks(t *testing.T) {
	f := newFakeAPI(t)
	withServers(f)
	f.json("GET /v2/servers/"+srvID+"/apps", 200, serverAppsJSON(appRunJSON("succeeded", true)))
	f.json("POST /v2/servers/"+srvID+"/app-updates/"+runID+"/rollback", 202, appRunJSON("succeeded", false))
	if r := f.run(t, runOpts{}, "server", "apps", "rollback", "web-01", runID); r.code != exitcode.Confirm || len(f.sent("POST")) != 0 {
		t.Fatalf("no terminal: exit %d", r.code)
	}
	if r := f.run(t, runOpts{tty: true, stdin: "web-02\n"}, "server", "apps", "rollback", "web-01", runID); r.code != exitcode.Confirm || len(f.sent("POST")) != 0 {
		t.Fatalf("wrong name: exit %d", r.code)
	}
	r := f.run(t, runOpts{tty: true, stdin: "web-01\n"}, "server", "apps", "rollback", "web-01", runID)
	if r.code != 0 || len(f.sent("POST")) != 1 || !strings.Contains(r.stderr, "2026-12-01T10:01:00Z: everything written since is lost") {
		t.Fatalf("right name: exit %d %s", r.code, r.stderr)
	}
	if r := f.run(t, runOpts{}, "server", "apps", "rollback", "web-01", runID, "--yes", "-o", "json"); r.code != 0 || len(f.sent("POST")) != 2 {
		t.Fatalf("--yes: exit %d %s", r.code, r.stderr)
	}
	f.json("GET /v2/servers/"+srvID+"/apps", 200, serverAppsJSON(appRunJSON("succeeded", false)))
	if r := f.run(t, runOpts{}, "server", "apps", "rollback", "web-01", runID, "--yes"); r.code != exitcode.Conflict || len(f.sent("POST")) != 2 ||
		!strings.Contains(r.stderr, "rollback_later_changes") {
		t.Fatalf("blocked: exit %d %s", r.code, r.stderr)
	}
}
