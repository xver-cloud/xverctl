package cli

import (
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// AgentsFull is docs/llms-xverctl.md, set by the main package: the whole guide for AI agents, inside
// the binary so that 'xverctl help agents --full' needs no network. The docs site publishes the same
// file in llms.txt (the part before ReferenceMarker) and llms-full.txt (all of it).
var AgentsFull []byte

// ReferenceMarker separates the summary of llms-xverctl.md from the command reference.
const ReferenceMarker = "<!-- xverctl reference -->"

// buildAgentsFull writes llms-xverctl.md from the command tree and the agent guide. It holds no
// version, so it changes only when a command, a flag or the guide changes.
func buildAgentsFull(root *cobra.Command) string {
	g := newAgentGuide()
	var b strings.Builder
	p := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	list := func(items []string) {
		for _, s := range items {
			p("- %s", s)
		}
	}

	p("## xverctl (command-line tool)")
	p("")
	p("> The command-line tool and MCP server of XVer Cloud: Cloud Servers (Linux & Windows Cloud PC), Container Apps, Marketplace apps & updates, Block Storage volumes, backups, SSH keys, Reserved IPs, Object Storage and Artifact Registry tokens with an API token, from a terminal, a script or an AI agent. Everything here is also inside the tool and works without a network: `xverctl help agents` (short), `xverctl help agents --full` (this text), `xverctl help --json` (every command and flag as JSON).")
	p("")
	p("### Install")
	p("")
	p("- macOS and Linux: `brew install xver-cloud/tap/xverctl`, or `curl -fsSL https://github.com/xver-cloud/xverctl/releases/latest/download/install.sh | sh`")
	p("- Windows: `scoop bucket add xver https://github.com/xver-cloud/scoop-bucket` and `scoop install xver/xverctl`, or the zip on the releases page")
	p("- Claude Code, with nothing installed: `claude plugin marketplace add xver-cloud/xverctl` and `claude plugin install xver@xver` (the MCP server and this skill; the plugin downloads xverctl)")
	p("- Packages and checksums: https://github.com/xver-cloud/xverctl/releases")
	p("- Check: `xverctl version` and `%s`", g.Auth.Check)
	p("")
	p("### Sign in without prompts")
	p("")
	p("- Environment: `%s`, set by the person.", g.Auth.Env)
	p("- Standard input: `%s` keeps it in the system keychain.", g.Auth.Stdin)
	list(g.Auth.Rules)
	p("")
	p("### Rules for AI agents")
	p("")
	p("- Add `%s` to every command, or set `%s`.", g.Output.Flag, g.Output.Env)
	list(g.Output.Rules)
	list(g.Retries)
	p("")
	p("Before a change that costs money or deletes data:")
	p("")
	for i, s := range g.Changes.Steps {
		p("%d. %s", i+1, s)
	}
	p("")
	p("Commands that ask first: %s.", codeList(g.Changes.ConfirmCommands))
	p("")
	p("Needs a person:")
	p("")
	list(g.NeedsAPerson)
	p("")
	p("### MCP server")
	p("")
	p("`%s %s` serves tools over standard input and output. It is read-only unless you add flags. Token: %s. %s.", g.MCP.Command, strings.Join(g.MCP.Args, " "), g.MCP.Token, g.MCP.SignIn)
	p("")
	for _, f := range g.MCP.Flags {
		p("- `%s` %s.", f.Flag, f.Effect)
	}
	p("- Add `--allow-write` or `--allow-delete` only when the person asks for it.")
	p("")
	p("`%s` prints the command, one-click link or settings for one client: claude-code, claude-desktop, cursor, vscode, copilot, codex, windsurf, cline, zed, opencode, kilo, gemini-cli or json. It writes nothing.", g.MCP.ConfigCommand)
	p("")
	p("- MCP Resources: `xver://session` (capabilities, toolsets, scopes), `xver://skill` (SKILL.md playbook), `xver://guide` (full offline reference).")
	p("- MCP Prompts: `deploy-server`, `deploy-cloud-pc`, `deploy-container`, `install-marketplace-app`, `audit-account`, `setup-object-storage`.")
	p("")
	for _, c := range g.MCP.Clients {
		head := c.Name
		if c.File != "" {
			head += " (`" + c.File + "`)"
		}
		lang := "sh"
		switch {
		case strings.HasPrefix(c.Config, "{"):
			lang = "json"
		case strings.HasPrefix(c.Config, "["):
			lang = "toml"
		}
		p("%s:", head)
		p("")
		p("```%s", lang)
		p("%s", c.Config)
		p("```")
		p("")
	}
	for _, pr := range g.Products {
		writeProduct(&b, pr)
	}
	p("### Skill")
	p("")
	p("- `%s` writes `%s/SKILL.md`; `%s` puts it in a repository.", g.Skill.Install, g.Skill.DefaultDir, g.Skill.InRepo)
	p("")
	p("### Examples")
	p("")
	p("```sh")
	for _, ex := range agentExamples {
		p("%s", ex)
	}
	p("```")
	p("")
	p("%s", ReferenceMarker)
	p("")
	p("### Commands")
	p("")
	p("Servers, volumes, SSH keys and projects can be named by ID or by name; a name that more than one thing has is refused with exit code 2 and the list of IDs. A Reserved IP is named by its address, a bucket by its name, a legacy access key by its access key ID and a token by its ID or name.")
	p("")
	for _, c := range root.Commands() {
		writeCommand(&b, c)
	}
	p("### Global flags")
	p("")
	writeFlags(&b, root.PersistentFlags())
	p("")
	p("### Environment")
	p("")
	for _, e := range environment {
		p("- `%s`: %s", e.Name, e.Meaning)
	}
	p("")
	p("### JSON output")
	p("")
	for _, s := range jsonShapes {
		p("- %s", s)
	}
	p("")
	p("### Exit codes")
	p("")
	p("| code | meaning | next step |")
	p("|---|---|---|")
	for _, e := range g.ExitCodes {
		p("| %d | %s | %s |", e.Code, e.Meaning, e.Next)
	}
	return b.String()
}

// writeProduct writes the section of one product: when to use it, its price, scopes, tasks and notes.
func writeProduct(b *strings.Builder, pr agentProduct) {
	p := func(format string, args ...any) { fmt.Fprintf(b, format+"\n", args...) }
	p("### %s", pr.Name)
	p("")
	p("- Commands: `%s`", strings.ReplaceAll(pr.Commands, "; ", "`; `"))
	p("- When: %s", pr.When)
	if pr.Beta != "" {
		p("- Beta: %s", pr.Beta)
	}
	p("- Price: %s", pr.Price)
	p("- Token scopes: %s.", strings.Join(pr.Scopes, "; "))
	p("")
	for _, w := range pr.Workflows {
		p("%s:", w.Goal)
		p("")
		for i, s := range w.Steps {
			p("%d. %s", i+1, s)
		}
		p("")
	}
	for _, n := range pr.Notes {
		p("- %s", n)
	}
	p("")
}

func codeList(items []string) string {
	out := make([]string, len(items))
	for i, s := range items {
		out[i] = "`" + s + "`"
	}
	return strings.Join(out, ", ")
}

func writeCommand(b *strings.Builder, c *cobra.Command) {
	if c.Hidden || c.Name() == "help" || c.Name() == "completion" {
		return
	}
	if c.Runnable() {
		line := fmt.Sprintf("- `%s`", strings.TrimSpace(c.CommandPath()+" "+strings.TrimSpace(strings.TrimPrefix(c.Use, c.Name()))))
		if len(c.Aliases) > 0 {
			line += " (also `" + strings.Join(c.Aliases, "`, `") + "`)"
		}
		fmt.Fprintf(b, "%s: %s\n", line, c.Short)
		var flags []string
		c.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
			if f.Hidden || f.Name == "help" {
				return
			}
			flags = append(flags, flagText(f))
		})
		sort.Strings(flags)
		for _, f := range flags {
			fmt.Fprintf(b, "  - %s\n", f)
		}
	}
	for _, sub := range c.Commands() {
		writeCommand(b, sub)
	}
}

