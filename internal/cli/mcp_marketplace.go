package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type (
	marketAppInput struct {
		App string `json:"app" jsonschema:"the slug of the app, such as n8n or claude-code"`
	}
	installListInput struct {
		Project string `json:"project,omitempty" jsonschema:"project ID; may be left out when the token has one project"`
		Server  string `json:"server,omitempty" jsonschema:"only the installs of this server (ID or hostname)"`
		Cursor  string `json:"cursor,omitempty" jsonschema:"next_cursor of the page before"`
	}
	installInput struct {
		Install string `json:"install" jsonschema:"the install, by its ID or its ref"`
	}
	installCheckInput struct {
		Apps      []string `json:"apps,omitempty" jsonschema:"app slugs to install (required unless bundle is set)"`
		Bundle    string   `json:"bundle,omitempty" jsonschema:"bundle slug from marketplace_bundle_list"`
		Project   string   `json:"project,omitempty" jsonschema:"project ID; may be left out when the token has one project"`
		Server    string   `json:"server,omitempty" jsonschema:"existing server ID or hostname (omit to check a new server)"`
		Target    string   `json:"target,omitempty" jsonschema:"cloud_server (default) or container_app"`
		Plan      string   `json:"plan,omitempty" jsonschema:"plan slug for a new server (smallest fitting plan if omitted)"`
		Hostname  string   `json:"hostname,omitempty" jsonschema:"hostname for a new server"`
		SSHKeyIDs []string `json:"ssh_key_ids,omitempty" jsonschema:"SSH key UUIDs for a new server"`
		Timezone  string   `json:"timezone,omitempty" jsonschema:"timezone for a new server (e.g. Asia/Bangkok)"`
	}
	installCreateAppInput struct {
		App         string `json:"app" jsonschema:"app slug from marketplace_app_list"`
		AcceptTerms string `json:"accept_terms" jsonschema:"consent.text_id from marketplace_app_get; pass only after the person has seen and accepted the terms"`
	}
	installCreateInput struct {
		Apps      []installCreateAppInput `json:"apps" jsonschema:"apps to install, each with accept_terms from marketplace_app_get"`
		Bundle    string                  `json:"bundle,omitempty" jsonschema:"optional bundle slug"`
		Project   string                  `json:"project,omitempty" jsonschema:"project ID; may be left out when the token has one project"`
		Server    string                  `json:"server,omitempty" jsonschema:"existing server ID or hostname (omit to create a new server)"`
		Target    string                  `json:"target,omitempty" jsonschema:"cloud_server (default) or container_app"`
		Plan      string                  `json:"plan,omitempty" jsonschema:"plan slug for a new server"`
		Hostname  string                  `json:"hostname,omitempty" jsonschema:"hostname for a new server"`
		SSHKeyIDs []string                `json:"ssh_key_ids,omitempty" jsonschema:"SSH key UUIDs for a new server"`
		Timezone  string                  `json:"timezone,omitempty" jsonschema:"timezone for a new server (e.g. Asia/Bangkok)"`
		DryRun    *bool                   `json:"dry_run,omitempty" jsonschema:"true (the default) only checks gates and returns the price; false starts the install, which costs money"`
		writeInput
	}
	installUninstallInput struct {
		Install    string `json:"install" jsonschema:"the install ID"`
		ExpectName string `json:"expect_name" jsonschema:"the install's ref (or ID if ref is empty); nothing is sent when it differs"`
		Confirm    bool   `json:"confirm" jsonschema:"must be true; all installed apps and their data are removed (the server stays)"`
		DryRun     bool   `json:"dry_run,omitempty" jsonschema:"true only shows what would be removed"`
	}
)

