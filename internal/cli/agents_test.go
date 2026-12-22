package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/xver-cloud/xverctl/internal/exitcode"
)

// bareTokenFlag is a --token flag that would take the token itself; --token-stdin does not.
var bareTokenFlag = regexp.MustCompile(`--token($|[^-A-Za-z])`)

func checkGolden(t *testing.T, name, got string) {
	t.Helper()
	golden := filepath.Join("testdata", name)
	if *update {
		os.MkdirAll("testdata", 0o755)
		os.WriteFile(golden, []byte(got), 0o644)
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/cli -update)", err)
	}
	if got != string(want) {
		t.Fatalf("%s changed; if that is intended, run go test ./internal/cli -update and review the diff\n%s", name, got)
	}
}

func TestHelpTextGolden(t *testing.T) {
	f := newFakeAPI(t)
	for _, c := range []struct {
		golden string
		args   []string
	}{
		{"help-root.golden.txt", []string{"--help"}},
		{"help-server-delete.golden.txt", []string{"server", "delete", "--help"}},
		{"help-agents.golden.txt", []string{"help", "agents"}},
	} {
		r := f.run(t, runOpts{outTTY: true}, c.args...)
		if r.code != 0 || r.stderr != "" {
			t.Fatalf("%v: exit %d %s", c.args, r.code, r.stderr)
		}
		checkGolden(t, c.golden, r.stdout)
	}
	if r := f.run(t, runOpts{}, "agents"); r.stdout != f.run(t, runOpts{}, "help", "agents").stdout {
		t.Fatal("xverctl agents differs from xverctl help agents")
	}
}

// Every --help, of the root and of every command, ends with the footer for AI agents.
func TestEveryHelpHasTheAgentFooter(t *testing.T) {
	f := newFakeAPI(t)
	var paths [][]string
	var walk func(c *cobra.Command, path []string)
	walk = func(c *cobra.Command, path []string) {
		paths = append(paths, path)
		for _, sub := range c.Commands() {
			if sub.Hidden || sub.Name() == "help" {
				continue
			}
			walk(sub, append(append([]string{}, path...), sub.Name()))
		}
	}
	walk((&app{Env: Env{Getenv: func(string) string { return "" }}}).rootCmd(), nil)
	if len(paths) < 40 {
		t.Fatalf("only %d commands found", len(paths))
	}
	for _, p := range paths {
		r := f.run(t, runOpts{outTTY: true}, append(p, "--help")...)
		if r.code != 0 || !strings.HasSuffix(r.stdout, helpFooter) {
			t.Errorf("xverctl %s --help: exit %d, no footer:\n%s", strings.Join(p, " "), r.code, r.stdout)
		}
	}
	for _, want := range []string{LLMsTxtURL, LLMsFullTxtURL, "xverctl help agents", "xverctl help --json"} {
		if !strings.Contains(helpFooter, want) {
			t.Errorf("footer lacks %s", want)
		}
	}
	if n := strings.Count(strings.TrimSpace(helpFooter), "\n") + 1; n > 3 {
		t.Errorf("footer has %d lines", n)
	}
}