func writeFlags(b *strings.Builder, fs *pflag.FlagSet) {
	fs.VisitAll(func(f *pflag.Flag) {
		if f.Hidden || f.Name == "help" {
			return
		}
		fmt.Fprintf(b, "- %s\n", flagText(f))
	})
}

func flagText(f *pflag.Flag) string {
	name := "--" + f.Name
	if f.Shorthand != "" {
		name = "-" + f.Shorthand + ", " + name
	}
	if t := f.Value.Type(); t != "bool" {
		name += " " + t
	}
	s := "`" + name + "`: " + f.Usage
	if _, ok := f.Annotations[cobra.BashCompOneRequiredFlag]; ok && !strings.Contains(f.Usage, "(required)") {
		s += " (required)"
	}
	if d := f.DefValue; d != "" && d != "false" && d != "[]" && d != "0" && d != "0s" {
		s += " (default " + d + ")"
	}
	return s
}

var agentExamples = []string{
	"xverctl auth status -o json",
	"xverctl project list -o json",
	"xverctl plan list -o json",
	"xverctl image list -o json",
	"xverctl server list -o json --all",
	"# create: price first, then the real thing with a key you keep",
	"xverctl server create --hostname web-01 --plan g-2vcpu-8gb --image ubuntu-24-04-lts --ssh-key laptop --dry-run -o json",
	"xverctl server create --hostname web-01 --plan g-2vcpu-8gb --image ubuntu-24-04-lts --ssh-key laptop --wait --idempotency-key deploy-web-01-20261129 -o json",
	"# delete: dry run, tell the person what is lost, --yes only after a clear yes",
	"xverctl server delete web-01 --dry-run -o json",
	"xverctl server delete web-01 --yes -o json",
	"xverctl operation wait <operation-id> -o json",
	"# Reserved IP: keep the address of a server you delete, then make it the primary IPv4 of a new server",
	"xverctl server delete web-01 --keep-ip --dry-run -o json",
	"xverctl server delete web-01 --keep-ip --yes --wait -o json",
	"xverctl server create --hostname web-02 --plan g-2vcpu-8gb --image ubuntu-24-04-lts --ssh-key laptop --reserved-ip 203.0.113.7 --wait -o json",
	"# Reserved IP: move an extra address to another server, live",
	"xverctl reserved-ip move 203.0.113.8 --server web-03 --wait -o json",
	"# Object Storage: a bucket, a token limited to it (also its S3 key), then an rclone config from that token",
	"xverctl storage bucket create my-backups -o json",
	"(umask 077; xverctl token create --name backup --storage write --bucket my-backups -o json > backup-token.json)",
	"(umask 077; jq -r .token backup-token.json | xverctl storage key config --token-stdin --format rclone > xver-rclone.conf)",
	"rclone --config xver-rclone.conf copy ./backups xver:my-backups/",
	"# Object Storage: aws-cli with the S3 key of the token in use",
	"(umask 077; xverctl storage key config --format aws > xver-aws.conf)",
	"AWS_CONFIG_FILE=xver-aws.conf aws --profile xver s3 cp ./backup.tar.gz s3://my-backups/",
	"# Artifact Registry: a token that pushes to one registry is also its docker login (the token is the password)",
	"(umask 077; xverctl token create --name ci-push --registry-access push --registry my-app -o json > ci-token.json)",
	"jq -r .token ci-token.json | docker login artifact.xver.cloud -u \"$(jq -r .registry.username ci-token.json)\" --password-stdin",
	"docker push artifact.xver.cloud/my-app/web:1.0",
}

