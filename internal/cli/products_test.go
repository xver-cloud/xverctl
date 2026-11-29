package cli

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/xver-cloud/xverctl/internal/exitcode"
)

const rip = "203.0.113.7"

func ripJSON(status, server string) string {
	att := "null"
	if server != "" {
		att = `{"server_id":"` + server + `","server_name":"web-01","role":"reserved","status":"` + status + `","guest":"configured"}`
	}
	return `{"address":"` + rip + `","project_id":"` + projID + `","location":"bkk1","status":"` + status + `","billed":` + map[bool]string{true: "true", false: "false"}[server == ""] +
		`,"attachment":` + att + `,"price":{"currency":"THB","hourly":"0.082192","monthly_max":"60.00"},"access":"delete","unpaid_since":null,"release_at":null,"created_at":"2026-11-29T00:00:00Z"}`
}

// attach --wait polls until the address is on the server; move sends the server; a bad address is refused
// before any request.
func TestReservedIPAttachWaits(t *testing.T) {
	f := newFakeAPI(t)
	withServers(f)
	var polls atomic.Int32
	f.on("POST /v2/reserved-ips/"+rip+"/attach", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(202)
		w.Write([]byte(ripJSON("attaching", srvID)))
	})
	f.on("GET /v2/reserved-ips/"+rip, func(w http.ResponseWriter, r *http.Request) {
		if polls.Add(1) < 3 {
			w.Write([]byte(ripJSON("attaching", srvID)))
			return
		}
		w.Write([]byte(ripJSON("attached", srvID)))
	})
	r := f.run(t, runOpts{}, "reserved-ip", "attach", rip, "--server", "web-01", "--wait", "-o", "json")
	var got map[string]any
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &got) != nil || got["status"] != "attached" || polls.Load() != 3 {
		t.Fatalf("exit %d polls %d stdout %s stderr %s", r.code, polls.Load(), r.stdout, r.stderr)
	}
	sent := f.sent("POST")
	if len(sent) != 1 || !strings.Contains(string(sent[0].Body), `"server_id":"`+srvID+`"`) {
		t.Fatalf("sent %+v", sent)
	}
	if r := f.run(t, runOpts{}, "reserved-ip", "attach", "web-01", "--server", "web-01"); r.code != exitcode.Usage {
		t.Fatalf("a hostname as the address: exit %d", r.code)
	}
	f.json("POST /v2/reserved-ips/"+rip+"/move", 409, `{"type":"t","title":"x","status":409,"code":"reserved_ip_not_attached","request_id":"r"}`)
	if r := f.run(t, runOpts{}, "reserved-ip", "move", rip, "--server", srvID); r.code != exitcode.Conflict {
		t.Fatalf("move unassigned: exit %d %s", r.code, r.stderr)
	}
	f.json("POST /v2/reserved-ips/"+rip+"/detach", 409, `{"type":"t","title":"x","status":409,"code":"reserved_ip_busy","request_id":"r"}`)
	if r := f.run(t, runOpts{}, "reserved-ip", "detach", rip); r.code != exitcode.Conflict {
		t.Fatalf("busy: exit %d", r.code)
	}
	f.json("GET /v2/reserved-ips/"+rip+"/activity", 200, `{"data":[{"type":"reserved_ip.attach","description":"ผูก Reserved IP 203.0.113.7 กับเซิร์ฟเวอร์ web-01","created_at":"2026-11-29T00:00:00Z"}],"next_cursor":null}`)
	if r := f.run(t, runOpts{}, "reserved-ip", "activity", rip, "-o", "json"); r.code != 0 || !strings.Contains(r.stdout, "reserved_ip.attach") {
		t.Fatalf("activity: exit %d %s", r.code, r.stdout)
	}
	f.json("GET /v2/reserved-ips", 404, `{"type":"t","title":"x","status":404,"code":"reserved_ip_not_enabled","request_id":"r"}`)
	if r := f.run(t, runOpts{}, "reserved-ip", "list", "-p", projID); r.code != exitcode.NotFound {
		t.Fatalf("not in the beta: exit %d", r.code)
	}
}

