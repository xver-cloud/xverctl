package cli

import (
	"net/http"
	"regexp"

	"github.com/spf13/cobra"

	"github.com/xver-cloud/xverctl/internal/api"
	"github.com/xver-cloud/xverctl/internal/exitcode"
	"github.com/xver-cloud/xverctl/internal/output"
)

var (
	vpcIDRe     = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)
	vpcCols     = output.Cols("ID=id", "NAME=name", "CIDR=block_cidr", "DEFAULT=is_default", "STATUS=status", "CREATED=created_at")
	natPlanCols = output.Cols("SLUG=slug", "NAME=name", "HOURLY=hourly_price", "MONTHLY_CAP=monthly_cap", "INCLUDED_GB=included_gb", "AVAILABLE=available")
)

func vpcID(arg string) (string, error) {
	if !vpcIDRe.MatchString(arg) {
		return "", fail(exitcode.Usage, "usage_error", "%q is not a VPC ID; a VPC ID is digits", output.Clean(arg))
	}
	return arg, nil
}

func (a *app) vpcCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "vpc",
		Aliases: []string{"vpcs"},
		Short:   "Manage VPCs and VPC NAT Gateways",
		Long: `Manage VPCs (Default VPC and Custom VPCs) and VPC NAT Gateways.

Every Cloud Server always includes a Private IPv4 in its VPC. VPCs themselves are free; custom VPCs
receive a platform-assigned /21 CIDR block.

A VPC NAT Gateway provides outbound internet egress for private-only servers (created with
'server create --no-public-ipv4') on both Default VPC and Custom VPCs. The metered plan is
190 THB/month (0.32 THB/hour) including 100 GB/month free egress, with a free random public IPv4
or a pinned Reserved IP.

The token needs servers:read to list and inspect VPCs and NAT Gateways, servers:manage to create
VPCs and NAT Gateways, and servers:delete to delete them.`,
		Example: `  xverctl vpc list -o json
  xverctl vpc create --name prod-vpc -o json
  xverctl vpc nat-plans -o json
  xverctl vpc nat create 123 --name prod-nat --plan metered -o json
  xverctl vpc nat get 123 -o json
  xverctl vpc nat delete 123 --yes`,
	}
	cmd.AddCommand(
		a.vpcListCmd(),
		a.vpcGetCmd(),
		a.vpcCreateCmd(),
		a.vpcDeleteCmd(),
		a.vpcNATPlansCmd(),
		a.vpcNATCmd(),
	)
	return cmd
}

func (a *app) vpcListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List the VPCs of a project",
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
			res, err := c.Do(ctx, api.Request{Method: http.MethodGet, Path: "/vpcs", Query: q})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, vpcCols)
		},
	}
}

func (a *app) vpcGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <vpc-id>",
		Short: "Show a VPC",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := vpcID(args[0])
			if err != nil {
				return err
			}
			c, err := a.api()
			if err != nil {
				return err
			}
			return a.get(cmd.Context(), c, "/vpcs/"+seg(id))
		},
	}
}

func (a *app) vpcCreateCmd() *cobra.Command {
	var (
		o    writeOpts
		name string
	)
	cmd := &cobra.Command{
		Use:   "create --name <name>",
		Short: "Create a custom VPC (free; platform assigns a /21 block)",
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
			key, err := o.key()
			if err != nil {
				return err
			}
			res, err := c.Do(ctx, api.Request{
				Method:         http.MethodPost,
				Path:           "/vpcs",
				Body:           map[string]any{"project_id": project, "name": name},
				IdempotencyKey: key,
			})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "VPC name, 1-63 characters (required)")
	_ = cmd.MarkFlagRequired("name")
	o.bind(cmd, false)
	return cmd
}

func (a *app) vpcDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <vpc-id>",
		Short: "Delete a custom VPC (delete its subnets first; Default VPC cannot be deleted)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.requireConfirmable(yes); err != nil {
				return err
			}
			id, err := vpcID(args[0])
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			if !yes {
				s, err := describe(ctx, c, "VPC", "/vpcs/"+seg(id))
				if err != nil {
					return err
				}
				a.note("You are about to DELETE %s.", s)
				if err := a.askTyped(s.Name); err != nil {
					return err
				}
			}
			if _, err := c.Do(ctx, api.Request{Method: http.MethodDelete, Path: "/vpcs/" + seg(id)}); err != nil {
				return err
			}
			if a.format() == output.Table {
				a.note("Deleted VPC %s.", id)
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

func (a *app) vpcNATPlansCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "nat-plans",
		Short: "List available VPC NAT Gateway plans and pricing",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			res, err := c.Do(cmd.Context(), api.Request{Method: http.MethodGet, Path: "/vpcs/nat-plans"})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, natPlanCols)
		},
	}
}

