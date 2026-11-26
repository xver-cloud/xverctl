package cli

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/xver-cloud/xverctl/internal/exitcode"
	"github.com/xver-cloud/xverctl/internal/version"
)

// HelpSchemaVersion changes when the shape of help --json changes.
const HelpSchemaVersion = 1

type helpFlag struct {
	Name      string `json:"name"`
	Shorthand string `json:"shorthand,omitempty"`
	Type      string `json:"type"`
	Default   string `json:"default"`
	Usage     string `json:"usage"`
	Required  bool   `json:"required,omitempty"`
}

type helpNode struct {
	Name     string     `json:"name"`
	Path     string     `json:"path"`
	Use      string     `json:"use"`
	Aliases  []string   `json:"aliases,omitempty"`
	Short    string     `json:"short"`
	Flags    []helpFlag `json:"flags,omitempty"`
	Commands []helpNode `json:"commands,omitempty"`
}

type helpDoc struct {
	SchemaVersion int        `json:"schema_version"`
	Version       string     `json:"version"`
	GlobalFlags   []helpFlag `json:"global_flags"`
	Commands      []helpNode `json:"commands"`
	ExitCodes     any        `json:"exit_codes"`
	Environment   []envVar   `json:"environment"`
}

type envVar struct {
	Name    string `json:"name"`
	Meaning string `json:"meaning"`
}

var environment = []envVar{
	{"XVER_TOKEN", "token to use; comes before the stored one"},
	{"XVER_PROFILE", "profile to use"},
	{"XVER_PROJECT", "project ID or name"},
	{"XVER_API_URL", "API address; http is allowed for localhost only"},
	{"XVER_OUTPUT", "output format: table, json or yaml"},
	{"XVER_CREDENTIAL_STORE", "file: keep tokens in a file only you can read instead of the keychain"},
	{"NO_COLOR", "print no colour"},
	{"CI", "when set, auth login refuses to store a token; use XVER_TOKEN"},
}

func flagsOf(fs *pflag.FlagSet) []helpFlag {
	var out []helpFlag
	fs.VisitAll(func(f *pflag.Flag) {
		if f.Hidden || f.Name == "help" {
			return
		}
		_, required := f.Annotations[cobra.BashCompOneRequiredFlag]
		out = append(out, helpFlag{Name: f.Name, Shorthand: f.Shorthand, Type: f.Value.Type(), Default: f.DefValue, Usage: f.Usage, Required: required})
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func nodeOf(c *cobra.Command) helpNode {
	n := helpNode{Name: c.Name(), Path: c.CommandPath(), Use: c.Use, Aliases: c.Aliases, Short: c.Short, Flags: flagsOf(c.LocalNonPersistentFlags())}
	for _, sub := range c.Commands() {
		if sub.Hidden || !sub.IsAvailableCommand() && sub.Name() != "help" {
			continue
		}
		n.Commands = append(n.Commands, nodeOf(sub))
	}
	return n
}

func (a *app) helpCmd(root *cobra.Command) *cobra.Command {
	var asJSON, full bool
	cmd := &cobra.Command{
		Use:   "help [command]",
		Short: "Help about any command; --json prints every command, flag and exit code",
		Long: `Help about any command.

'xverctl help --json' prints the whole command tree, the flags, the environment variables and the
exit codes as one JSON document, for scripts and AI agents.
'xverctl help agents' is a short guide for AI agents, inside xverctl so it needs no network;
'--json' prints it as JSON and '--full' adds every command, flag, JSON shape and example.
'xverctl help exit-codes' lists the exit codes.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && args[0] == "agents" {
				return a.printAgentGuide(asJSON, full)
			}
			if full {
				return fail(exitcode.Usage, "usage_error", "--full goes with 'xverctl help agents'")
			}
			if asJSON {
				doc := helpDoc{SchemaVersion: HelpSchemaVersion, Version: version.Version, GlobalFlags: flagsOf(root.PersistentFlags()), ExitCodes: exitcode.Table, Environment: environment}
				for _, c := range root.Commands() {
					if c.Hidden || c.Name() == "help" {
						continue
					}
					doc.Commands = append(doc.Commands, nodeOf(c))
				}
				enc := json.NewEncoder(a.Out)
				enc.SetIndent("", "  ")
				return enc.Encode(doc)
			}
			if len(args) == 1 && args[0] == "exit-codes" {
				for _, e := range exitcode.Table {
					fmt.Fprintf(a.Out, "%3d  %s\n", e.Code, e.Meaning)
				}
				return nil
			}
			target, _, err := root.Find(args)
			if err != nil || target == nil {
				return fail(exitcode.Usage, "usage_error", "unknown help topic %v", args)
			}
			return target.Help()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print every command, flag and exit code as JSON")
	cmd.Flags().BoolVar(&full, "full", false, "with 'agents': print the whole guide for AI agents")
	return cmd
}
