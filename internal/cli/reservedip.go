package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/spf13/cobra"

	"github.com/xver-cloud/xverctl/internal/api"
	"github.com/xver-cloud/xverctl/internal/exitcode"
	"github.com/xver-cloud/xverctl/internal/output"
)

var (
	reservedIPCols  = output.Cols("ADDRESS=address", "STATUS=status", "SERVER=attachment.server_name", "ROLE=attachment.role", "GUEST=attachment.guest", "REASON=attachment.reason", "BILLED=billed", "CHARGED_THIS_MONTH=charged_this_month", "CREATED=created_at")
	ripActivityCols = output.Cols("TIME=created_at", "TYPE=type", "DESCRIPTION=description")
)

func (a *app) reservedIPCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "reserved-ip",
		Aliases: []string{"reserved-ips", "rip"},
		Short:   "Reserve public IPv4 addresses and move them between servers",
		Long: `A Reserved IP is a public IPv4 address the account keeps until it releases it. Attach it to a
running server, move it to another server or detach it, live and without a reboot.

It costs 150 THB a month, billed by the hour, while it is unassigned or attached to a server as an extra
address, and nothing while it is a server's primary IPv4 (a server made with 'server create
--reserved-ip'). A primary IPv4 cannot be moved or detached while its server lives (reserved_ip_primary,
exit code 8). 'server delete --keep-ip' keeps the address of a server that is deleted.

attach, move and detach answer at once and are safe to repeat: the same request again only answers the
state. While another one runs on the address it is reserved_ip_busy (exit code 8): wait until
'xverctl reserved-ip get' shows attached or unassigned, then try again. --wait polls until it is done.

Reserved IPs are in beta: an account that is not in it gets reserved_ip_not_enabled (exit code 3).
The token needs reserved_ips:read to see them, reserved_ips:manage to reserve, attach, move and detach
(with servers:manage on the servers), and reserved_ips:delete to release one. In a project someone shared
with you, your own Reserved IP access there (apart from your server access) limits it too:
'xverctl project list' shows it.`,
		Example: `  xverctl reserved-ip features -o json
  xverctl reserved-ip create --idempotency-key web-reserved-ip-0001 -o json
  xverctl reserved-ip attach 203.0.113.7 --server web-01 --wait
  xverctl reserved-ip move 203.0.113.7 --server web-02 --wait
  xverctl server delete web-01 --keep-ip --yes
  xverctl server create --hostname web-03 --plan g-2vcpu-8gb --image ubuntu-24-04-lts --reserved-ip 203.0.113.7 --wait`,
	}
	cmd.AddCommand(a.reservedIPListCmd(), a.reservedIPGetCmd(), a.reservedIPFeaturesCmd(), a.reservedIPCreateCmd(),
		a.reservedIPDeleteCmd(), a.reservedIPAttachCmd("attach"), a.reservedIPAttachCmd("move"), a.reservedIPDetachCmd(), a.reservedIPActivityCmd())
	return cmd
}

func (a *app) reservedIPActivityCmd() *cobra.Command {
	var o listOpts
	cmd := &cobra.Command{
		Use:   "activity <address>",
		Short: "List what was done to a Reserved IP and what it was charged, newest first",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ip, err := address(args[0])
			if err != nil {
				return err
			}
			c, err := a.api()
			if err != nil {
				return err
			}
			return a.list(cmd.Context(), c, "/reserved-ips/"+seg(ip)+"/activity", nil, &o, ripActivityCols)
		},
	}
	o.bind(cmd)
	return cmd
}

// address checks a Reserved IP argument: Reserved IPs are named by their address.
func address(arg string) (string, error) {
	ip := net.ParseIP(arg)
	if ip == nil || ip.To4() == nil {
		return "", fail(exitcode.Usage, "usage_error", "%q is not an IPv4 address; a Reserved IP is named by its address", output.Clean(arg))
	}
	return ip.To4().String(), nil
}

func (a *app) reservedIPListCmd() *cobra.Command {
	var (
		o      listOpts
		server string
	)
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List the Reserved IPs of a project",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			q, err := a.projectQuery(ctx, c)
			if err != nil {
				return err
			}
			if server != "" {
				id, err := a.resolveServer(ctx, c, server)
				if err != nil {
					return err
				}
				q.Set("server_id", id)
			}
			if a.format() == output.Table && !o.all {
				res, err := c.Do(ctx, api.Request{Method: http.MethodGet, Path: "/reserved-ips", Query: o.query(q)})
				if err != nil {
					return err
				}
				var l struct {
					Quota struct {
						Used  int `json:"used"`
						Limit int `json:"limit"`
					} `json:"quota"`
				}
				if err := a.printer().Raw(res.Body, reservedIPCols); err != nil {
					return err
				}
				if json.Unmarshal(res.Body, &l) == nil && l.Quota.Limit > 0 {
					a.note("%d of %d Reserved IPs in use. Open a support ticket in the console to raise the limit.", l.Quota.Used, l.Quota.Limit)
				}
				a.morePages(res.Body)
				return nil
			}
			return a.list(ctx, c, "/reserved-ips", q, &o, reservedIPCols)
		},
	}
	cmd.Flags().StringVar(&server, "server", "", "only those attached to this server (ID or hostname)")
	o.bind(cmd)
	return cmd
}

