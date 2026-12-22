package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/xver-cloud/xverctl/internal/exitcode"
)

const (
	vpcJSON    = `{"id":"123","project_id":"` + projID + `","name":"prod-vpc","block_cidr":"10.20.0.0/21","is_default":false,"status":"active","access":"delete","created_at":"2026-12-01T00:00:00Z","updated_at":"2026-12-01T00:00:00Z"}`
	vpcNATJSON = `{"id":"9","vpc_id":"123","name":"prod-nat","ip_address":"203.0.113.99","previous_ip_address":"","vlan":601,"ip_mode":"random","reserved_ip_id":null,"plan_slug":"metered","status":"active","cumulative_egress_bytes":0,"period_egress_bytes":0,"included_gb":100,"billed_overage_gb":0,"base_charges_this_month":0,"egress_charges_this_month":0,"charges_this_month":0,"last_error":"","activated_at":"2026-12-01T00:00:00Z","created_at":"2026-12-01T00:00:00Z","updated_at":"2026-12-01T00:00:00Z"}`
	natPlanDoc = `{"data":[{"slug":"metered","name":"Metered","hourly_price":0.32,"monthly_cap":190,"included_gb":100,"overage_tiers":[],"available":true,"recommend":true,"priority":1}]}`
)

func TestServerCreateNoPublicIPv4Flag(t *testing.T) {
	f := newFakeAPI(t)
	f.json("POST /v2/servers", 200, `{"dry_run":true,"can_execute":true,"warnings":[],"blockers":[],"price":{"currency":"THB","hourly":"1.15","monthly_max":"840.00"}}`)
	r := f.run(t, runOpts{}, "server", "create", "--project", projID, "--hostname", "db-01", "--plan", "g-2vcpu-8gb", "--image", "ubuntu-24-04-lts", "--no-public-ipv4", "--dry-run", "-o", "json")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}
	var gotBody map[string]any
	if err := json.Unmarshal([]byte(f.sent("POST")[0].Body), &gotBody); err != nil {
		t.Fatalf("unmarshal body: %v", err)
	}
	if gotBody["exclude_public_ipv4"] != true {
		t.Fatalf("exclude_public_ipv4 = %v, want true", gotBody["exclude_public_ipv4"])
	}
	// Combining --no-public-ipv4 and --reserved-ip must fail before calling API.
	bad := f.run(t, runOpts{}, "server", "create", "--project", projID, "--hostname", "db-01", "--plan", "g-2vcpu-8gb", "--image", "ubuntu-24-04-lts", "--no-public-ipv4", "--reserved-ip", "203.0.113.7", "--dry-run")
	if bad.code != exitcode.Usage {
		t.Fatalf("mutual exclusive flags exit = %d, want %d", bad.code, exitcode.Usage)
	}
}