var jsonShapes = []string{
	"With `-o json`, standard output holds exactly one JSON document; messages go to standard error.",
	"Lists: `{\"data\": [...], \"next_cursor\": \"...\" | null}`; `--all` fetches every page and ends with `null`.",
	"One item: the object itself, for example a server with `id`, `hostname`, `status`, `plan`, `image`, `ipv4`, `price`.",
	"Started work: `{\"operation\": {...}}`, or `{\"server\": {...}, \"operation\": {...}}` for a new server. An operation has `id`, `kind`, `status` (`pending`, `running`, `succeeded`, `failed`), `project_id`, `resource` (`type`, `id`, `name`), `error`, `created_at`, `finished_at`. `--wait` prints the operation when it ends.",
	"Dry run: `{\"dry_run\": true, \"can_execute\": ..., \"destructive\": ..., \"warnings\": [...], \"blockers\": [{\"code\", \"detail\"}], \"price\": {\"currency\": \"THB\", \"hourly\", \"monthly_max\"} | null}`.",
	"Error: `{\"type\", \"title\", \"status\", \"code\", \"detail\", \"request_id\"}`, sometimes with `errors` (per field), `required_scope`, `retry_after`, `action_url`. Errors found before a request have `status: 0`.",
	"Reserved IP: `address`, `status` (`unassigned`, `attaching`, `attached`, `detaching`), `billed`, `charged_this_month`, `attachment` (`server_id`, `server_name`, `role` (`primary`, `reserved`), `status`, `guest` (`none`, `configured`, `manual`, `pending`), `reason`, `message`, `manual_setup`) | null, `price`. Attach, move and detach answer at once (the same request again answers the state; another one under way is `reserved_ip_busy`, exit 8); `--wait` polls until done.",
	"Object Storage: `storage show` has `enabled`, `endpoint`, `region`, `limits` and `tenant` (`status`, `used_bytes`, `quota`); a bucket has `name`, `public`, `public_url` (https://<bucket>.bkk1.xverstorage.com), `size_bytes`, `object_count`. A token (`token show`, `token list`) has `storage_all_buckets`, `storage_buckets` and `s3` (`access_key_id`, `access` (`none`, `read_only`, `read_write`), `active`, `endpoint`, `region`, `last_used_at`) | null; `token create` answers `token` and `s3.secret_access_key` too, this once. A legacy access key has `access_key_id`, `permission`, `buckets`.",
	"Artifact Registry: a token (`token show`, `token list`, `token create`) has `registry` (`username`, `access` (`none`, `pull`, `push`, `delete`), `all_registries`, `registries`, `active`) | null; docker logs in to artifact.xver.cloud with `registry.username` and the token as the password.",
	"Money is a decimal string in THB; never parse it into a float. Times are RFC 3339 in UTC.",
	"Fields may be added; none is removed or changes type in 1.x.",
}