func TestAgentGuideJSON(t *testing.T) {
	f := newFakeAPI(t)
	r := f.run(t, runOpts{}, "help", "agents", "--json")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}
	checkGolden(t, "help-agents.golden.json", r.stdout)
	if alias := f.run(t, runOpts{}, "agents", "--json"); alias.stdout != r.stdout {
		t.Fatal("xverctl agents --json differs from xverctl help agents --json")
	}

	// The document has exactly the fields of the schema, all filled in.
	dec := json.NewDecoder(strings.NewReader(r.stdout))
	dec.DisallowUnknownFields()
	var g agentGuide
	if err := dec.Decode(&g); err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	json.Unmarshal([]byte(r.stdout), &top)
	for _, k := range []string{"schema_version", "version", "docs", "discover", "auth", "output", "exit_codes", "changes", "retries", "needs_a_person", "products", "mcp", "skill"} {
		if v, ok := top[k]; !ok || len(v) == 0 || string(v) == "null" || string(v) == `""` {
			t.Errorf("field %s is missing or empty", k)
		}
	}
	if len(top) != 13 {
		t.Errorf("%d top-level fields", len(top))
	}
	if g.SchemaVersion != AgentGuideSchemaVersion || g.Docs.LLMsTxt != LLMsTxtURL || g.Docs.LLMsFullTxt != LLMsFullTxtURL {
		t.Errorf("schema or docs: %+v", g.Docs)
	}
	if len(g.ExitCodes) != len(exitcode.Table) {
		t.Fatalf("%d exit codes", len(g.ExitCodes))
	}
	for i, e := range g.ExitCodes {
		if e.Code != exitcode.Table[i].Code || e.Meaning == "" || e.Next == "" {
			t.Errorf("exit code %+v", e)
		}
	}
	if !g.MCP.ReadOnly || g.MCP.Command != "xverctl" || len(g.MCP.Args) != 1 || g.MCP.Args[0] != "mcp" {
		t.Errorf("mcp %+v", g.MCP)
	}
	for _, n := range []string{"Claude Code, the plugin", "Claude Code, the MCP server alone", "Codex", "VS Code", "Cursor"} {
		found := false
		for _, c := range g.MCP.Clients {
			found = found || (strings.HasPrefix(c.Name, n) && c.Config != "")
		}
		if !found {
			t.Errorf("no MCP setup for %s", n)
		}
	}
	if g.MCP.ConfigCommand != "xverctl mcp config <client>" || !strings.Contains(g.MCP.SignIn, "sign_in") {
		t.Errorf("mcp %+v", g.MCP)
	}
	// Every MCP flag the guide names exists.
	mcp, _, _ := (&app{Env: Env{Getenv: func(string) string { return "" }}}).rootCmd().Find([]string{"mcp"})
	for _, fl := range g.MCP.Flags {
		if mcp.Flags().Lookup(strings.TrimPrefix(fl.Flag, "--")) == nil {
			t.Errorf("mcp has no flag %s", fl.Flag)
		}
	}
	// The guide never tells an agent to put a token on the command line (--token-stdin reads it).
	if bareTokenFlag.MatchString(r.stdout) {
		t.Error("guide mentions --token")
	}
	checkProducts(t, g.Products)
}

// checkProducts: every product is filled in, and every xverctl command and flag its tasks name exists.
func checkProducts(t *testing.T, products []agentProduct) {
	t.Helper()
	root := (&app{Env: Env{Getenv: func(string) string { return "" }}}).rootCmd()
	cmdRe := regexp.MustCompile(`xverctl ((?:[a-z][a-z-]*(?: |$))+)((?:[^;:()]*?)?)(?:$|[;:()]| -o json)`)
	flagRe := regexp.MustCompile(`(?:^| )--([a-z][a-z0-9-]+)`)
	if len(products) == 0 {
		t.Fatal("no products")
	}
	for _, pr := range products {
		if pr.Name == "" || pr.Commands == "" || pr.When == "" || pr.Price == "" || len(pr.Scopes) == 0 || len(pr.Workflows) == 0 || len(pr.Notes) == 0 {
			t.Errorf("product %+v is not filled in", pr.Name)
		}
		for _, w := range pr.Workflows {
			for _, step := range w.Steps {
				for _, m := range cmdRe.FindAllStringSubmatch(step, -1) {
					c, rest, err := root.Find(strings.Fields(m[1]))
					if err != nil || c == root {
						t.Errorf("%s: no command %q", pr.Name, m[1])
						continue
					}
					if len(rest) > 0 && !c.Runnable() {
						t.Errorf("%s: %q is not a command", pr.Name, m[1])
					}
					for _, f := range flagRe.FindAllStringSubmatch(m[1]+" "+m[2], -1) {
						if c.Flags().Lookup(f[1]) == nil && c.InheritedFlags().Lookup(f[1]) == nil {
							t.Errorf("%s: %s has no flag --%s", pr.Name, c.CommandPath(), f[1])
						}
					}
				}
			}
		}
	}
}

