package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/xver-cloud/xverctl/internal/api"
	"github.com/xver-cloud/xverctl/internal/exitcode"
	"github.com/xver-cloud/xverctl/internal/output"
)

var jsonUnmarshal = json.Unmarshal

var (
	sshKeyCols    = output.Cols("ID=id", "NAME=name", "TYPE=type", "FINGERPRINT=fingerprint", "CREATED=created_at")
	projectCols   = output.Cols("ID=id", "NAME=name", "DEFAULT=is_default", "ROLE=role", "SERVERS=access.servers", "VOLUMES=access.volumes", "BACKUPS=access.backups")
	operationCols = output.Cols("ID=id", "KIND=kind", "STATUS=status", "RESOURCE=resource.type", "NAME=resource.name", "ERROR=error.code", "CREATED=created_at", "FINISHED=finished_at")
	auditCols     = output.Cols("AT=at", "ACTION=action", "OUTCOME=outcome", "CODE=code", "ORIGIN=origin", "RESOURCE=resource_type", "RESOURCE_ID=resource_id", "IP=ip")
	planCols      = output.Cols("SLUG=slug", "CATEGORY=category", "VCPU=vcpu", "MEMORY_MB=memory_mb", "DISK_GB=disk_gb", "BANDWIDTH_TB=bandwidth_tb", "AVAILABLE=available", "HOURLY=price.hourly", "MONTHLY_MAX=price.monthly_max")
	imageCols     = output.Cols("SLUG=slug", "NAME=name", "VERSION=version", "MIN_VCPU=min_vcpu", "MIN_MEMORY_GB=min_memory_gb", "SSH_KEY=ssh_key_supported")
)

func (a *app) sshKeyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "ssh-key",
		Aliases: []string{"ssh-keys"},
		Short:   "Manage the SSH keys of your account (they belong to you, not to a project)",
	}
	var o listOpts
	list := &cobra.Command{
		Use: "list", Aliases: []string{"ls"}, Short: "List your SSH keys", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			return a.list(cmd.Context(), c, "/ssh-keys", nil, &o, sshKeyCols)
		},
	}
	o.bind(list)
	get := &cobra.Command{
		Use: "get <ssh-key>", Short: "Show an SSH key, by ID or name", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveSSHKey(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			return a.get(cmd.Context(), c, "/ssh-keys/"+seg(id))
		},
	}
	var (
		w          writeOpts
		name, file string
	)
	add := &cobra.Command{
		Use: "add --name <name> --file <public-key-file>", Short: "Add an SSH public key", Args: cobra.NoArgs,
		Example: "  xverctl ssh-key add --name laptop --file ~/.ssh/id_ed25519.pub",
		RunE: func(cmd *cobra.Command, _ []string) error {
			data, err := a.readFileArg(file)
			if err != nil {
				return err
			}
			key := strings.TrimSpace(string(data))
			if strings.Contains(key, "PRIVATE KEY") {
				return fail(exitcode.Usage, "usage_error", "%s is a private key; give the public key (the .pub file)", file)
			}
			c, err := a.api()
			if err != nil {
				return err
			}
			k, err := w.key()
			if err != nil {
				return err
			}
			res, err := c.Do(cmd.Context(), api.Request{Method: http.MethodPost, Path: "/ssh-keys", Body: map[string]any{"name": name, "public_key": key}, IdempotencyKey: k})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
	add.Flags().StringVar(&name, "name", "", "name, 4-20 letters, digits, '_' or '-' (required)")
	add.Flags().StringVar(&file, "file", "", "public key file, such as ~/.ssh/id_ed25519.pub ('-' reads standard input) (required)")
	_ = add.MarkFlagRequired("name")
	_ = add.MarkFlagRequired("file")
	w.bind(add, false)

	var yes bool
	del := &cobra.Command{
		Use: "delete <ssh-key>", Short: "Remove an SSH key from your account (servers that have it keep it)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.requireConfirmable(yes); err != nil {
				return err
			}
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveSSHKey(ctx, c, args[0])
			if err != nil {
				return err
			}
			if !yes {
				s, err := describe(ctx, c, "SSH key", "/ssh-keys/"+seg(id))
				if err != nil {
					return err
				}
				a.note("You are about to remove %s from your account.", s)
				if err := a.askTyped(s.Name); err != nil {
					return err
				}
			}
			if _, err := c.Do(ctx, api.Request{Method: http.MethodDelete, Path: "/ssh-keys/" + seg(id)}); err != nil {
				return err
			}
			if a.format() == output.Table {
				a.note("Removed SSH key %s.", id)
			}
			return nil
		},
	}
	del.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	cmd.AddCommand(list, get, add, del)
	return cmd
}

