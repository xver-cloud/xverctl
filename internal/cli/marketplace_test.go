package cli

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/xver-cloud/xverctl/internal/exitcode"
)

const (
	instID  = "6d1c1d5e-3b0c-4a3a-8d0f-2f7f5f1f6b10"
	itemID  = "8d1c1d5e-3b0c-4a3a-8d0f-2f7f5f1f6b10"
	textID  = "f0b985b6de655826"
	n8nJSON = `{"slug":"n8n","name":"n8n","category":"ai-tools","targets":["cloud_server","container_app"],"installable":true,"price_from":{"plan":"s-2vcpu-4gb","monthly":"419.00","currency":"THB"},` +
		`"web":{"public_default":true,"port":5678},"remote":null,"terms":{"url":"https://n8n.io/terms","privacy":"","checked":"2026-11-27"},` +
		`"consent":{"text_id":"` + textID + `","kind":"","text":{"en":{"box":"I have read and accept the <terms>n8n terms</terms>","statement":"XVer is not the developer of n8n.","full":"You chose to install n8n."},"th":{"box":"ฉันยอมรับ","statement":"x","full":"y"}}}}`
)

func installJSON(status, appStatus string) string {
	return `{"id":"` + instID + `","ref":"6D1C1D5E","status":"` + status + `","target":"cloud_server","error":null,"project_id":"` + projID + `","server_id":"` + srvID +
		`","hostname":"n8n-01","plan":"s-2vcpu-4gb","ipv4":"198.51.100.10","apps":[{"id":"` + itemID + `","app":"n8n","name":"n8n","status":"` + appStatus +
		`","step":"","error":null,"secrets":[{"key":"admin-password","label":{"th":"","en":"Admin password"},"advanced":false}],"web":{"public":true,"domain":"","url":"https://198.51.100.10","allow":[]},"actions":[]}],"actions":[],"created_at":"2026-12-01T00:00:00Z"}`
}

func withCatalog(f *fakeAPI) {
	f.json("GET /v2/marketplace/apps/n8n", 200, n8nJSON)
	f.json("GET /v2/marketplace/apps", 200, `{"data":[`+n8nJSON+`],"categories":[],"max_apps":12}`)
}

// install sends the text_id of the terms with --accept-terms, finds the smallest plan, and --wait follows the
// install to its end; without a terminal and without --accept-terms nothing is sent.
func TestAppInstallAcceptsTheTermsAndWaits(t *testing.T) {
	f := newFakeAPI(t)
	withCatalog(f)
	f.json("POST /v2/marketplace/installs/check", 200, `{"can_install":true,"checks":[],"install_order":["n8n"],"min_plan":{"plan":"s-2vcpu-4gb","vcpu":2,"memory_mb":4096,"disk_gb":80},"warnings":[],"seconds":300,"price":null,"days_of_credit":30}`)
	f.json("POST /v2/marketplace/installs", 201, installJSON("creating", "waiting"))
	var polls atomic.Int32
	f.on("GET /v2/marketplace/installs/"+instID, func(w http.ResponseWriter, r *http.Request) {
		if polls.Add(1) < 3 {
			w.Write([]byte(installJSON("running", "installing")))
			return
		}
		w.Write([]byte(installJSON("succeeded", "installed")))
	})
	if r := f.run(t, runOpts{}, "app", "install", "n8n"); r.code != exitcode.Usage || !strings.Contains(r.stderr, "app terms n8n") {
		t.Fatalf("without --accept-terms: exit %d %s", r.code, r.stderr)
	}
	if len(f.sent("POST")) != 0 {
		t.Fatal("something was sent without the terms accepted")
	}
	r := f.run(t, runOpts{}, "app", "install", "n8n", "--accept-terms", "--domain", "n8n.example.com", "--wait", "-o", "json")
	var got map[string]any
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &got) != nil || got["status"] != "succeeded" || polls.Load() != 3 {
		t.Fatalf("exit %d polls %d stdout %s stderr %s", r.code, polls.Load(), r.stdout, r.stderr)
	}
	var body struct {
		Apps []struct {
			App         string         `json:"app"`
			AcceptTerms string         `json:"accept_terms"`
			Web         map[string]any `json:"web"`
		} `json:"apps"`
		Plan string `json:"plan"`
	}
	sent := f.sent("POST")
	last := sent[len(sent)-1]
	if json.Unmarshal(last.Body, &body) != nil || len(body.Apps) != 1 || body.Apps[0].AcceptTerms != textID || body.Plan != "s-2vcpu-4gb" ||
		body.Apps[0].Web["domain"] != "n8n.example.com" || last.Header.Get("Idempotency-Key") == "" || !strings.Contains(r.stderr, "n8n terms") {
		t.Fatalf("sent %s, stderr %s", last.Body, r.stderr)
	}
	// On a server: no plan; as a Container App: the target.
	withServers(f)
	if r := f.run(t, runOpts{}, "app", "install", "n8n", "--server", "web-01", "--terms", "n8n="+textID); r.code != 0 {
		t.Fatalf("on a server: exit %d %s", r.code, r.stderr)
	}
	sent = f.sent("POST")
	if b := string(sent[len(sent)-1].Body); !strings.Contains(b, `"server_id":"`+srvID+`"`) || strings.Contains(b, "plan") {
		t.Fatalf("on a server sent %s", b)
	}
	if r := f.run(t, runOpts{}, "app", "install", "n8n", "--container", "--accept-terms"); r.code != 0 {
		t.Fatalf("container: exit %d %s", r.code, r.stderr)
	}
	sent = f.sent("POST")
	if b := string(sent[len(sent)-1].Body); !strings.Contains(b, `"target":"container_app"`) {
		t.Fatalf("container sent %s", b)
	}
	if r := f.run(t, runOpts{}, "app", "install", "n8n", "--container", "--plan", "s-2vcpu-4gb", "--accept-terms"); r.code != exitcode.Usage {
		t.Fatalf("a plan for a Container App: exit %d", r.code)
	}
}