func TestAgentHintOnError(t *testing.T) {
	f := newFakeAPI(t)
	noToken := map[string]string{"XVER_TOKEN": ""}
	with := func(extra map[string]string) map[string]string {
		m := map[string]string{"XVER_TOKEN": ""}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	for _, c := range []struct {
		name   string
		o      runOpts
		args   []string
		hinted bool
	}{
		{"terminal, no agent", runOpts{outTTY: true, env: noToken}, []string{"server", "list"}, false},
		{"Claude Code", runOpts{outTTY: true, env: with(map[string]string{"CLAUDECODE": "1"})}, []string{"server", "list"}, true},
		{"Codex", runOpts{outTTY: true, env: with(map[string]string{"CODEX_SANDBOX": "seatbelt"})}, []string{"server", "list"}, true},
		{"Cursor", runOpts{outTTY: true, env: with(map[string]string{"CURSOR_TRACE_ID": "x"})}, []string{"server", "list"}, true},
		{"AI_AGENT", runOpts{outTTY: true, env: with(map[string]string{"AI_AGENT": "1"})}, []string{"server", "list"}, true},
		{"empty variable", runOpts{outTTY: true, env: with(map[string]string{"CODEX_SANDBOX": ""})}, []string{"server", "list"}, false},
		{"pipe", runOpts{env: noToken}, []string{"server", "list"}, true},
		{"usage error under an agent", runOpts{outTTY: true, env: with(map[string]string{"CLAUDECODE": "1"})}, []string{"servr"}, true},
		{"success under an agent", runOpts{outTTY: true, env: map[string]string{"CLAUDECODE": "1"}}, []string{"version"}, false},
	} {
		r := f.run(t, c.o, c.args...)
		got := strings.Count(r.stderr, agentHint)
		if c.hinted && (got != 1 || !strings.HasSuffix(r.stderr, agentHint+"\n")) || !c.hinted && got != 0 {
			t.Errorf("%s: exit %d, stderr %q", c.name, r.code, r.stderr)
		}
	}

	// The hint changes nothing else: same exit code, same stdout, same stderr apart from the line.
	plain := f.run(t, runOpts{outTTY: true, env: noToken}, "server", "list", "-o", "json")
	agent := f.run(t, runOpts{outTTY: true, env: with(map[string]string{"CLAUDECODE": "1"})}, "server", "list", "-o", "json")
	if plain.code != exitcode.Unauthorized || agent.code != plain.code || agent.stdout != plain.stdout || agent.stderr != plain.stderr+agentHint+"\n" {
		t.Fatalf("plain %+v\nagent %+v", plain, agent)
	}
	var doc map[string]any
	if json.NewDecoder(bytes.NewReader([]byte(agent.stdout))).Decode(&doc) != nil || doc["code"] != "not_signed_in" {
		t.Fatalf("stdout %q", agent.stdout)
	}
}

// docs/llms-xverctl.md is written from the commands and the guide; it is what the binary prints for
// 'help agents --full' and what the docs site publishes in llms.txt and llms-full.txt.
func TestAgentsFullIsCurrent(t *testing.T) {
	root := (&app{Env: Env{Getenv: func(string) string { return "" }}}).rootCmd()
	got := buildAgentsFull(root)
	path := filepath.Join("..", "..", "docs", "llms-xverctl.md")
	if *update {
		os.WriteFile(path, []byte(got), 0o644)
	}
	want, err := os.ReadFile(path)
	if err != nil || string(want) != got {
		t.Fatalf("docs/llms-xverctl.md is out of date: run go test ./internal/cli -update, then copy it to the docs site (scripts/sync-docs.sh)")
	}
	if strings.Count(got, ReferenceMarker) != 1 {
		t.Fatal("the reference marker must appear once")
	}
	summary, _, _ := strings.Cut(got, ReferenceMarker)
	for _, want := range []string{"### Install", "### Sign in without prompts", "### Rules for AI agents", "### MCP server", "### Examples", "claude plugin marketplace add xver-cloud/xverctl", "claude plugin install xver@xver", "claude mcp add --scope user xver -- xverctl mcp", "codex mcp add xver -- xverctl mcp", "code --add-mcp", ".cursor/mcp.json", "xverctl mcp config <client>", "sign_in", "xverctl help agents --full"} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary lacks %q", want)
		}
	}
	// Every command that runs and every flag of it is in the reference.
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		if c.Hidden || c.Name() == "help" || c.Name() == "completion" {
			return
		}
		if c.Runnable() && c != root {
			if !strings.Contains(got, "- `"+c.CommandPath()) {
				t.Errorf("%s is not in the reference", c.CommandPath())
			}
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	for _, e := range exitcode.Table {
		if !strings.Contains(got, "| "+strconv.Itoa(e.Code)+" | "+e.Meaning+" |") {
			t.Errorf("exit code %d is not in the reference", e.Code)
		}
	}
	if bareTokenFlag.MatchString(got) {
		t.Error("the guide mentions --token")
	}
}

func TestHelpAgentsFull(t *testing.T) {
	AgentsFull = []byte("## xverctl\nfull guide\n")
	t.Cleanup(func() { AgentsFull = nil })
	f := newFakeAPI(t)
	for _, args := range [][]string{{"help", "agents", "--full"}, {"agents", "--full"}} {
		r := f.run(t, runOpts{env: map[string]string{"XVER_TOKEN": ""}}, args...)
		if r.code != 0 || r.stdout != string(AgentsFull) {
			t.Fatalf("%v: exit %d %q", args, r.code, r.stdout)
		}
	}
	if r := f.run(t, runOpts{}, "agents", "--full", "--json"); r.code != exitcode.Usage {
		t.Fatalf("--full --json: exit %d", r.code)
	}
	if r := f.run(t, runOpts{}, "help", "--full"); r.code != exitcode.Usage {
		t.Fatalf("help --full: exit %d", r.code)
	}
}
