package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/xver-cloud/xverctl/internal/api"
	"github.com/xver-cloud/xverctl/internal/exitcode"
	"github.com/xver-cloud/xverctl/internal/output"
)

var serverCols = output.Cols("ID=id", "HOSTNAME=hostname", "STATUS=status", "PLAN=plan", "IMAGE=image", "IPV4=ipv4", "PROTECTED=termination_protection", "CREATED=created_at")

func (a *app) serverCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "server",
		Aliases: []string{"servers"},
		Short:   "Manage Cloud Servers",
	}
	cmd.AddCommand(
		a.serverListCmd(),
		a.serverGetCmd(),
		a.serverCreateCmd(),
		a.serverPowerCmd("start", nil, "Start a server", false),
		a.serverPowerCmd("shutdown", []string{"stop"}, "Shut a server down", true),
		a.serverPowerCmd("reboot", nil, "Reboot a server", true),
		a.serverRenameCmd(),
		a.serverResizeCmd(),
		a.serverResizeOptionsCmd(),
		a.serverDeleteCmd(),
		a.serverProtectCmd(),
		a.serverPasswordCmd(),
		a.serverAppsCmd(),
	)
	return cmd
}

func (a *app) serverListCmd() *cobra.Command {
	var o listOpts
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List the servers of a project",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			q, err := a.projectQuery(cmd.Context(), c)
			if err != nil {
				return err
			}
			return a.list(cmd.Context(), c, "/servers", q, &o, serverCols)
		},
	}
	o.bind(cmd)
	return cmd
}

func (a *app) serverGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <server>",
		Short: "Show a server, by ID or hostname",
		Long: `Show a server, by ID or hostname.

On a Windows server, desktop.available says whether its desktop opens in the browser from the console
(desktop.reason says why not, for example agent_offline or server_not_running), desktop.state is ready,
provisioning (a new server still preparing it: it becomes ready by itself) or unavailable, and rdp_internet
false means Remote Desktop is blocked from the internet.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveServer(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			return a.get(cmd.Context(), c, "/servers/"+seg(id))
		},
	}
}

func (a *app) serverCreateCmd() *cobra.Command {
	var (
		o            writeOpts
		dryRun       bool
		hostname     string
		plan, image  string
		sshKeys      []string
		tags           []string
		securityGroups []string
		diskAddition   int
		scriptFile   string
		backup       bool
		protect      bool
		noAgent        bool
		noPublicIPv4   bool
		reservedIP     string
		subnetID       string
		defaultNetwork bool
		waitDesktop    bool
	)
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a server",
		Long: `Create one server. It costs money from the moment it is created: check the price with --dry-run first.

Every server always includes a Private IPv4 in its VPC (Default VPC or Custom VPC). Pass --no-public-ipv4
to create a private-only server without a public IPv4 (-40 THB/month, -0.07 THB/hour discount); it is
always attached to its VPC and requires a VPC NAT Gateway ('xverctl vpc nat create') for outbound internet.

The operation succeeds when the server is active, which is before it reboots itself once.

A new Windows server then prepares its desktop in the browser for a few minutes (desktop.state provisioning in
'xverctl server get'); --wait waits for that too, until the desktop is ready or no longer being prepared, unless
--wait-desktop=false.

