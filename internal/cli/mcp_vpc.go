package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type (
	vpcInput struct {
		VPCID string `json:"vpc_id" jsonschema:"VPC ID (digits, from vpc_list)"`
	}
	vpcCreateInput struct {
		Project string `json:"project,omitempty" jsonschema:"project ID; may be left out when the token has one project"`
		Name    string `json:"name" jsonschema:"VPC name, 1-63 characters"`
		writeInput
	}
	vpcNATCreateInput struct {
		VPCID        string `json:"vpc_id" jsonschema:"VPC ID (digits, works on both Default VPC and Custom VPC)"`
		Name         string `json:"name" jsonschema:"NAT Gateway name, 1-63 characters"`
		PlanSlug     string `json:"plan_slug,omitempty" jsonschema:"NAT Gateway plan slug from vpc_nat_plans (default metered)"`
		ReservedIP   string `json:"reserved_ip,omitempty" jsonschema:"optional unassigned Reserved IP IPv4 address to pin as the public egress IPv4 (uses a free random public IPv4 when omitted)"`
		ReservedIPID *int64 `json:"reserved_ip_id,omitempty" jsonschema:"optional Reserved IP numeric ID (prefer reserved_ip)"`
		Confirm      bool   `json:"confirm,omitempty" jsonschema:"must be true: a VPC NAT Gateway costs 190 THB/month (0.32 THB/hour) including 100 GB/month free egress"`
	}
	vpcDeleteInput struct {
		VPCID      string `json:"vpc_id" jsonschema:"VPC ID (digits)"`
		ExpectName string `json:"expect_name" jsonschema:"exact current name of the VPC or NAT Gateway; nothing is sent when it differs"`
		Confirm    bool   `json:"confirm" jsonschema:"must be true to delete"`
	}
)

