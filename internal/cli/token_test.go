package cli

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/xver-cloud/xverctl/internal/exitcode"
)

const (
	tokID     = "7b0c2f4e-8a3d-4c55-9e61-2f1a0b9c8d7e"
	tokS3Key  = "XVT5WYIDXBLA5ZOFBXMR"
	tokS3JSON = `{"access_key_id":"` + tokS3Key + `","access":"read_write","active":true,"endpoint":"https://bkk1.xverstorage.com","region":"bkk1","last_used_at":null}`
	// otherToken is a second well-formed token, for --token-stdin.
	otherToken = "xver_pat_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb4BgWWd"
)

func tokenWithS3(s3 string, scopes string) string {
	return `{"id":"` + tokID + `","name":"backup","kind":"personal","display_prefix":"xver_pat_aaaa","scopes":[` + scopes + `],"project_ids":["` + projID + `"],"expires_at":"2099-01-01T00:00:00Z","created_at":"2026-11-30T00:00:00Z","last_used_at":null,"storage_all_buckets":false,"storage_buckets":["my-backups"],"s3":` + s3 + `}`
}

// The secret of a token's S3 key is HMAC-SHA256(key = token, message = "xver-s3-secret-v1"), first
// 40 hex characters: the same as the API derives.
func TestS3Secret(t *testing.T) {
	for token, want := range map[string]string{
		// The vector of xver-api (internal/pkg/apitoken/s3.go).
		"xver_pat_0123456789ABCDEFGHIJKLMNOPQRSTUV000000": "97bde20bb87e2099f6ee44647cd68b87bb7e3133",
		testToken:  "3b737b44ea646f85d1f909748d263e33df3c2938",
		otherToken: "9aa0fe74c76ddcc82724a09eda2ad9fd0f7703fd",
	} {
		m := hmac.New(sha256.New, []byte(token))
		m.Write([]byte("xver-s3-secret-v1"))
		if computed := hex.EncodeToString(m.Sum(nil))[:40]; computed != want {
			t.Fatalf("vector of %s: %s != %s", token, computed, want)
		}
		if got := s3Secret(token); got != want {
			t.Errorf("s3Secret(%s) = %s, want %s", token, got, want)
		}
	}
}

func TestTokenCreate(t *testing.T) {
	f := newFakeAPI(t)
	created := strings.Replace(tokenWithS3(strings.Replace(tokS3JSON, `"active":true`, `"active":true,"secret_access_key":"0123456789abcdef0123456789abcdef01234567"`, 1), `"storage:manage"`),
		`"id":`, `"token":"`+otherToken+`","id":`, 1)
	f.json("POST /v2/tokens", 201, created)

	r := f.run(t, runOpts{}, "token", "create", "--name", "backup", "--storage", "write", "--bucket", "my-backups", "--expires-in-days", "90")
	if r.code != 0 {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}
	for _, want := range []string{"Token:             " + otherToken, "S3 credentials", "Access Key ID:     " + tokS3Key,
		"Secret Access Key: 0123456789abcdef0123456789abcdef01234567", "Endpoint:          https://bkk1.xverstorage.com", "Region:            bkk1",
		"Access:            read and write, buckets: my-backups"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout lacks %q\n%s", want, r.stdout)
		}
	}
	if !strings.Contains(r.stderr, "shown only now") || strings.Contains(r.stderr, "0123456789abcdef") {
		t.Fatalf("stderr %q", r.stderr)
	}
	var body map[string]any
	json.Unmarshal(f.sent("POST")[0].Body, &body)
	if b, _ := json.Marshal(body); string(b) != `{"expires_in_days":90,"name":"backup","scopes":["storage:manage"],"storage_buckets":["my-backups"]}` {
		t.Fatalf("sent %s", b)
	}

	if r := f.run(t, runOpts{}, "token", "create", "--name", "ci", "--scope", "servers:read", "--storage", "read", "-o", "json"); r.code != 0 || !strings.Contains(r.stdout, `"secret_access_key"`) {
		t.Fatalf("json: exit %d %s", r.code, r.stdout)
	}
	json.Unmarshal(f.sent("POST")[1].Body, &body)
	if b, _ := json.Marshal(body); string(b) != `{"expires_in_days":30,"name":"ci","scopes":["servers:read","storage:read"],"storage_buckets":null}` {
		t.Fatalf("sent %s", b)
	}
	for _, args := range [][]string{
		{"--name", "x"}, // no scope
		{"--name", "x", "--scope", "servers:read", "--bucket", "b"}, // --bucket without --storage
		{"--name", "x", "--storage", "delete"},
		{"--name", "x", "--storage", "read", "--expires-in-days", "14"},
	} {
		if r := f.run(t, runOpts{}, append([]string{"token", "create"}, args...)...); r.code != exitcode.Usage {
			t.Errorf("%v: exit %d", args, r.code)
		}
	}
	if n := len(f.sent("POST")); n != 2 {
		t.Fatalf("%d creates sent", n)
	}
}