// release asks for the address to be typed; --yes does not.
func TestReservedIPReleaseAsks(t *testing.T) {
	f := newFakeAPI(t)
	f.json("GET /v2/reserved-ips/"+rip, 200, ripJSON("unassigned", ""))
	f.on("DELETE /v2/reserved-ips/"+rip, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	if r := f.run(t, runOpts{tty: true, stdin: "203.0.113.8\n"}, "reserved-ip", "delete", rip); r.code != exitcode.Confirm || len(f.sent("DELETE")) != 0 {
		t.Fatalf("wrong answer: exit %d deletes %d", r.code, len(f.sent("DELETE")))
	}
	if r := f.run(t, runOpts{tty: true, stdin: rip + "\n"}, "reserved-ip", "delete", rip); r.code != 0 || len(f.sent("DELETE")) != 1 {
		t.Fatalf("right answer: exit %d %s", r.code, r.stderr)
	}
	if r := f.run(t, runOpts{}, "reserved-ip", "release", rip); r.code != exitcode.Confirm {
		t.Fatalf("no terminal: exit %d", r.code)
	}
}

// server delete --keep-ip sends keep_ip on the dry run and on the deletion; create sends reserved_ip.
func TestServerKeepsAndTakesAReservedIP(t *testing.T) {
	f := newFakeAPI(t)
	withServers(f)
	f.on("DELETE /v2/servers/"+srvID, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("dry_run") == "true" {
			w.Write([]byte(dryRunJSON(true, rip+" becomes a Reserved IP of the project.")))
			return
		}
		w.WriteHeader(202)
		w.Write([]byte(`{"operation":` + opJSON("pending") + `,"reserved_ip":` + ripJSON("attached", srvID) + `}`))
	})
	if r := f.run(t, runOpts{}, "server", "delete", "web-01", "--keep-ip", "--dry-run"); r.code != 0 {
		t.Fatalf("dry run: exit %d %s", r.code, r.stderr)
	}
	r := f.run(t, runOpts{}, "server", "delete", "web-01", "--keep-ip", "--yes", "-o", "json")
	if r.code != 0 || !strings.Contains(r.stdout, `"reserved_ip"`) {
		t.Fatalf("delete: exit %d %s %s", r.code, r.stdout, r.stderr)
	}
	for _, d := range f.sent("DELETE") {
		if d.Query["keep_ip"] == nil || d.Query["keep_ip"][0] != "true" {
			t.Fatalf("keep_ip missing: %v", d.Query)
		}
	}
	f.on("POST /v2/servers", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(202)
		w.Write([]byte(`{"server":{"id":"` + srvID + `"},"operation":` + opJSON("pending") + `}`))
	})
	if r := f.run(t, runOpts{}, "server", "create", "-p", projID, "--hostname", "web-09", "--plan", "g-2", "--image", "ubuntu-24-04-lts", "--reserved-ip", rip); r.code != 0 {
		t.Fatalf("create: exit %d %s", r.code, r.stderr)
	}
	posts := f.sent("POST")
	if body := string(posts[len(posts)-1].Body); !strings.Contains(body, `"reserved_ip":"`+rip+`"`) {
		t.Fatalf("create sent %s", body)
	}
}

const storageJSON = `{"enabled":true,"beta":true,"eligible":true,"reason":null,"endpoint":"https://bkk1.xverstorage.com","region":"bkk1","public_url_template":"https://{bucket}.bkk1.xverstorage.com","pricing":{"gb_monthly":"0.50","free_gb":10},"limits":{"max_buckets":100,"max_keys":50,"max_upload_bytes":5368709120,"min_cap_bytes":1073741824},"tenant":null}`