// registerVPCTools adds the VPC and NAT Gateway toolset for what the token may do.
func (s *mcpServer) registerVPCTools(server *mcp.Server) {
	add(s, server, "vpc", "vpc_list", "List the VPCs of a project (Default VPC first, then Custom VPCs). Every Cloud Server always includes a Private IPv4 in its VPC. VPCs are free.", readOnly,
		func(ctx context.Context, in projectInput) (*mcp.CallToolResult, error) {
			return s.call(ctx, http.MethodGet, "/vpcs", query("project_id", in.Project), nil)
		})
	add(s, server, "vpc", "vpc_get", "Show one VPC by ID.", readOnly,
		func(ctx context.Context, in vpcInput) (*mcp.CallToolResult, error) {
			id, err := vpcID(in.VPCID)
			if err != nil {
				return nil, err
			}
			return s.call(ctx, http.MethodGet, "/vpcs/"+seg(id), nil, nil)
		})
	add(s, server, "vpc", "vpc_nat_plans", "List available VPC NAT Gateway plans with THB hourly fee (0.32 THB/hour), monthly cap (190 THB/month), included free egress GiB (100 GB/month), and overage tiers.", readOnly,
		func(ctx context.Context, _ noInput) (*mcp.CallToolResult, error) {
			return s.call(ctx, http.MethodGet, "/vpcs/nat-plans", nil, nil)
		})
	add(s, server, "vpc", "vpc_nat_get", "Show the NAT Gateway of a VPC (works on both Default VPC and Custom VPC).", readOnly,
		func(ctx context.Context, in vpcInput) (*mcp.CallToolResult, error) {
			id, err := vpcID(in.VPCID)
			if err != nil {
				return nil, err
			}
			return s.call(ctx, http.MethodGet, "/vpcs/"+seg(id)+"/nat-gateway", nil, nil)
		})
	if s.opts.allowWrite && s.may("servers", 2) {
		add(s, server, "vpc", "vpc_create", "Create a custom VPC in a project (the platform picks a /21 CIDR block). VPCs are free.", writeAnn,
			func(ctx context.Context, in vpcCreateInput) (*mcp.CallToolResult, error) {
				if in.Name == "" {
					return nil, errors.New("name is required")
				}
				project := in.Project
				if project == "" {
					var err error
					if project, err = s.a.projectID(ctx, s.c); err != nil {
						return nil, err
					}
				}
				return s.write(ctx, http.MethodPost, "/vpcs", map[string]any{"project_id": project, "name": in.Name}, false, in.IdempotencyKey)
			})
		add(s, server, "vpc", "vpc_nat_create", "Create a NAT Gateway for a VPC (works on both Default VPC and Custom VPC) to provide outbound internet egress for private-only servers. Costs 190 THB/month (0.32 THB/hour) including 100 GB/month free egress. Ask the person first, then pass confirm=true.", writeAnn,
			func(ctx context.Context, in vpcNATCreateInput) (*mcp.CallToolResult, error) {
				id, err := vpcID(in.VPCID)
				if err != nil {
					return nil, err
				}
				if in.Name == "" {
					return nil, errors.New("name is required")
				}
				if !in.Confirm {
					return nil, errors.New("creating a VPC NAT Gateway costs 190 THB/month (0.32 THB/hour, including 100 GB/month free egress): tell the person, then call again with confirm=true")
				}
				plan := in.PlanSlug
				if plan == "" {
					plan = "metered"
				}
				body := map[string]any{"name": in.Name, "plan_slug": plan}
				if strings.TrimSpace(in.ReservedIP) != "" {
					ip, err := address(in.ReservedIP)
					if err != nil {
						return nil, err
					}
					body["ip_mode"] = "reserved"
					body["reserved_ip"] = ip
				} else if in.ReservedIPID != nil && *in.ReservedIPID > 0 {
					body["ip_mode"] = "reserved"
					body["reserved_ip_id"] = *in.ReservedIPID
				} else {
					body["ip_mode"] = "random"
				}
				return s.call(ctx, http.MethodPost, "/vpcs/"+seg(id)+"/nat-gateway", nil, body)
			})
	}
	if s.opts.allowDelete && s.may("servers", 3) {
		add(s, server, "vpc", "vpc_delete", "Delete a custom VPC for good (delete its subnets first; the Default VPC cannot be deleted). Needs the current VPC name in expect_name and confirm=true.", destructive,
			func(ctx context.Context, in vpcDeleteInput) (*mcp.CallToolResult, error) {
				id, err := vpcID(in.VPCID)
				if err != nil {
					return nil, err
				}
				if !in.Confirm {
					return nil, errors.New("deleting a VPC cannot be undone: ask the person, then call again with confirm=true")
				}
				if in.ExpectName == "" {
					return nil, errors.New("expect_name is required")
				}
				var v struct {
					Name string `json:"name"`
				}
				if err := getJSON(ctx, s.c, "/vpcs/"+seg(id), nil, &v); err != nil {
					return nil, err
				}
				if v.Name != in.ExpectName {
					return nil, fmt.Errorf("expect_name %q does not match the current VPC name %q; nothing was sent", in.ExpectName, v.Name)
				}
				return s.call(ctx, http.MethodDelete, "/vpcs/"+seg(id), nil, nil)
			})
		add(s, server, "vpc", "vpc_nat_delete", "Delete the NAT Gateway of a VPC for good (removes outbound internet egress for private-only servers in that VPC). Needs the current NAT Gateway name in expect_name and confirm=true.", destructive,
			func(ctx context.Context, in vpcDeleteInput) (*mcp.CallToolResult, error) {
				id, err := vpcID(in.VPCID)
				if err != nil {
					return nil, err
				}
				if !in.Confirm {
					return nil, errors.New("deleting a VPC NAT Gateway stops outbound internet egress for private-only servers in that VPC: ask the person, then call again with confirm=true")
				}
				if in.ExpectName == "" {
					return nil, errors.New("expect_name is required")
				}
				var g struct {
					Name string `json:"name"`
				}
				if err := getJSON(ctx, s.c, "/vpcs/"+seg(id)+"/nat-gateway", nil, &g); err != nil {
					return nil, err
				}
				if g.Name != in.ExpectName {
					return nil, fmt.Errorf("expect_name %q does not match the current NAT Gateway name %q; nothing was sent", in.ExpectName, g.Name)
				}
				return s.call(ctx, http.MethodDelete, "/vpcs/"+seg(id)+"/nat-gateway", nil, nil)
			})
	}
}