// registerMarketplaceTools adds the toolset of the Marketplace: its catalog, pre-flight checks, installs, and uninstall.
func (s *mcpServer) registerMarketplaceTools(server *mcp.Server) {
	add(s, server, "marketplace", "marketplace_app_list", "List the apps of the Marketplace (AI agents, n8n, databases, Windows Cloud PC apps...) with where they install (targets) and the smallest plan of a new server and its monthly price (price_from). The apps cost nothing more than what they run on.", readOnly,
		func(ctx context.Context, _ noInput) (*mcp.CallToolResult, error) {
			return s.call(ctx, http.MethodGet, "/marketplace/apps", nil, nil)
		})
	add(s, server, "marketplace", "marketplace_app_get", "Show an app of the Marketplace: what it needs and brings, its terms (consent.text: the words an install accepts, consent.text_id their version) and how to use it once installed.", readOnly,
		func(ctx context.Context, in marketAppInput) (*mcp.CallToolResult, error) {
			return s.call(ctx, http.MethodGet, "/marketplace/apps/"+seg(in.App), nil, nil)
		})
	add(s, server, "marketplace", "marketplace_bundle_list", "List ready-made Marketplace bundles (apps installed together on one server, including AI agent bundles and Cloud PC bundles).", readOnly,
		func(ctx context.Context, _ noInput) (*mcp.CallToolResult, error) {
			return s.call(ctx, http.MethodGet, "/marketplace/bundles", nil, nil)
		})
	add(s, server, "marketplace", "marketplace_install_check", "Pre-flight check for a Marketplace install (changes nothing): verifies gates (credit, quota, plan, agent), selects the smallest fitting plan, and returns the exact THB price.", readOnly,
		func(ctx context.Context, in installCheckInput) (*mcp.CallToolResult, error) {
			body := map[string]any{}
			if len(in.Apps) > 0 {
				apps := make([]map[string]any, 0, len(in.Apps))
				for _, slug := range in.Apps {
					apps = append(apps, map[string]any{"app": slug})
				}
				body["apps"] = apps
			}
			if in.Bundle != "" {
				body["bundle"] = in.Bundle
			}
			if in.Project != "" {
				body["project_id"] = in.Project
			}
			if in.Server != "" {
				sid, err := s.a.resolveServer(ctx, s.c, in.Server)
				if err != nil {
					return nil, err
				}
				body["server_id"] = sid
			}
			if in.Target != "" {
				body["target"] = in.Target
			}
			if in.Plan != "" {
				body["plan"] = in.Plan
			}
			if in.Hostname != "" {
				body["hostname"] = in.Hostname
			}
			if len(in.SSHKeyIDs) > 0 {
				body["ssh_key_ids"] = in.SSHKeyIDs
			}
			if in.Timezone != "" {
				body["timezone"] = in.Timezone
			}
			return s.call(ctx, http.MethodPost, "/marketplace/installs/check", nil, body)
		})
	add(s, server, "marketplace", "install_list", "List the Marketplace installs of a project or of one server, newest first: status (creating, running, succeeded, partial, failed...), server and apps.", readOnly,
		func(ctx context.Context, in installListInput) (*mcp.CallToolResult, error) {
			q := query("project_id", in.Project)
			if q == nil {
				q = url.Values{}
			}
			if in.Server != "" {
				id, err := s.a.resolveServer(ctx, s.c, in.Server)
				if err != nil {
					return nil, err
				}
				q = url.Values{"server_id": {id}}
			}
			if in.Cursor != "" {
				q.Set("cursor", in.Cursor)
			}
			return s.call(ctx, http.MethodGet, "/marketplace/installs", q, nil)
		})
	add(s, server, "marketplace", "install_get", "Show a Marketplace install: its status, server, and each app with its status, address (web.url), remote access, the keys of its secrets (never their values) and what may be done now. Ask again while it is creating, connecting or running.", readOnly,
		func(ctx context.Context, in installInput) (*mcp.CallToolResult, error) {
			id, err := s.a.resolveInstall(ctx, s.c, in.Install)
			if err != nil {
				return nil, err
			}
			return s.call(ctx, http.MethodGet, "/marketplace/installs/"+seg(id), nil, nil)
		})
	if s.opts.allowWrite && s.may("marketplace", 2) {
		add(s, server, "marketplace", "marketplace_install_create", "Install Marketplace apps on a new server (needs servers:manage), an existing server, or as a Container App (needs containers:manage). By default dry_run=true checks gates and returns the THB price. Show the person each app's terms from marketplace_app_get and pass accept_terms (consent.text_id) only after they accept.", writeAnn,
			func(ctx context.Context, in installCreateInput) (*mcp.CallToolResult, error) {
				if len(in.Apps) == 0 {
					return nil, errors.New("apps must list at least one app with accept_terms")
				}
				apps := make([]map[string]any, 0, len(in.Apps))
				for _, item := range in.Apps {
					if item.App == "" {
						return nil, errors.New("each app entry requires app slug")
					}
					entry := map[string]any{"app": item.App}
					if item.AcceptTerms != "" {
						entry["accept_terms"] = item.AcceptTerms
					}
					apps = append(apps, entry)
				}
				body := map[string]any{"apps": apps}
				if in.Bundle != "" {
					body["bundle"] = in.Bundle
				}
				if in.Project != "" {
					body["project_id"] = in.Project
				}
				if in.Server != "" {
					sid, err := s.a.resolveServer(ctx, s.c, in.Server)
					if err != nil {
						return nil, err
					}
					body["server_id"] = sid
				}
				if in.Target != "" {
					body["target"] = in.Target
				}
				if in.Plan != "" {
					body["plan"] = in.Plan
				}
				if in.Hostname != "" {
					body["hostname"] = in.Hostname
				}
				if len(in.SSHKeyIDs) > 0 {
					body["ssh_key_ids"] = in.SSHKeyIDs
				}
				if in.Timezone != "" {
					body["timezone"] = in.Timezone
				}
				return s.write(ctx, http.MethodPost, "/marketplace/installs", body, dryRunDefault(in.DryRun), in.IdempotencyKey)
			})
	}
	if s.opts.allowDelete && s.may("marketplace", 3) {
		add(s, server, "marketplace", "install_uninstall", "Remove every app of a Marketplace install and their data from its server (the server stays and keeps billing until deleted). Needs the install ref (or ID) in expect_name and confirm=true.", destructive,
			func(ctx context.Context, in installUninstallInput) (*mcp.CallToolResult, error) {
				if !in.Confirm && !in.DryRun {
					return nil, errors.New("uninstalling deletes the apps and their data: ask the person, then call again with confirm=true")
				}
				if in.Install == "" || in.ExpectName == "" {
					return nil, errors.New("install and expect_name are required")
				}
				id, err := s.a.resolveInstall(ctx, s.c, in.Install)
				if err != nil {
					return nil, err
				}
				var inst struct {
					ID  string `json:"id"`
					Ref string `json:"ref"`
				}
				if err := getJSON(ctx, s.c, "/marketplace/installs/"+seg(id), nil, &inst); err != nil {
					return nil, err
				}
				want := inst.Ref
				if want == "" {
					want = inst.ID
				}
				if strings.TrimSpace(in.ExpectName) != want && strings.TrimSpace(in.ExpectName) != inst.ID {
					return nil, fmt.Errorf("expect_name %q does not match install %q; nothing was sent", in.ExpectName, want)
				}
				var q url.Values
				if in.DryRun {
					q = url.Values{"dry_run": {"true"}}
				}
				return s.call(ctx, http.MethodDelete, "/marketplace/installs/"+seg(id), q, nil)
			})
	}
}