func TestVPCCommands(t *testing.T) {
	f := newFakeAPI(t)
	f.json("GET /v2/vpcs", 200, `{"data":[`+vpcJSON+`],"next_cursor":null}`)
	f.json("GET /v2/vpcs/123", 200, vpcJSON)
	f.json("POST /v2/vpcs", 201, vpcJSON)
	f.on("DELETE /v2/vpcs/123", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	f.json("GET /v2/vpcs/nat-plans", 200, natPlanDoc)
	f.json("GET /v2/vpcs/123/nat-gateway", 200, vpcNATJSON)
	f.json("POST /v2/vpcs/123/nat-gateway", 201, vpcNATJSON)
	f.on("DELETE /v2/vpcs/123/nat-gateway", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })

	if r := f.run(t, runOpts{}, "vpc", "list", "-p", projID, "-o", "json"); r.code != 0 || !strings.Contains(r.stdout, `"prod-vpc"`) {
		t.Fatalf("vpc list: exit %d %s %s", r.code, r.stdout, r.stderr)
	}
	if r := f.run(t, runOpts{}, "vpc", "get", "123", "-o", "json"); r.code != 0 || !strings.Contains(r.stdout, `"10.20.0.0/21"`) {
		t.Fatalf("vpc get: exit %d %s %s", r.code, r.stdout, r.stderr)
	}
	if r := f.run(t, runOpts{}, "vpc", "get", "not-digits"); r.code != exitcode.Usage {
		t.Fatalf("bad vpc id: exit %d", r.code)
	}
	if r := f.run(t, runOpts{}, "vpc", "create", "--project", projID, "--name", "prod-vpc", "-o", "json"); r.code != 0 || !strings.Contains(r.stdout, `"prod-vpc"`) {
		t.Fatalf("vpc create: exit %d %s %s", r.code, r.stdout, r.stderr)
	}
	if r := f.run(t, runOpts{}, "vpc", "nat-plans", "-o", "json"); r.code != 0 || !strings.Contains(r.stdout, `"metered"`) {
		t.Fatalf("vpc nat-plans: exit %d %s %s", r.code, r.stdout, r.stderr)
	}
	if r := f.run(t, runOpts{}, "vpc", "nat", "get", "123", "-o", "json"); r.code != 0 || !strings.Contains(r.stdout, `"prod-nat"`) {
		t.Fatalf("vpc nat get: exit %d %s %s", r.code, r.stdout, r.stderr)
	}
	if r := f.run(t, runOpts{}, "vpc", "nat", "create", "123", "--name", "prod-nat", "--plan", "metered", "-o", "json"); r.code != 0 {
		t.Fatalf("vpc nat create random: exit %d %s", r.code, r.stderr)
	}
	if r := f.run(t, runOpts{}, "vpc", "nat", "create", "123", "--name", "prod-nat", "--plan", "metered", "--reserved-ip-id", "42", "-o", "json"); r.code != 0 {
		t.Fatalf("vpc nat create reserved: exit %d %s", r.code, r.stderr)
	}
	posts := f.sent("POST")
	// posts[0] is POST /v2/vpcs, posts[1] is random nat, posts[2] is reserved nat
	if len(posts) != 3 {
		t.Fatalf("expected 3 POSTs, got %d", len(posts))
	}
	if !strings.Contains(string(posts[1].Body), `"ip_mode":"random"`) {
		t.Fatalf("random nat body = %s", posts[1].Body)
	}
	if !strings.Contains(string(posts[2].Body), `"ip_mode":"reserved"`) || !strings.Contains(string(posts[2].Body), `"reserved_ip_id":42`) {
		t.Fatalf("reserved nat body = %s", posts[2].Body)
	}
	if r := f.run(t, runOpts{}, "vpc", "nat", "delete", "123"); r.code != exitcode.Confirm {
		t.Fatalf("vpc nat delete without --yes: exit %d", r.code)
	}
	if r := f.run(t, runOpts{}, "vpc", "nat", "delete", "123", "--yes"); r.code != 0 {
		t.Fatalf("vpc nat delete --yes: exit %d %s", r.code, r.stderr)
	}
	if r := f.run(t, runOpts{tty: true, stdin: "wrong\n"}, "vpc", "delete", "123"); r.code != exitcode.Confirm {
		t.Fatalf("vpc delete wrong confirm: exit %d", r.code)
	}
	if r := f.run(t, runOpts{}, "vpc", "delete", "123", "--yes"); r.code != 0 {
		t.Fatalf("vpc delete --yes: exit %d %s", r.code, r.stderr)
	}
}