func (a *app) reservedIPGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <address>",
		Short: "Show a Reserved IP, with the commands to run inside the server when it could not be set up there",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ip, err := address(args[0])
			if err != nil {
				return err
			}
			c, err := a.api()
			if err != nil {
				return err
			}
			return a.get(cmd.Context(), c, "/reserved-ips/"+seg(ip))
		},
	}
}

func (a *app) reservedIPFeaturesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "features",
		Short: "Show whether Reserved IPs are open to the account, their price, locations and limit",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			q, err := a.projectQuery(cmd.Context(), c)
			if err != nil {
				return err
			}
			res, err := c.Do(cmd.Context(), api.Request{Method: http.MethodGet, Path: "/reserved-ips/features", Query: q})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
}

func (a *app) reservedIPCreateCmd() *cobra.Command {
	var (
		o        writeOpts
		location string
	)
	cmd := &cobra.Command{
		Use:     "create",
		Aliases: []string{"reserve"},
		Short:   "Reserve a public IPv4 (150 THB a month, billed by the hour, unless it is a server's primary IPv4)",
		Long: `Reserve a public IPv4 for the project. It is billed (150 THB a month, by the hour) while it is unassigned
or attached as an extra address, and free while it is a server's primary IPv4. The request sends an
Idempotency-Key: when the outcome is unknown, run it again with the key xverctl printed, never with a
new one, or a second address is reserved. Needs a verified identity and e-mail and an hour of credit.`,
		Example: `  xverctl reserved-ip create
  xverctl reserved-ip create -o json | jq -r .address`,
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
			body := map[string]any{"project_id": project}
			if location != "" {
				body["location"] = location
			}
			key, err := o.key()
			if err != nil {
				return err
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodPost, Path: "/reserved-ips", Body: body, IdempotencyKey: key})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
	cmd.Flags().StringVar(&location, "location", "", "location (bkk1 when left out)")
	o.bind(cmd, false)
	return cmd
}