--reserved-ip makes an unassigned Reserved IP of the project the server's primary IPv4 instead of a new
address; it is free while it is (cannot be combined with --no-public-ipv4).`,
		Example: `  xverctl server create --hostname web-01 --plan g-2vcpu-8gb --image ubuntu-24-04-lts --ssh-key laptop --dry-run
  xverctl server create --hostname web-01 --plan g-2vcpu-8gb --image ubuntu-24-04-lts --wait --timeout 15m --idempotency-key "$CI_JOB_ID-web-01"
  xverctl server create --hostname db-01 --plan g-2vcpu-8gb --image ubuntu-24-04-lts --ssh-key laptop --no-public-ipv4 --dry-run
  xverctl server create --hostname web-02 --plan g-2vcpu-8gb --image ubuntu-24-04-lts --ssh-key laptop --reserved-ip 203.0.113.7 --wait`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			project, err := a.projectID(ctx, c)
			if err != nil {
				return err
			}
			if project == "" {
				return fail(exitcode.Usage, "project_required", "choose a project with --project, XVER_PROJECT or 'xverctl project use'")
			}
			body := map[string]any{"project_id": project, "hostname": hostname, "plan": plan, "image": image}
			if len(sshKeys) > 0 {
				ids := make([]string, 0, len(sshKeys))
				for _, k := range sshKeys {
					id, err := a.resolveSSHKey(ctx, c, k)
					if err != nil {
						return err
					}
					ids = append(ids, id)
				}
				body["ssh_key_ids"] = ids
			}
			if len(tags) > 0 {
				body["tags"] = tags
			}
			if len(securityGroups) > 0 {
				if len(securityGroups) > 5 {
					return fail(exitcode.Usage, "usage_error", "at most 5 security groups may be attached at creation")
				}
				ids := make([]string, 0, len(securityGroups))
				seen := map[string]bool{}
				for _, g := range securityGroups {
					g = strings.ToLower(strings.TrimSpace(g))
					if !isUUID(g) {
						return fail(exitcode.Usage, "usage_error", "security group %q must be a UUID", g)
					}
					if !seen[g] {
						seen[g] = true
						ids = append(ids, g)
					}
				}
				body["security_group_ids"] = ids
			}
			if diskAddition > 0 {
				body["disk_addition_gb"] = diskAddition
			}
			if scriptFile != "" {
				script, err := a.readFileArg(scriptFile)
				if err != nil {
					return err
				}
				body["startup_script"] = string(script)
			}
			if cmd.Flags().Changed("backup") {
				body["backup_enabled"] = backup
			}
			if cmd.Flags().Changed("termination-protection") {
				body["termination_protection"] = protect
			}
			if noAgent {
				body["agent"] = false
			}
			if noPublicIPv4 {
				body["exclude_public_ipv4"] = true
			}
			if reservedIP != "" {
				ip, err := address(reservedIP)
				if err != nil {
					return err
				}
				body["reserved_ip"] = ip
			}
			if subnetID != "" {
				sid, err := vpcID(subnetID)
				if err != nil {
					return fail(exitcode.Usage, "usage_error", "--subnet-id must be a positive numeric subnet ID")
				}
				body["subnet_id"] = sid
				if defaultNetwork {
					body["default_network"] = true
				}
			}
			if waitDesktop {
				o.afterWait = func(ctx context.Context, op *Operation, left time.Duration) error {
					return a.waitServerDesktop(ctx, c, op.Resource.ID, left)
				}
			}
			return a.startWork(ctx, c, http.MethodPost, "/servers", body, &o, dryRun)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&waitDesktop, "wait-desktop", true, "with --wait, also wait until a new Windows server's desktop in the browser is ready")
	f.StringVar(&hostname, "hostname", "", "hostname, 4-20 letters, digits, '_' or '-' (required)")
	f.StringVar(&plan, "plan", "", "plan slug, see 'xverctl plan list' (required)")
	f.StringVar(&image, "image", "", "image slug, see 'xverctl image list' (required)")
	f.StringSliceVar(&sshKeys, "ssh-key", nil, "SSH key ID or name to put on the server (repeatable)")
	f.StringSliceVar(&tags, "tag", nil, "tag (repeatable, at most 5)")
	f.StringSliceVar(&securityGroups, "security-group", nil, "existing security group UUID to attach before boot (repeatable, at most 5)")
	f.IntVar(&diskAddition, "disk-addition-gb", 0, "extra disk in GB")
	f.StringVar(&scriptFile, "startup-script-file", "", "file with a script that runs as root on first boot ('-' reads standard input)")
	f.BoolVar(&backup, "backup", false, "turn on automatic backups")
	f.BoolVar(&protect, "termination-protection", false, "turn on termination protection")
	f.BoolVar(&noAgent, "no-agent", false, "do not install the XVer agent")
	f.BoolVar(&noPublicIPv4, "no-public-ipv4", false, "Create a private-only server without public IPv4 (-40 THB/mo discount; always attached to VPC; requires a VPC NAT Gateway for outbound internet)")
	f.StringVar(&subnetID, "subnet-id", "", "Launch into this active Custom VPC subnet ID (digits); without --default-network, private-only servers get net1 in this subnet alone")
	f.BoolVar(&defaultNetwork, "default-network", false, "With --subnet-id: also keep the account Default VPC on net1")
	f.StringVar(&reservedIP, "reserved-ip", "", "an unassigned Reserved IP of the project to be the server's IPv4 (needs reserved_ips:manage)")
	f.BoolVar(&dryRun, "dry-run", false, "check everything and show the price, without creating anything")
	cmd.MarkFlagsMutuallyExclusive("no-public-ipv4", "reserved-ip")
	_ = cmd.MarkFlagRequired("hostname")
	_ = cmd.MarkFlagRequired("plan")
	_ = cmd.MarkFlagRequired("image")
	o.bind(cmd, true)
	return cmd
}

func (a *app) readFileArg(path string) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(io.LimitReader(a.In, 1<<20))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fail(exitcode.Usage, "usage_error", "cannot read %s: %v", path, err)
	}
	return data, nil
}

func (a *app) serverPowerCmd(action string, aliases []string, short string, ask bool) *cobra.Command {
	var g guardOpts
	var w writeOpts
	cmd := &cobra.Command{
		Use:     action + " <server>",
		Aliases: aliases,
		Short:   short,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if ask {
				if err := a.precheck(&g); err != nil {
					return err
				}
			}
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveServer(ctx, c, args[0])
			if err != nil {
				return err
			}
			path := "/servers/" + seg(id) + "/" + action
			if !ask {
				return a.startWork(ctx, c, http.MethodPost, path, nil, &w, false)
			}
			return a.runGuarded(ctx, c, guarded{kind: "server", resource: "/servers/" + seg(id), method: http.MethodPost, path: path, action: action}, &g)
		},
	}
	if ask {
		g.bind(cmd, false, true)
	} else {
		w.bind(cmd, true)
	}
	return cmd
}

func (a *app) serverRenameCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rename <server> <new-hostname>",
		Short: "Change the hostname of a server",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveServer(ctx, c, args[0])
			if err != nil {
				return err
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodPatch, Path: "/servers/" + seg(id), Body: map[string]any{"hostname": args[1]}})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
}

func (a *app) serverResizeCmd() *cobra.Command {
	var g guardOpts
	var plan string
	cmd := &cobra.Command{
		Use:   "resize <server> --plan <slug>",
		Short: "Move a server to a bigger plan (it is shut down and started again)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.precheck(&g); err != nil {
				return err
			}
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveServer(ctx, c, args[0])
			if err != nil {
				return err
			}
			return a.runGuarded(ctx, c, guarded{kind: "server", resource: "/servers/" + seg(id), method: http.MethodPost,
				path: "/servers/" + seg(id) + "/resize", body: map[string]any{"plan": plan}, hasDryRun: true, action: "resize"}, &g)
		},
	}
	cmd.Flags().StringVar(&plan, "plan", "", "plan slug, see 'xverctl server resize-options' (required)")
	_ = cmd.MarkFlagRequired("plan")
	g.bind(cmd, true, true)
	return cmd
}

func (a *app) serverResizeOptionsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "resize-options <server>",
		Short: "List the plans a server can be resized to",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveServer(ctx, c, args[0])
			if err != nil {
				return err
			}
			return a.list(ctx, c, "/servers/"+seg(id)+"/resize-options", nil, &listOpts{}, planCols)
		},
	}
}

func (a *app) serverDeleteCmd() *cobra.Command {
	var (
		g      guardOpts
		keepIP bool
	)
	cmd := &cobra.Command{
		Use:   "delete <server>",
		Short: "Delete a server and every backup of it, for good",
		Long: `Delete a server. Every backup of the server is deleted with it and cannot be restored.