// A failed install ends with a non-zero code; uninstall asks first and has a dry run.
func TestInstallFailsAndUninstall(t *testing.T) {
	f := newFakeAPI(t)
	f.json("GET /v2/marketplace/installs/"+instID, 200, installJSON("failed", "failed"))
	if r := f.run(t, runOpts{}, "install", "wait", instID); r.code != exitcode.General || !strings.Contains(r.stderr, "install retry") {
		t.Fatalf("failed: exit %d %s", r.code, r.stderr)
	}
	f.json("DELETE /v2/marketplace/installs/"+instID, 202, installJSON("uninstalling", "installed"))
	if r := f.run(t, runOpts{}, "install", "uninstall", instID); r.code != exitcode.Confirm || len(f.sent("DELETE")) != 0 {
		t.Fatalf("without --yes: exit %d", r.code)
	}
	if r := f.run(t, runOpts{}, "install", "uninstall", instID, "--yes"); r.code != 0 {
		t.Fatalf("uninstall: exit %d %s", r.code, r.stderr)
	}
	cont := strings.Replace(installJSON("succeeded", "installed"), `"target":"cloud_server"`, `"target":"container_app","container":{"id":"01M8","name":"vaultwarden-x","url":"","status":"succeeded"}`, 1)
	f.json("GET /v2/marketplace/installs/"+instID, 200, cont)
	if r := f.run(t, runOpts{}, "install", "uninstall", instID, "--yes"); r.code != exitcode.Forbidden || !strings.Contains(r.stderr, "container delete vaultwarden-x") {
		t.Fatalf("a Container App: exit %d %s", r.code, r.stderr)
	}
	f.json("GET /v2/marketplace/installs", 200, `{"data":[`+installJSON("succeeded", "installed")+`],"next_cursor":null}`)
	f.json("POST /v2/marketplace/installs/"+instID+"/cancel", 200, installJSON("running", "skipped"))
	if r := f.run(t, runOpts{}, "install", "cancel", "6d1c1d5e"); r.code != 0 {
		t.Fatalf("cancel by ref: exit %d %s", r.code, r.stderr)
	}
}

// seal is the agent's side of a secret, as the console's tests do it.
func seal(t *testing.T, value string, reply []byte, aad string) string {
	t.Helper()
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := ecdh.X25519().NewPublicKey(reply)
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := eph.ECDH(pub)
	salt := append(append([]byte{}, eph.PublicKey().Bytes()...), reply...)
	k, _ := hkdf.Key(sha256.New, shared, salt, "xver-agent/seal/v1\x00secret.reveal", 32)
	block, _ := aes.NewCipher(k)
	gcm, _ := cipher.NewGCM(block)
	nonce := make([]byte, 12)
	rand.Read(nonce)
	out := append(append(eph.PublicKey().Bytes(), nonce...), gcm.Seal(nil, nonce, []byte(value), []byte(aad))...)
	return base64.StdEncoding.EncodeToString(out)
}

// secret makes a key for the request and opens what the server sealed to it; another AAD does not open.
func TestInstallSecretOpensTheSealedValue(t *testing.T) {
	f := newFakeAPI(t)
	f.json("GET /v2/marketplace/installs/"+instID, 200, installJSON("succeeded", "installed"))
	job := "0a1c1d5e-3b0c-4a3a-8d0f-2f7f5f1f6b10"
	wrongJob := false
	f.on("POST /v2/marketplace/installs/"+instID+"/apps/n8n/secrets/admin-password/reveal", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ReplyKey string `json:"reply_key"`
		}
		posts := f.sent("POST")
		_ = json.Unmarshal(posts[len(posts)-1].Body, &in)
		reply, err := base64.StdEncoding.DecodeString(in.ReplyKey)
		if err != nil || len(reply) != 32 {
			w.WriteHeader(422)
			return
		}
		sealedFor := job
		if wrongJob {
			sealedFor = "other"
		}
		aad := "xver-agent/secret/v1\x00" + sealedFor + "\x00" + instID + "\x00" + itemID + "\x00admin-password"
		w.Write([]byte(`{"install_id":"` + instID + `","item_id":"` + itemID + `","key":"admin-password","job_id":"` + job + `","sealed":"` + seal(t, "s3cret-Value", reply, aad) + `"}`))
	})
	r := f.run(t, runOpts{}, "install", "secret", instID, "n8n")
	if r.code != 0 || strings.TrimSpace(r.stdout) != "s3cret-Value" {
		t.Fatalf("exit %d stdout %q stderr %s", r.code, r.stdout, r.stderr)
	}
	wrongJob = true
	if r := f.run(t, runOpts{}, "install", "secret", instID, "n8n"); r.code == 0 || strings.Contains(r.stdout, "s3cret") {
		t.Fatalf("another AAD opened: exit %d %s", r.code, r.stdout)
	}
}