func TestMCPVPCAndPrivateOnlyServer(t *testing.T) {
	f := newFakeAPI(t)
	f.json("GET /v2/token", 200, tokenWith("servers:delete"))
	f.json("POST /v2/servers", 200, `{"dry_run":true,"can_execute":true,"warnings":[],"blockers":[],"price":{"currency":"THB","hourly":"1.15","monthly_max":"840.00"}}`)
	f.json("GET /v2/vpcs", 200, `{"data":[`+vpcJSON+`],"next_cursor":null}`)
	f.json("GET /v2/vpcs/123", 200, vpcJSON)
	f.json("POST /v2/vpcs", 201, vpcJSON)
	f.on("DELETE /v2/vpcs/123", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	f.json("GET /v2/vpcs/nat-plans", 200, natPlanDoc)
	f.json("GET /v2/vpcs/123/nat-gateway", 200, vpcNATJSON)
	f.json("POST /v2/vpcs/123/nat-gateway", 201, vpcNATJSON)
	f.on("DELETE /v2/vpcs/123/nat-gateway", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })

	cs, _ := startMCP(t, f, mcpOptions{allowWrite: true, allowDelete: true})

	// server_create with exclude_public_ipv4
	if text, isErr := callTool(t, cs, "server_create", map[string]any{
		"project":             projID,
		"hostname":            "priv-01",
		"plan":                "g-2vcpu-8gb",
		"image":               "ubuntu-24-04-lts",
		"exclude_public_ipv4": true,
	}); isErr || !strings.Contains(text, "840.00") {
		t.Fatalf("server_create private-only: err=%v text=%s", isErr, text)
	}
	if !strings.Contains(string(f.sent("POST")[0].Body), `"exclude_public_ipv4":true`) {
		t.Fatalf("server_create body = %s", f.sent("POST")[0].Body)
	}
	if _, isErr := callTool(t, cs, "server_create", map[string]any{
		"project":             projID,
		"hostname":            "priv-01",
		"plan":                "g-2vcpu-8gb",
		"image":               "ubuntu-24-04-lts",
		"exclude_public_ipv4": true,
		"reserved_ip":         "203.0.113.7",
	}); !isErr {
		t.Fatal("server_create with both exclude_public_ipv4 and reserved_ip should fail")
	}

	// VPC read & write tools
	if text, isErr := callTool(t, cs, "vpc_list", map[string]any{"project": projID}); isErr || !strings.Contains(text, "prod-vpc") {
		t.Fatalf("vpc_list: %v %s", isErr, text)
	}
	if text, isErr := callTool(t, cs, "vpc_get", map[string]any{"vpc_id": "123"}); isErr || !strings.Contains(text, "10.20.0.0/21") {
		t.Fatalf("vpc_get: %v %s", isErr, text)
	}
	if text, isErr := callTool(t, cs, "vpc_nat_plans", nil); isErr || !strings.Contains(text, "metered") {
		t.Fatalf("vpc_nat_plans: %v %s", isErr, text)
	}
	if text, isErr := callTool(t, cs, "vpc_nat_get", map[string]any{"vpc_id": "123"}); isErr || !strings.Contains(text, "prod-nat") {
		t.Fatalf("vpc_nat_get: %v %s", isErr, text)
	}
	if text, isErr := callTool(t, cs, "vpc_create", map[string]any{"project": projID, "name": "prod-vpc"}); isErr || !strings.Contains(text, "prod-vpc") {
		t.Fatalf("vpc_create: %v %s", isErr, text)
	}

	// vpc_nat_create requires confirm=true
	if _, isErr := callTool(t, cs, "vpc_nat_create", map[string]any{"vpc_id": "123", "name": "prod-nat"}); !isErr {
		t.Fatal("vpc_nat_create without confirm went through")
	}
	if text, isErr := callTool(t, cs, "vpc_nat_create", map[string]any{"vpc_id": "123", "name": "prod-nat", "confirm": true}); isErr || !strings.Contains(text, "prod-nat") {
		t.Fatalf("vpc_nat_create: %v %s", isErr, text)
	}

	// vpc_nat_delete & vpc_delete require expect_name + confirm=true
	if _, isErr := callTool(t, cs, "vpc_nat_delete", map[string]any{"vpc_id": "123", "expect_name": "wrong", "confirm": true}); !isErr {
		t.Fatal("vpc_nat_delete wrong expect_name went through")
	}
	if _, isErr := callTool(t, cs, "vpc_nat_delete", map[string]any{"vpc_id": "123", "expect_name": "prod-nat", "confirm": true}); isErr {
		t.Fatal("vpc_nat_delete failed")
	}
	if _, isErr := callTool(t, cs, "vpc_delete", map[string]any{"vpc_id": "123", "expect_name": "wrong", "confirm": true}); !isErr {
		t.Fatal("vpc_delete wrong expect_name went through")
	}
	if _, isErr := callTool(t, cs, "vpc_delete", map[string]any{"vpc_id": "123", "expect_name": "prod-vpc", "confirm": true}); isErr {
		t.Fatal("vpc_delete failed")
	}

	// Prompts reflect updated pricing & VPC networking
	audit, err := cs.GetPrompt(context.Background(), &mcp.GetPromptParams{Name: "audit-account"})
	if err != nil {
		t.Fatal(err)
	}
	auditText := audit.Messages[0].Content.(*mcp.TextContent).Text
	if !strings.Contains(auditText, "150 THB/month") || strings.Contains(auditText, "60 THB/month") {
		t.Fatalf("audit-account prompt has wrong Reserved IP price:\n%s", auditText)
	}
	deploy, err := cs.GetPrompt(context.Background(), &mcp.GetPromptParams{Name: "deploy-server"})
	if err != nil {
		t.Fatal(err)
	}
	deployText := deploy.Messages[0].Content.(*mcp.TextContent).Text
	for _, want := range []string{"Private IPv4", "-40 THB/month", "190 THB/month", "100 GB/month"} {
		if !strings.Contains(deployText, want) {
			t.Fatalf("deploy-server prompt missing %q:\n%s", want, deployText)
		}
	}
}