func (a *app) reservedIPDeleteCmd() *cobra.Command {
	var g guardOpts
	cmd := &cobra.Command{
		Use:     "delete <address>",
		Aliases: []string{"release"},
		Short:   "Release a Reserved IP to the pool; the address may go to someone else",
		Long: `Release a Reserved IP. It must be unassigned: detach it first. Once released the address goes back to the
pool and may be given to another account. A server's primary IPv4 cannot be released while the server
lives. There is no --dry-run: tell the person what is lost first. The token needs reserved_ips:delete.`,
		Example: `  xverctl reserved-ip delete 203.0.113.7
  xverctl reserved-ip delete 203.0.113.7 --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.precheck(&g); err != nil {
				return err
			}
			ip, err := address(args[0])
			if err != nil {
				return err
			}
			c, err := a.api()
			if err != nil {
				return err
			}
			path := "/reserved-ips/" + seg(ip)
			if err := a.runGuarded(cmd.Context(), c, guarded{kind: "Reserved IP", resource: path, method: http.MethodDelete, path: path, typed: true,
				action: "RELEASE"}, &g); err != nil {
				return err
			}
			if a.format() == output.Table {
				a.note("Released %s.", ip)
			}
			return nil
		},
	}
	g.bind(cmd, false, false)
	return cmd
}

// reservedIP is the part of a Reserved IP that waiting reads.
type reservedIP struct {
	Address    string `json:"address"`
	Status     string `json:"status"`
	Attachment *struct {
		ServerID *string `json:"server_id"`
		Guest    string  `json:"guest"`
		Reason   string  `json:"reason"`
		Message  string  `json:"message"`
	} `json:"attachment"`
}

func (r *reservedIP) on(serverID string) bool {
	return r.Status == "attached" && r.Attachment != nil && r.Attachment.ServerID != nil && *r.Attachment.ServerID == serverID
}

func (a *app) reservedIPAttachCmd(verb string) *cobra.Command {
	var (
		o      writeOpts
		server string
	)
	short := "Attach an unassigned Reserved IP to a server, live"
	long := `Attach an unassigned Reserved IP to a server of the same project, without a reboot. It is set up inside the
server when the server's system allows it; otherwise 'xverctl reserved-ip get' shows the commands to run
there (attachment.reason says why). A server that is off takes it at once and sets it up when it starts
(guest pending, reason server_off). It is billed while it is an extra address of a server. The same attach again changes nothing; while another attach or detach of the address
runs it is reserved_ip_busy (exit code 8). The token also needs servers:manage.`
	if verb == "move" {
		short = "Move an attached Reserved IP to another server, live"
		long = `Move a Reserved IP from the server it is on to another running server of the same project, without a reboot.
It becomes an extra address of that server and stays billed. A server's primary IPv4 cannot be moved while that server lives
(reserved_ip_primary, exit code 8). The token also needs servers:manage on both servers.`
	}
	cmd := &cobra.Command{
		Use:     verb + " <address> --server <server>",
		Short:   short,
		Long:    long,
		Example: fmt.Sprintf("  xverctl reserved-ip %s 203.0.113.7 --server web-02 --wait", verb),
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			ip, err := address(args[0])
			if err != nil {
				return err
			}
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveServer(ctx, c, server)
			if err != nil {
				return err
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodPost, Path: "/reserved-ips/" + seg(ip) + "/" + verb, Body: map[string]any{"server_id": id}})
			if err != nil {
				return err
			}
			if !o.wait {
				if a.format() == output.Table {
					a.note("Started. Follow it with: xverctl reserved-ip get %s (or add --wait)", ip)
				}
				return a.printer().Raw(res.Body, nil)
			}
			return a.waitReservedIP(ctx, c, ip, func(r *reservedIP) bool { return r.on(id) }, o.timeout)
		},
	}
	cmd.Flags().StringVar(&server, "server", "", "server ID or hostname (required)")
	_ = cmd.MarkFlagRequired("server")
	bindWait(cmd, &o)
	return cmd
}

func (a *app) reservedIPDetachCmd() *cobra.Command {
	var o writeOpts
	cmd := &cobra.Command{
		Use:   "detach <address>",
		Short: "Detach a Reserved IP from its server, live (it stays yours and is billed while unassigned)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			ip, err := address(args[0])
			if err != nil {
				return err
			}
			c, err := a.api()
			if err != nil {
				return err
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodPost, Path: "/reserved-ips/" + seg(ip) + "/detach"})
			if err != nil {
				return err
			}
			if !o.wait {
				if a.format() == output.Table {
					a.note("Started. Follow it with: xverctl reserved-ip get %s (or add --wait)", ip)
				}
				return a.printer().Raw(res.Body, nil)
			}
			return a.waitReservedIP(ctx, c, ip, func(r *reservedIP) bool { return r.Status == "unassigned" }, o.timeout)
		},
	}
	bindWait(cmd, &o)
	return cmd
}

// bindWait adds --wait and --timeout to a command that has no Idempotency-Key.
func bindWait(cmd *cobra.Command, o *writeOpts) {
	cmd.Flags().BoolVar(&o.wait, "wait", false, "wait until it is done")
	cmd.Flags().DurationVar(&o.timeout, "timeout", 5*time.Minute, "how long --wait waits")
}

// waitReservedIP polls a Reserved IP until done says so, then prints it.
func (a *app) waitReservedIP(ctx context.Context, c *api.Client, ip string, done func(*reservedIP) bool, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	deadline := time.Now().Add(timeout)
	last := ""
	for {
		res, err := c.Do(ctx, api.Request{Method: http.MethodGet, Path: "/reserved-ips/" + seg(ip)})
		if err != nil {
			return err
		}
		var r reservedIP
		if err := json.Unmarshal(res.Body, &r); err != nil {
			return fmt.Errorf("the API answered with something that is not a Reserved IP: %w", err)
		}
		state := r.Status
		if r.Attachment != nil && r.Attachment.Reason != "" {
			state += " (" + r.Attachment.Reason + ")"
		}
		if state != last {
			a.note("Reserved IP %s: %s", ip, state)
			last = state
		}
		if done(&r) {
			switch {
			case r.Attachment != nil && r.Attachment.Guest == "manual":
				a.note("It could not be set up inside the server: run the commands in manual_setup there.")
			case r.Attachment != nil && r.Attachment.Guest == "pending":
				a.note("The server is off: the address is set up inside it when it starts.")
			}
			return a.printer().Raw(res.Body, nil)
		}
		if time.Now().Add(2 * time.Second).After(deadline) {
			_ = a.printer().Raw(res.Body, nil)
			return &exitError{code: exitcode.Timeout, err: fmt.Errorf("stopped waiting after %s; %s is still %s. Look again with: xverctl reserved-ip get %s", timeout, ip, r.Status, ip)}
		}
		if err := c.Sleep(ctx, 2*time.Second); err != nil {
			return err
		}
	}
}