func TestTokenShowListRevoke(t *testing.T) {
	f := newFakeAPI(t)
	f.json("GET /v2/token", 200, tokenWithS3(tokS3JSON, `"storage:manage"`))
	r := f.run(t, runOpts{}, "token", "show")
	if r.code != 0 || !strings.Contains(r.stdout, "Storage:     read and write, buckets: my-backups") || !strings.Contains(r.stdout, "S3 key:      "+tokS3Key+" (active)") {
		t.Fatalf("show: exit %d\n%s", r.code, r.stdout)
	}

	list := `{"data":[` + tokenWithS3(tokS3JSON, `"storage:manage"`) + `],"next_cursor":null}`
	f.json("GET /v2/tokens", 200, list)
	if r := f.run(t, runOpts{}, "token", "list"); r.code != 0 || !strings.Contains(r.stdout, tokS3Key) || !strings.Contains(r.stdout, "read_write") {
		t.Fatalf("list: exit %d\n%s", r.code, r.stdout)
	}
	f.on("DELETE /v2/tokens/"+tokID, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	if r := f.run(t, runOpts{}, "token", "revoke", "backup"); r.code != exitcode.Confirm || len(f.sent("DELETE")) != 0 {
		t.Fatalf("no terminal: exit %d", r.code)
	}
	if r := f.run(t, runOpts{tty: true, stdin: "nope\n"}, "token", "revoke", "backup"); r.code != exitcode.Confirm || len(f.sent("DELETE")) != 0 {
		t.Fatalf("wrong name: exit %d", r.code)
	}
	if r := f.run(t, runOpts{tty: true, stdin: "backup\n"}, "token", "revoke", "backup"); r.code != 0 || len(f.sent("DELETE")) != 1 {
		t.Fatalf("revoke: exit %d %s", r.code, r.stderr)
	}
	if r := f.run(t, runOpts{}, "token", "revoke", "missing", "--yes"); r.code != exitcode.NotFound {
		t.Fatalf("missing: exit %d", r.code)
	}
	gets := len(f.sent("GET"))
	if r := f.run(t, runOpts{}, "token", "revoke", tokID, "--yes"); r.code != 0 || len(f.sent("DELETE")) != 2 || len(f.sent("GET")) != gets {
		t.Fatalf("--yes by ID: exit %d", r.code)
	}
}

// storage key config writes the S3 key of the token: the Access Key ID from the API, the secret derived
// on this computer.
func TestStorageKeyConfig(t *testing.T) {
	f := newFakeAPI(t)
	f.json("GET /v2/token", 200, tokenWithS3(tokS3JSON, `"storage:manage"`))

	r := f.run(t, runOpts{}, "storage", "key", "config", "--format", "rclone", "--profile-name", "xv")
	want := "[xv]\ntype = s3\nprovider = Other\naccess_key_id = " + tokS3Key + "\nsecret_access_key = " + s3Secret(testToken) + "\nendpoint = https://bkk1.xverstorage.com\nregion = bkk1\nforce_path_style = true\nno_check_bucket = true\n"
	if r.code != 0 || !strings.Contains(r.stdout, want) {
		t.Fatalf("rclone: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	r = f.run(t, runOpts{}, "storage", "key", "config", "--format", "aws")
	if r.code != 0 || !strings.Contains(r.stdout, "[profile xver]\nregion = bkk1\nendpoint_url = https://bkk1.xverstorage.com\naws_access_key_id = "+tokS3Key+"\naws_secret_access_key = "+s3Secret(testToken)+"\ns3 =\n  addressing_style = path\n") ||
		!strings.Contains(r.stdout, "--endpoint-url https://bkk1.xverstorage.com --region bkk1") {
		t.Fatalf("aws: exit %d\n%s", r.code, r.stdout)
	}

	// --token-stdin: the token read is sent and the secret derived from it.
	r = f.run(t, runOpts{stdin: otherToken + "\n"}, "storage", "key", "config", "--format", "env", "--token-stdin")
	for _, want := range []string{"export AWS_ACCESS_KEY_ID=" + tokS3Key, "export AWS_SECRET_ACCESS_KEY=" + s3Secret(otherToken), "export AWS_ENDPOINT_URL=https://bkk1.xverstorage.com", "export AWS_REGION=bkk1"} {
		if r.code != 0 || !strings.Contains(r.stdout, want) {
			t.Fatalf("env lacks %q: exit %d\n%s\n%s", want, r.code, r.stdout, r.stderr)
		}
	}
	gets := f.sent("GET")
	if auth := gets[len(gets)-1].Header.Get("Authorization"); auth != "Bearer "+otherToken {
		t.Fatalf("--token-stdin sent %q", auth)
	}

	// The old argument: the token's own key ID is accepted with a note, any other is explained.
	if r := f.run(t, runOpts{}, "storage", "key", "config", tokS3Key, "--format", "env"); r.code != 0 || !strings.Contains(r.stderr, "no longer needed") {
		t.Fatalf("own key ID: exit %d %s", r.code, r.stderr)
	}
	if r := f.run(t, runOpts{}, "storage", "key", "config", "XVKOLD1", "--format", "env"); r.code != exitcode.Usage || !strings.Contains(r.stderr, "token create") || r.stdout != "" {
		t.Fatalf("legacy key ID: exit %d %s", r.code, r.stderr)
	}
	if r := f.run(t, runOpts{}, "storage", "key", "config", "--format", "s3cmd"); r.code != exitcode.Usage {
		t.Fatalf("unknown format: exit %d", r.code)
	}

	// No S3 key: a clear error pointing to token create.
	for _, tok := range []string{tokenWithS3("null", `"servers:read"`), tokenWithS3("null", `"storage:manage"`), tokenWithS3(strings.Replace(tokS3JSON, "read_write", "none", 1), `"servers:read"`)} {
		f.json("GET /v2/token", 200, tok)
		if r := f.run(t, runOpts{}, "storage", "key", "config", "--format", "rclone"); r.code != exitcode.Forbidden || !strings.Contains(r.stderr, "xverctl token create") || r.stdout != "" {
			t.Fatalf("no S3 key: exit %d %s", r.code, r.stderr)
		}
	}

	// Endpoint and region from the storage when the token's key lacks them.
	f.json("GET /v2/token", 200, tokenWithS3(strings.NewReplacer(`"https://bkk1.xverstorage.com"`, `""`, `"bkk1"`, `""`).Replace(tokS3JSON), `"storage:read"`))
	f.json("GET /v2/storage", 200, storageJSON)
	if r := f.run(t, runOpts{}, "storage", "key", "config", "--format", "env"); r.code != 0 || !strings.Contains(r.stdout, "AWS_ENDPOINT_URL=https://bkk1.xverstorage.com") {
		t.Fatalf("fallback: exit %d\n%s", r.code, r.stdout)
	}

	// key create moved to token create and sends nothing.
	if r := f.run(t, runOpts{}, "storage", "key", "create", "--name", "backup", "--bucket", "qa", "--format", "rclone"); r.code != exitcode.Usage || !strings.Contains(r.stderr, "xverctl token create --name <name> --storage write") {
		t.Fatalf("key create: exit %d %s", r.code, r.stderr)
	}
	if n := len(f.sent("POST")); n != 0 {
		t.Fatalf("%d writes sent", n)
	}
}

// A token made before 2026-11-30 gets its S3 key later, with a random secret (s3.secret_from_token false):
// storage key config never writes the secret worked out from the token for it, only one it is given.
func TestStorageKeyConfigGivenSecret(t *testing.T) {
	const (
		issuedKey = "XVTQ7MZK2LJ4R5N6P8WA"
		given     = "00112233445566778899aabbccddeeff00112233"
	)
	issued := strings.NewReplacer(tokS3Key, issuedKey, `"last_used_at":null`, `"last_used_at":null,"secret_from_token":false`).Replace(tokS3JSON)
	f := newFakeAPI(t)
	f.json("GET /v2/token", 200, tokenWithS3(issued, `"storage:manage"`))
	derived := s3Secret(testToken)

	// Nothing given and no terminal: nothing written, and the error says where the secret is.
	for _, args := range [][]string{{}, {"-o", "json"}} {
		r := f.run(t, runOpts{}, append([]string{"storage", "key", "config", "--format", "rclone"}, args...)...)
		if r.code != exitcode.Usage || strings.Contains(r.stdout, "secret_access_key") || strings.Contains(r.stdout+r.stderr, derived) {
			t.Fatalf("no secret %v: exit %d\n%s\n%s", args, r.code, r.stdout, r.stderr)
		}
		for _, want := range []string{"--secret-file", "console", "xverctl token create", issuedKey} {
			if len(args) == 0 && !strings.Contains(r.stderr, want) {
				t.Errorf("stderr lacks %q: %s", want, r.stderr)
			}
		}
		if len(args) > 0 && !strings.Contains(r.stdout+r.stderr, "s3_secret_needed") {
			t.Errorf("json error lacks s3_secret_needed: %s %s", r.stdout, r.stderr)
		}
	}

	file := t.TempDir() + "/secret.txt"
	if err := os.WriteFile(file, []byte(strings.ToUpper(given)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := f.run(t, runOpts{}, "storage", "key", "config", "--format", "rclone", "--secret-file", file)
	if r.code != 0 || !strings.Contains(r.stdout, "access_key_id = "+issuedKey+"\nsecret_access_key = "+given+"\n") || strings.Contains(r.stdout, derived) {
		t.Fatalf("--secret-file: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	r = f.run(t, runOpts{stdin: given + "\n"}, "storage", "key", "config", "--format", "env", "--secret-stdin")
	if r.code != 0 || !strings.Contains(r.stdout, "export AWS_SECRET_ACCESS_KEY="+given+"\n") {
		t.Fatalf("--secret-stdin: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	// In a terminal it asks, without echo.
	r = f.run(t, runOpts{tty: true, stdin: given}, "storage", "key", "config", "--format", "aws")
	if r.code != 0 || !strings.Contains(r.stdout, "aws_secret_access_key = "+given+"\n") || !strings.Contains(r.stderr, "Paste the Secret Access Key") || strings.Contains(r.stderr, given) {
		t.Fatalf("prompt: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	// A wrong secret is refused before anything is written.
	for _, bad := range []string{testToken, "abc", given + "00", strings.Replace(given, "0", "g", 1)} {
		if r := f.run(t, runOpts{stdin: bad}, "storage", "key", "config", "--format", "env", "--secret-stdin"); r.code != exitcode.Usage || r.stdout != "" || strings.Contains(r.stderr, bad) {
			t.Errorf("bad secret %q: exit %d %s", bad, r.code, r.stderr)
		}
	}
	// The token and the secret cannot both come from standard input; nothing is sent.
	gets := len(f.sent("GET"))
	if r := f.run(t, runOpts{stdin: otherToken}, "storage", "key", "config", "--format", "env", "--token-stdin", "--secret-stdin"); r.code != exitcode.Usage || len(f.sent("GET")) != gets {
		t.Fatalf("both from stdin: exit %d %s", r.code, r.stderr)
	}
	// With --token-stdin the secret comes from a file.
	r = f.run(t, runOpts{stdin: otherToken + "\n"}, "storage", "key", "config", "--format", "env", "--token-stdin", "--secret-file", file)
	if r.code != 0 || !strings.Contains(r.stdout, "export AWS_SECRET_ACCESS_KEY="+given+"\n") || strings.Contains(r.stdout, s3Secret(otherToken)) {
		t.Fatalf("--token-stdin --secret-file: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	if r := f.run(t, runOpts{}, "storage", "key", "config", "--format", "env", "--secret-file", file+".missing"); r.code != exitcode.Usage || r.stdout != "" {
		t.Fatalf("missing file: exit %d", r.code)
	}

	// token show says which kind of secret the key has.
	if r := f.run(t, runOpts{}, "token", "show"); r.code != 0 || !strings.Contains(r.stdout, "S3 secret:   shown once in the console") {
		t.Fatalf("show issued: exit %d\n%s", r.code, r.stdout)
	}

	// secret_from_token true: the secret is worked out, and a given one is refused.
	f.json("GET /v2/token", 200, tokenWithS3(strings.Replace(tokS3JSON, `"last_used_at":null`, `"last_used_at":null,"secret_from_token":true`, 1), `"storage:manage"`))
	if r := f.run(t, runOpts{}, "storage", "key", "config", "--format", "env"); r.code != 0 || !strings.Contains(r.stdout, "export AWS_SECRET_ACCESS_KEY="+derived+"\n") {
		t.Fatalf("from token: exit %d\n%s", r.code, r.stdout)
	}
	if r := f.run(t, runOpts{}, "storage", "key", "config", "--format", "env", "--secret-file", file); r.code != exitcode.Usage || r.stdout != "" {
		t.Fatalf("given secret for a key from the token: exit %d %s", r.code, r.stderr)
	}
	if r := f.run(t, runOpts{}, "token", "show"); r.code != 0 || !strings.Contains(r.stdout, "S3 secret:   worked out from the token") {
		t.Fatalf("show from token: exit %d\n%s", r.code, r.stdout)
	}
}

const tokRegistryUser = "robot$xvt-3f9c1a7d2b6e4c08"

func tokenWithRegistry(registry string) string {
	return strings.Replace(tokenWithS3("null", `"registry:manage"`), `"s3":null`, `"s3":null,"registry":`+registry, 1)
}

// A token with a registry permission is a docker login: the username in the answer, the token the password.
func TestTokenRegistry(t *testing.T) {
	f := newFakeAPI(t)
	reg := `{"username":"` + tokRegistryUser + `","access":"push","all_registries":false,"registries":["my-app"],"active":true}`
	created := strings.Replace(tokenWithRegistry(reg), `"id":`, `"token":"`+otherToken+`","id":`, 1)
	f.json("POST /v2/tokens", 201, created)

	r := f.run(t, runOpts{}, "token", "create", "--name", "ci-push", "--registry-access", "push", "--registry", "my-app")
	if r.code != 0 {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}
	for _, want := range []string{"Artifact Registry (docker login artifact.xver.cloud)", "Username:          " + tokRegistryUser,
		"Password:          the token above", "Access:            pull and push, registries: my-app",
		`Log in:            echo "$XVER_TOKEN" | docker login artifact.xver.cloud -u '` + tokRegistryUser + `' --password-stdin`} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout lacks %q\n%s", want, r.stdout)
		}
	}
	if strings.Contains(r.stdout, "S3 credentials") {
		t.Errorf("no S3 key, yet S3 credentials:\n%s", r.stdout)
	}
	var body map[string]any
	json.Unmarshal(f.sent("POST")[0].Body, &body)
	if b, _ := json.Marshal(body); string(b) != `{"expires_in_days":30,"name":"ci-push","registries":["my-app"],"scopes":["registry:manage"],"storage_buckets":null}` {
		t.Fatalf("sent %s", b)
	}
	// Without --registry the field is not sent: every registry, and an API without it still answers.
	if r := f.run(t, runOpts{}, "token", "create", "--name", "pull", "--registry-access", "pull", "-o", "json"); r.code != 0 {
		t.Fatalf("pull: exit %d %s", r.code, r.stderr)
	}
	body = nil
	json.Unmarshal(f.sent("POST")[1].Body, &body)
	if b, _ := json.Marshal(body); string(b) != `{"expires_in_days":30,"name":"pull","scopes":["registry:read"],"storage_buckets":null}` {
		t.Fatalf("sent %s", b)
	}
	for _, args := range [][]string{
		{"--name", "x", "--scope", "servers:read", "--registry", "my-app"}, // --registry without --registry-access
		{"--name", "x", "--registry-access", "write"},
	} {
		if r := f.run(t, runOpts{}, append([]string{"token", "create"}, args...)...); r.code != exitcode.Usage {
			t.Errorf("%v: exit %d", args, r.code)
		}
	}
	if n := len(f.sent("POST")); n != 2 {
		t.Fatalf("%d creates sent", n)
	}

	f.json("GET /v2/token", 200, tokenWithRegistry(strings.Replace(reg, `"active":true`, `"active":false`, 1)))
	r = f.run(t, runOpts{}, "token", "show")
	if r.code != 0 || !strings.Contains(r.stdout, "Registry:    pull and push, registries: my-app") ||
		!strings.Contains(r.stdout, "Docker user: "+tokRegistryUser+" (not active, password: the token)") {
		t.Fatalf("show: exit %d\n%s", r.code, r.stdout)
	}
	// An API without registry access in tokens: no Registry line.
	f.json("GET /v2/token", 200, tokenWithS3(tokS3JSON, `"storage:manage"`))
	if r := f.run(t, runOpts{}, "token", "show"); r.code != 0 || strings.Contains(r.stdout, "Registry:") {
		t.Fatalf("old API: exit %d\n%s", r.code, r.stdout)
	}
}
