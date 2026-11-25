package cli

import (
	"net/http"

	"github.com/spf13/cobra"

	"github.com/xver-cloud/xverctl/internal/api"
	"github.com/xver-cloud/xverctl/internal/exitcode"
	"github.com/xver-cloud/xverctl/internal/output"
)

var volumeCols = output.Cols("ID=id", "NAME=name", "SIZE_GIB=size_gib", "STATUS=status", "ATTACHED_TO=attachment.server_id", "DEVICE=attachment.device_path", "CREATED=created_at")

func (a *app) volumeCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "volume",
		Aliases: []string{"volumes"},
		Short:   "Manage Block Storage volumes",
	}
	cmd.AddCommand(a.volumeListCmd(), a.volumeGetCmd(), a.volumeCreateCmd(), a.volumeRenameCmd(), a.volumeResizeCmd(),
		a.volumeAttachCmd(), a.volumeDetachCmd(), a.volumeDeleteCmd())
	return cmd
}

func (a *app) volumeListCmd() *cobra.Command {
	var o listOpts
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List the volumes of a project",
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
			return a.list(cmd.Context(), c, "/volumes", q, &o, volumeCols)
		},
	}
	o.bind(cmd)
	return cmd
}

func (a *app) volumeGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <volume>",
		Short: "Show a volume, by ID or name",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveVolume(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			return a.get(cmd.Context(), c, "/volumes/"+seg(id))
		},
	}
}

func (a *app) volumeCreateCmd() *cobra.Command {
	var (
		o      writeOpts
		dryRun bool
		name   string
		size   int
	)
	cmd := &cobra.Command{
		Use:   "create --name <name> --size <GiB>",
		Short: "Create a volume",
		Args:  cobra.NoArgs,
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
			return a.startWork(ctx, c, http.MethodPost, "/volumes", map[string]any{"project_id": project, "name": name, "size_gib": size}, &o, dryRun)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "name: lower-case letters, digits and '-' (required)")
	cmd.Flags().IntVar(&size, "size", 0, "size in GiB (required)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "check everything and show the price, without creating anything")
	_ = cmd.MarkFlagRequired("name")
	_ = cmd.MarkFlagRequired("size")
	o.bind(cmd, true)
	return cmd
}

func (a *app) volumeRenameCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rename <volume> <new-name>",
		Short: "Rename a volume",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveVolume(ctx, c, args[0])
			if err != nil {
				return err
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodPatch, Path: "/volumes/" + seg(id), Body: map[string]any{"name": args[1]}})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
}

func (a *app) volumeResizeCmd() *cobra.Command {
	var (
		o      writeOpts
		dryRun bool
		size   int
	)
	cmd := &cobra.Command{
		Use:   "resize <volume> --size <GiB>",
		Short: "Make a volume bigger (it cannot be made smaller)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveVolume(ctx, c, args[0])
			if err != nil {
				return err
			}
			body := map[string]any{"size_gib": size}
			if dryRun {
				return a.dryRun(ctx, c, http.MethodPatch, "/volumes/"+seg(id), body)
			}
			// PATCH takes no Idempotency-Key; growing to a size is the same however often it is sent.
			return a.submit(ctx, c, api.Request{Method: http.MethodPatch, Path: "/volumes/" + seg(id), Body: body}, &o)
		},
	}
	cmd.Flags().IntVar(&size, "size", 0, "new size in GiB (required)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show the new price without resizing")
	_ = cmd.MarkFlagRequired("size")
	cmd.Flags().BoolVar(&o.wait, "wait", false, "wait until the operation finishes")
	cmd.Flags().DurationVar(&o.timeout, "timeout", 0, "how long --wait waits (default 30m)")
	return cmd
}

func (a *app) volumeAttachCmd() *cobra.Command {
	var (
		o      writeOpts
		server string
	)
	cmd := &cobra.Command{
		Use:   "attach <volume> --server <server>",
		Short: "Attach a volume to a server",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveVolume(ctx, c, args[0])
			if err != nil {
				return err
			}
			sid, err := a.resolveServer(ctx, c, server)
			if err != nil {
				return err
			}
			return a.startWork(ctx, c, http.MethodPost, "/volumes/"+seg(id)+"/attach", map[string]any{"server_id": sid}, &o, false)
		},
	}
	cmd.Flags().StringVar(&server, "server", "", "server ID or hostname (required)")
	_ = cmd.MarkFlagRequired("server")
	o.bind(cmd, true)
	return cmd
}

func (a *app) volumeDetachCmd() *cobra.Command {
	var o writeOpts
	cmd := &cobra.Command{
		Use:   "detach <volume>",
		Short: "Detach a volume from its server",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveVolume(ctx, c, args[0])
			if err != nil {
				return err
			}
			return a.startWork(ctx, c, http.MethodPost, "/volumes/"+seg(id)+"/detach", nil, &o, false)
		},
	}
	o.bind(cmd, true)
	return cmd
}

func (a *app) volumeDeleteCmd() *cobra.Command {
	var g guardOpts
	cmd := &cobra.Command{
		Use:   "delete <volume>",
		Short: "Delete a volume and its data, for good",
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
			id, err := a.resolveVolume(ctx, c, args[0])
			if err != nil {
				return err
			}
			path := "/volumes/" + seg(id)
			return a.runGuarded(ctx, c, guarded{kind: "volume", resource: path, method: http.MethodDelete, path: path, typed: true, hasDryRun: true, action: "DELETE"}, &g)
		},
	}
	g.bind(cmd, true, true)
	return cmd
}