A server with termination protection cannot be deleted; only you can turn the protection off, on the
server's page in the console. The token needs servers:delete.

--keep-ip keeps the server's public IPv4 as a Reserved IP of the project (needs reserved_ips:manage).
Once the server is gone it is billed (150 THB a month, by the hour) until it is the primary IPv4 of
another server ('server create --reserved-ip') or released.`,
		Example: `  xverctl server delete web-01 --dry-run
  xverctl server delete web-01 --yes --wait
  xverctl server delete web-01 --keep-ip --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.precheck(&g); err != nil {
				return err
			}
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveServer(ctx, c, args[0])
			if err != nil {
				return err
			}
			path := "/servers/" + seg(id)
			var q url.Values
			if keepIP {
				q = url.Values{"keep_ip": {"true"}}
			}
			return a.runGuarded(ctx, c, guarded{kind: "server", resource: path, method: http.MethodDelete, path: path, query: q, typed: true, hasDryRun: true,
				action: "DELETE, with all its backups,"}, &g)
		},
	}
	g.bind(cmd, true, true)
	cmd.Flags().BoolVar(&keepIP, "keep-ip", false, "keep the server's public IPv4 as a Reserved IP of the project")
	return cmd
}

func (a *app) serverProtectCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "protect on|off <server>",
		Short: "Turn termination protection on (it can only be turned off in the console)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			switch args[0] {
			case "on":
			case "off":
				return fail(exitcode.Forbidden, "termination_protection_web_only",
					"termination protection can only be turned off by hand, on the server's page in the console: %s/compute/servers", ConsoleURL)
			default:
				return fail(exitcode.Usage, "usage_error", "use 'xverctl server protect on <server>'")
			}
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveServer(ctx, c, args[1])
			if err != nil {
				return err
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodPatch, Path: "/servers/" + seg(id), Body: map[string]any{"termination_protection": true}})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
	return cmd
}

