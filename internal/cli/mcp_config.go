package cli

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/xver-cloud/xverctl/internal/exitcode"
)

// mcpClient is how one MCP client is set up: a command to run, a file to edit, or both.
type mcpClient struct {
	ID, Name string
	// File is where the settings go, when the client is set up by editing a file.
	File string
	// Absolute: the client is a desktop app that may not see the PATH of a shell.
	Absolute bool
	render   func(cmd string, args []string) string
}

func jsonText(v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}

func jsonLine(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// shellQuote quotes s for sh when it needs it.
func shellQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n'\"\\$`!*?[]{}()<>|&;#~") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func shellLine(parts ...string) string {
	q := make([]string, len(parts))
	for i, p := range parts {
		q[i] = shellQuote(p)
	}
	return strings.Join(q, " ")
}

// Shapes of a server in the settings of the clients, in the order people expect the keys.
type (
	stdioServer struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	vscodeServer struct {
		Name    string   `json:"name"`
		Type    string   `json:"type"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	localServer struct {
		Type    string   `json:"type"`
		Command []string `json:"command"`
		Enabled bool     `json:"enabled"`
	}
)

func mcpServersJSON(cmd string, args []string) string {
	return jsonText(map[string]any{"mcpServers": map[string]any{"xver": stdioServer{cmd, args}}})
}

// uriComponent escapes like encodeURIComponent.
func uriComponent(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }

var mcpClients = []mcpClient{
	{ID: "claude-code", Name: "Claude Code", render: func(cmd string, args []string) string {
		return "# The plugin: MCP server and skill; it downloads xverctl when it is missing.\n" +
			"claude plugin marketplace add xver-cloud/xverctl\nclaude plugin install xver@xver\n" +
			"# Changes and deletes: /plugin configure xver@xver (Allow changes, Allow deletes).\n" +
			"\n# Or the MCP server alone:\n" + shellLine(append([]string{"claude", "mcp", "add", "--scope", "user", "xver", "--", cmd}, args...)...)
	}},
	{ID: "claude-desktop", Name: "Claude Desktop", Absolute: true, File: claudeDesktopConfig(), render: func(cmd string, args []string) string {
		return "# Settings → Developer → Edit Config, add this, then quit and open Claude Desktop again.\n" + mcpServersJSON(cmd, args)
	}},
	{ID: "cursor", Name: "Cursor", File: "~/.cursor/mcp.json (or .cursor/mcp.json in a project)", render: func(cmd string, args []string) string {
		inner := jsonLine(stdioServer{cmd, args})
		link := "cursor://anysphere.cursor-deeplink/mcp/install?name=xver&config=" + uriComponent(base64.StdEncoding.EncodeToString([]byte(inner)))
		return "# Open this link to add it in one click:\n" + link + "\n\n# Or put this in the file:\n" + mcpServersJSON(cmd, args)
	}},
	{ID: "vscode", Name: "VS Code (GitHub Copilot)", render: func(cmd string, args []string) string {
		def := jsonLine(vscodeServer{"xver", "stdio", cmd, args})
		return shellLine("code", "--add-mcp", def) + "\n\n# Or open this link in VS Code:\nvscode:mcp/install?" + uriComponent(def)
	}},
	{ID: "copilot", Name: "GitHub Copilot CLI", File: "~/.copilot/mcp-config.json", render: func(cmd string, args []string) string {
		return shellLine(append([]string{"copilot", "mcp", "add", "xver", "--", cmd}, args...)...)
	}},
	{ID: "codex", Name: "Codex", File: "~/.codex/config.toml", render: func(cmd string, args []string) string {
		quoted := make([]string, len(args))
		for i, a := range args {
			quoted[i] = jsonLine(a)
		}
		return shellLine(append([]string{"codex", "mcp", "add", "xver", "--", cmd}, args...)...) +
			"\n\n# Or in the file:\n[mcp_servers.xver]\ncommand = " + jsonLine(cmd) + "\nargs = [" + strings.Join(quoted, ", ") + "]"
	}},
	{ID: "windsurf", Name: "Windsurf", File: "~/.codeium/windsurf/mcp_config.json", render: func(cmd string, args []string) string {
		return mcpServersJSON(cmd, args)
	}},
	{ID: "cline", Name: "Cline", File: "MCP Servers → Configure → Configure MCP Servers (cline_mcp_settings.json)", render: func(cmd string, args []string) string {
		return mcpServersJSON(cmd, args)
	}},
	{ID: "zed", Name: "Zed", File: "~/.config/zed/settings.json", render: func(cmd string, args []string) string {
		return jsonText(map[string]any{"context_servers": map[string]any{"xver": stdioServer{cmd, args}}})
	}},
	{ID: "opencode", Name: "OpenCode", File: "~/.config/opencode/opencode.json", render: func(cmd string, args []string) string {
		return jsonText(map[string]any{"$schema": "https://opencode.ai/config.json", "mcp": map[string]any{"xver": localServer{"local", append([]string{cmd}, args...), true}}})
	}},
	{ID: "kilo", Name: "Kilo Code", File: "~/.config/kilo/kilo.jsonc (or kilo.jsonc in a project)", render: func(cmd string, args []string) string {
		return jsonText(map[string]any{"mcp": map[string]any{"xver": localServer{"local", append([]string{cmd}, args...), true}}})
	}},
	{ID: "gemini-cli", Name: "Gemini CLI", File: "~/.gemini/settings.json (or .gemini/settings.json in a project)", render: func(cmd string, args []string) string {
		return mcpServersJSON(cmd, args)
	}},
	{ID: "json", Name: "Other MCP clients", render: func(cmd string, args []string) string {
		return mcpServersJSON(cmd, args)
	}},
}

func claudeDesktopConfig() string {
	switch runtime.GOOS {
	case "darwin":
		return "~/Library/Application Support/Claude/claude_desktop_config.json"
	case "windows":
		return `%APPDATA%\Claude\claude_desktop_config.json`
	}
	return "~/.config/Claude/claude_desktop_config.json"
}

func mcpClientIDs() []string {
	ids := make([]string, len(mcpClients))
	for i, c := range mcpClients {
		ids[i] = c.ID
	}
	return ids
}

// xverctlCommand is how a client should start this xverctl: "xverctl" when that is what PATH
// finds, otherwise (or when absolute) the full path of this binary.
func xverctlCommand(absolute bool) string {
	exe, err := os.Executable()
	if err != nil {
		return "xverctl"
	}
	if !absolute {
		if onPath, err := exec.LookPath("xverctl"); err == nil && sameFile(onPath, exe) {
			return "xverctl"
		}
	}
	return exe
}

func (a *app) mcpConfigCmd() *cobra.Command {
	var allowWrite, allowDelete bool
	cmd := &cobra.Command{
		Use:   "config [client]",
		Short: "Print how to add the MCP server to an AI agent (Claude Code, Cursor, VS Code, Codex and more)",
		Long: `Print the command, link or settings that add the XVer Cloud MCP server to an MCP client. Nothing
is written: copy what it prints. Without a client it lists them.

Clients: ` + strings.Join(mcpClientIDs(), ", ") + `.

The command is "xverctl" when that is what your PATH finds, and otherwise the full path of this
binary; for Claude Desktop it is always the full path. --allow-write and --allow-delete add the
same flags to the server.`,
		Example: `  xverctl mcp config cursor
  xverctl mcp config claude-desktop
  xverctl mcp config codex --allow-write`,
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: mcpClientIDs(),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				for _, c := range mcpClients {
					fmt.Fprintf(a.Out, "%-15s %s\n", c.ID, c.Name)
				}
				fmt.Fprintln(a.Out, "\nRun: xverctl mcp config <client>")
				return nil
			}
			var client *mcpClient
			for i := range mcpClients {
				if mcpClients[i].ID == args[0] {
					client = &mcpClients[i]
				}
			}
			if client == nil {
				return fail(exitcode.Usage, "usage_error", "unknown client %q (use %s)", args[0], strings.Join(mcpClientIDs(), ", "))
			}
			serverArgs := []string{"mcp"}
			if allowWrite {
				serverArgs = append(serverArgs, "--allow-write")
			}
			if allowDelete {
				serverArgs = append(serverArgs, "--allow-delete")
			}
			fmt.Fprintf(a.Out, "# %s\n", client.Name)
			if client.File != "" {
				fmt.Fprintf(a.Out, "# File: %s\n", client.File)
			}
			fmt.Fprintln(a.Out, client.render(xverctlCommand(client.Absolute), serverArgs))
			fmt.Fprintln(a.Out, "\n# The server starts read-only. Not signed in yet? It still starts, and its sign_in tool says what to do.")
			return nil
		},
	}
	cmd.Flags().BoolVar(&allowWrite, "allow-write", false, "add --allow-write to the server")
	cmd.Flags().BoolVar(&allowDelete, "allow-delete", false, "add --allow-delete to the server")
	return cmd
}