func (a *app) vpcNATCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "nat",
		Aliases: []string{"nat-gateway"},
		Short:   "Manage a VPC NAT Gateway (works on Default VPC and Custom VPC)",
	}
	cmd.AddCommand(
		a.vpcNATGetCmd(),
		a.vpcNATCreateCmd(),
		a.vpcNATDeleteCmd(),
	)
	return cmd
}

func (a *app) vpcNATGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <vpc-id>",
		Short: "Show the NAT Gateway of a VPC",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := vpcID(args[0])
			if err != nil {
				return err
			}
			c, err := a.api()
			if err != nil {
				return err
			}
			return a.get(cmd.Context(), c, "/vpcs/"+seg(id)+"/nat-gateway")
		},
	}
}

func (a *app) vpcNATCreateCmd() *cobra.Command {
	var (
		name         string
		plan         string
		reservedIP   string
		reservedIPID int64
	)
	cmd := &cobra.Command{
		Use:   "create <vpc-id> --name <name>",
		Short: "Create a NAT Gateway for a VPC (190 THB/mo, 0.32 THB/hr, 100 GB/mo free egress)",
		Long: `Create a NAT Gateway for a VPC (works on both Default VPC and Custom VPC).

Provides outbound internet egress for private-only servers in the VPC. Costs 190 THB/month
(0.32 THB/hour) including 100 GB/month free egress. Uses a free random public IPv4 by default,
or pass --reserved-ip-id to pin an unassigned Reserved IP.`,
		Example: `  xverctl vpc nat create 123 --name prod-nat --plan metered
  xverctl vpc nat create 123 --name prod-nat --plan metered --reserved-ip-id 42`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := vpcID(args[0])
			if err != nil {
				return err
			}
			c, err := a.api()
			if err != nil {
				return err
			}
			body := map[string]any{"name": name}
			if plan != "" {
				body["plan_slug"] = plan
			}
			if cmd.Flags().Changed("reserved-ip") {
				ip, err := address(reservedIP)
				if err != nil {
					return err
				}
				body["ip_mode"] = "reserved"
				body["reserved_ip"] = ip
			} else if cmd.Flags().Changed("reserved-ip-id") {
				if reservedIPID <= 0 {
					return fail(exitcode.Usage, "usage_error", "--reserved-ip-id must be a positive integer")
				}
				body["ip_mode"] = "reserved"
				body["reserved_ip_id"] = reservedIPID
			} else {
				body["ip_mode"] = "random"
			}
			res, err := c.Do(cmd.Context(), api.Request{
				Method: http.MethodPost,
				Path:   "/vpcs/" + seg(id) + "/nat-gateway",
				Body:   body,
			})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "NAT Gateway name, 1-63 characters (required)")
	cmd.Flags().StringVar(&plan, "plan", "metered", "NAT Gateway plan slug (see 'xverctl vpc nat-plans')")
	cmd.Flags().StringVar(&reservedIP, "reserved-ip", "", "Unassigned Reserved IP IPv4 address to pin as the NAT Gateway's public IPv4 (uses random IP when omitted)")
	cmd.Flags().Int64Var(&reservedIPID, "reserved-ip-id", 0, "Reserved IP ID to pin as the NAT Gateway's public IPv4 (deprecated: prefer --reserved-ip)")
	_ = cmd.MarkFlagRequired("name")
	return cmd
}

func (a *app) vpcNATDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <vpc-id>",
		Short: "Delete the NAT Gateway of a VPC",
		Long: `Delete the NAT Gateway of a VPC. Removes outbound internet egress for private-only servers in the VPC.
Random IPs return to the pool; Reserved IPs stay unassigned in the account.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.requireConfirmable(yes); err != nil {
				return err
			}
			id, err := vpcID(args[0])
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			if !yes {
				s, err := describe(ctx, c, "VPC NAT Gateway", "/vpcs/"+seg(id)+"/nat-gateway")
				if err != nil {
					return err
				}
				a.note("You are about to DELETE %s (outbound internet egress for private-only servers in VPC %s will stop).", s, id)
				if err := a.askTyped(s.Name); err != nil {
					return err
				}
			}
			if _, err := c.Do(ctx, api.Request{Method: http.MethodDelete, Path: "/vpcs/" + seg(id) + "/nat-gateway"}); err != nil {
				return err
			}
			if a.format() == output.Table {
				a.note("Deleted NAT Gateway for VPC %s.", id)
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}