func (a *app) serverPasswordCmd() *cobra.Command {
	var reveal bool
	cmd := &cobra.Command{
		Use:   "password <server>",
		Short: "Show the password of a server (every look is recorded)",
		Long: `Show the password of a server. The token needs servers:password and you need the right to see
passwords in the project. Every look is recorded. The password is not printed to a pipe or a file
unless --reveal is given.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !a.OutTTY && !reveal {
				return fail(exitcode.Usage, "usage_error", "the output is not a terminal: add --reveal to print the password anyway")
			}
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveServer(ctx, c, args[0])
			if err != nil {
				return err
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodPost, Path: "/servers/" + seg(id) + "/password/reveal"})
			if err != nil {
				return err
			}
			if a.format() != output.Table {
				return a.printer().Raw(res.Body, nil)
			}
			var p struct {
				Username string `json:"username"`
				Password string `json:"password"`
			}
			if err := jsonUnmarshal(res.Body, &p); err != nil {
				return err
			}
			fmt.Fprintf(a.Out, "USERNAME   %s\nPASSWORD   %s\n", output.Clean(p.Username), strings.TrimSpace(p.Password))
			return nil
		},
	}
	cmd.Flags().BoolVar(&reveal, "reveal", false, "print the password even when the output is not a terminal")
	return cmd
}

// waitServerDesktop waits, for at most left, while server id is still preparing its desktop in the browser (a new
// Windows server: desktop.state provisioning). A server without the desktop field (not Windows, or not offered to
// the account) or with any other state ends the wait at once.
func (a *app) waitServerDesktop(ctx context.Context, c *api.Client, id string, left time.Duration) error {
	if id == "" {
		return nil
	}
	deadline := time.Now().Add(left)
	noted := false
	for {
		var s struct {
			Desktop *struct {
				Reason string `json:"reason"`
				State  string `json:"state"`
			} `json:"desktop"`
		}
		if err := getJSON(ctx, c, "/servers/"+seg(id), nil, &s); err != nil {
			return err
		}
		if s.Desktop == nil || (s.Desktop.State != "provisioning" && s.Desktop.Reason != "agent_provisioning") {
			if noted && s.Desktop != nil {
				a.note("Desktop of server %s: %s", id, orDash(s.Desktop.State))
			}
			return nil
		}
		if !noted {
			a.note("Server %s is preparing its desktop in the browser (a few minutes)", id)
			noted = true
		}
		wait := 5 * time.Second
		if time.Now().Add(wait).After(deadline) {
			return &exitError{code: exitcode.Timeout,
				err: fmt.Errorf("stopped waiting; server %s is still preparing its desktop. Check it with: xverctl server get %s", id, id)}
		}
		if err := c.Sleep(ctx, wait); err != nil {
			return err
		}
	}
}