func (a *app) projectCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "project", Aliases: []string{"projects"}, Short: "List projects and choose the one to work in"}
	var o listOpts
	list := &cobra.Command{
		Use: "list", Aliases: []string{"ls"}, Short: "List the projects this token can use", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			return a.list(cmd.Context(), c, "/projects", nil, &o, projectCols)
		},
	}
	o.bind(list)
	get := &cobra.Command{
		Use: "get <project>", Short: "Show a project, by ID or name", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveProject(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			return a.get(cmd.Context(), c, "/projects/"+seg(id))
		},
	}
	use := &cobra.Command{
		Use: "use <project>", Short: "Make a project the default of this profile", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveProject(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			var p struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			}
			if err := getJSON(cmd.Context(), c, "/projects/"+seg(id), nil, &p); err != nil {
				return err
			}
			if p.ID == "" {
				p.ID = id
			}
			a.cfg.Profile(a.profileName(), true).ProjectID = p.ID
			if a.cfg.CurrentProfile == "" {
				a.cfg.CurrentProfile = a.profileName()
			}
			if err := a.cfg.Save(); err != nil {
				return err
			}
			a.note("Profile %q now works in project %s (%s).", a.profileName(), output.Clean(p.Name), p.ID)
			return nil
		},
	}
	cmd.AddCommand(list, get, use)
	return cmd
}

func (a *app) operationCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "operation", Aliases: []string{"operations", "op"}, Short: "Follow the operations this token started"}
	var (
		o      listOpts
		status string
	)
	list := &cobra.Command{
		Use: "list", Aliases: []string{"ls"}, Short: "List the operations this token started", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			q := url.Values{}
			if status != "" {
				q.Set("status", status)
			}
			return a.list(cmd.Context(), c, "/operations", q, &o, operationCols)
		},
	}
	list.Flags().StringVar(&status, "status", "", "only pending, running, succeeded or failed")
	o.bind(list)
	get := &cobra.Command{
		Use: "get <operation-id>", Short: "Show an operation", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			return a.get(cmd.Context(), c, "/operations/"+seg(args[0]))
		},
	}
	var timeout time.Duration
	wait := &cobra.Command{
		Use: "wait <operation-id>", Short: "Wait until an operation finishes", Args: cobra.ExactArgs(1),
		Long: "Wait until an operation succeeds or fails. Exit code 9 means the time ran out while it still runs.",
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			op, raw, err := a.waitOperation(cmd.Context(), c, args[0], timeout)
			if raw != nil {
				if perr := a.printer().Raw(raw, nil); perr != nil && err == nil {
					err = perr
				}
			}
			if err != nil {
				return err
			}
			return operationResult(op)
		},
	}
	wait.Flags().DurationVar(&timeout, "timeout", 30*time.Minute, "how long to wait")
	cmd.AddCommand(list, get, wait)
	return cmd
}

func (a *app) auditCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "audit", Short: "See what this token did"}
	var o listOpts
	list := &cobra.Command{
		Use: "list", Aliases: []string{"ls"}, Short: "List the requests this token made that changed something or were refused", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			return a.list(cmd.Context(), c, "/audit-events", nil, &o, auditCols)
		},
	}
	o.bind(list)
	cmd.AddCommand(list)
	return cmd
}

func (a *app) tokenCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "token", Short: "Show the token in use"}
	cmd.AddCommand(&cobra.Command{
		Use: "show", Short: "Show the token in use (never its value)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			return a.get(cmd.Context(), c, "/token")
		},
	})
	return cmd
}

func (a *app) planCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "plan", Aliases: []string{"plans"}, Short: "Cloud Server plans and prices"}
	var (
		o        listOpts
		category string
	)
	list := &cobra.Command{
		Use: "list", Aliases: []string{"ls"}, Short: "List the plans a server can be created with", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.publicAPI()
			if err != nil {
				return err
			}
			q := url.Values{}
			if category != "" {
				q.Set("category", category)
			}
			return a.list(cmd.Context(), c, "/plans", q, &o, planCols)
		},
	}
	list.Flags().StringVar(&category, "category", "", "only shared, general or dedicated")
	o.bind(list)
	cmd.AddCommand(list)
	return cmd
}

func (a *app) imageCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "image", Aliases: []string{"images"}, Short: "Operating systems"}
	var o listOpts
	list := &cobra.Command{
		Use: "list", Aliases: []string{"ls"}, Short: "List the operating systems a server can be created with", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.publicAPI()
			if err != nil {
				return err
			}
			return a.list(cmd.Context(), c, "/images", nil, &o, imageCols)
		},
	}
	o.bind(list)
	cmd.AddCommand(list)
	return cmd
}

func (a *app) pricingCmd() *cobra.Command {
	return &cobra.Command{
		Use: "pricing", Short: "Show the prices of extra disk, Block Storage, backups and bandwidth", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.publicAPI()
			if err != nil {
				return err
			}
			return a.get(cmd.Context(), c, "/pricing")
		},
	}
}

func (a *app) balanceCmd() *cobra.Command {
	return &cobra.Command{
		Use: "balance", Short: "Show the credit of your account", Args: cobra.NoArgs,
		Long: "Show the credit of the owner of the token. Top-ups are made in the console.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			res, err := c.Do(cmd.Context(), api.Request{Method: http.MethodGet, Path: "/billing/balance"})
			if err != nil {
				return err
			}
			if a.format() != output.Table {
				return a.printer().Raw(res.Body, nil)
			}
			var b map[string]string
			if err := json.Unmarshal(res.Body, &b); err != nil {
				return a.printer().Raw(res.Body, nil)
			}
			for _, k := range []string{"top_up", "coupon", "trial", "total"} {
				fmt.Fprintf(a.Out, "%-8s %s %s\n", strings.ToUpper(strings.ReplaceAll(k, "_", "-")), output.Clean(b[k]), output.Clean(b["currency"]))
			}
			return nil
		},
	}
}