// key create --format prints a configuration with the secret once; key config fills the secret from a file
// and never asks the API for it.
func TestStorageKeyConfig(t *testing.T) {
	f := newFakeAPI(t)
	f.json("GET /v2/storage", 200, storageJSON)
	f.json("POST /v2/storage/keys", 201, `{"access_key_id":"XVKTEST1","secret_access_key":"s3cr3t-value","name":"backup","permission":"read_write","all_buckets":false,"buckets":["qa"],"endpoint":"https://bkk1.xverstorage.com","region":"bkk1","created_at":"2026-11-29T00:00:00Z"}`)
	f.json("GET /v2/storage/keys/XVKTEST1", 200, `{"access_key_id":"XVKTEST1","name":"backup","permission":"read_write","all_buckets":false,"buckets":["qa"],"created_at":"2026-11-29T00:00:00Z"}`)

	r := f.run(t, runOpts{}, "storage", "key", "create", "--name", "backup", "--bucket", "qa", "--format", "rclone", "--profile-name", "xv")
	if r.code != 0 || !strings.Contains(r.stdout, "[xv]\ntype = s3\nprovider = Other\naccess_key_id = XVKTEST1\nsecret_access_key = s3cr3t-value\nendpoint = https://bkk1.xverstorage.com\nregion = bkk1\nforce_path_style = true\nno_check_bucket = true") {
		t.Fatalf("exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	if body := string(f.sent("POST")[0].Body); !strings.Contains(body, `"buckets":["qa"]`) || !strings.Contains(body, `"permission":"read_write"`) {
		t.Fatalf("sent %s", body)
	}
	if k := f.sent("POST")[0].Header.Get("Idempotency-Key"); len(k) < 16 {
		t.Fatalf("key create without an Idempotency-Key: %q", k)
	}
	if r := f.run(t, runOpts{}, "storage", "key", "create", "--name", "x"); r.code != exitcode.Usage {
		t.Fatalf("no bucket: exit %d", r.code)
	}

	secret := filepath.Join(t.TempDir(), "secret")
	os.WriteFile(secret, []byte("s3cr3t-value\n"), 0o600)
	r = f.run(t, runOpts{}, "storage", "key", "config", "XVKTEST1", "--format", "aws", "--secret-file", secret)
	want := "[profile xver]\nregion = bkk1\nendpoint_url = https://bkk1.xverstorage.com\naws_access_key_id = XVKTEST1\naws_secret_access_key = s3cr3t-value\ns3 =\n  addressing_style = path\n"
	if r.code != 0 || !strings.Contains(r.stdout, want) {
		t.Fatalf("aws: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	r = f.run(t, runOpts{}, "storage", "key", "config", "XVKTEST1", "--format", "env")
	if r.code != 0 || !strings.Contains(r.stdout, "export AWS_SECRET_ACCESS_KEY=<secret shown when the key was created>") || !strings.Contains(r.stderr, "No secret given") {
		t.Fatalf("env without a secret: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	if r := f.run(t, runOpts{}, "storage", "key", "config", "XVKTEST1", "--format", "s3cmd"); r.code != exitcode.Usage {
		t.Fatalf("unknown format: exit %d", r.code)
	}
}

// Buckets: create --public makes it public, cors set sends the rule, delete --force asks for the name.
func TestStorageBuckets(t *testing.T) {
	f := newFakeAPI(t)
	bucket := `{"name":"qa","public":true,"public_url":"https://qa.bkk1.xverstorage.com","size_bytes":0,"object_count":0,"created_at":"2026-11-29T00:00:00Z"}`
	f.json("POST /v2/storage/buckets", 201, strings.Replace(bucket, `"public":true`, `"public":false`, 1))
	f.json("PATCH /v2/storage/buckets/qa", 200, bucket)
	f.json("GET /v2/storage/buckets/qa", 200, bucket)
	f.json("PUT /v2/storage/buckets/qa/cors", 200, `{"rules":[]}`)
	f.on("DELETE /v2/storage/buckets/qa", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	if r := f.run(t, runOpts{}, "storage", "bucket", "create", "qa", "--public", "-o", "json"); r.code != 0 || !strings.Contains(r.stdout, `"public": true`) {
		t.Fatalf("create: exit %d %s", r.code, r.stdout)
	}
	if r := f.run(t, runOpts{}, "storage", "bucket", "cors", "set", "qa", "--origin", "https://example.com", "--method", "GET", "--max-age", "600"); r.code != 0 {
		t.Fatalf("cors: exit %d %s", r.code, r.stderr)
	}
	puts := f.sent("PUT")
	if body := string(puts[0].Body); body != `{"rules":[{"allowed_methods":["GET"],"allowed_origins":["https://example.com"],"max_age_seconds":600}]}` {
		t.Fatalf("cors sent %s", body)
	}
	if r := f.run(t, runOpts{tty: true, stdin: "qa\n"}, "storage", "bucket", "delete", "qa", "--force"); r.code != 0 {
		t.Fatalf("delete: exit %d %s", r.code, r.stderr)
	}
	if d := f.sent("DELETE"); len(d) != 1 || d[0].Query["force"][0] != "true" {
		t.Fatalf("deletes %+v", d)
	}
	if n, err := parseSize("50GiB"); err != nil || n != 50<<30 {
		t.Fatalf("parseSize %d %v", n, err)
	}
}
