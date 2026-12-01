package cli

import (
	"context"
	"net/http"
	"net/url"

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
)

// registerMarketplaceTools adds the toolset of the Marketplace: its catalog and the installs, to read.
func (s *mcpServer) registerMarketplaceTools(server *mcp.Server) {
	add(s, server, "marketplace", "marketplace_app_list", "List the apps of the Marketplace (AI agents, n8n, databases...) with where they install (targets) and the smallest plan of a new server and its monthly price (price_from). The apps cost nothing more than what they run on.", readOnly,
		func(ctx context.Context, _ noInput) (*mcp.CallToolResult, error) {
			return s.call(ctx, http.MethodGet, "/marketplace/apps", nil, nil)
		})
	add(s, server, "marketplace", "marketplace_app_get", "Show an app of the Marketplace: what it needs and brings, its terms (consent.text: the words an install accepts, consent.text_id their version) and how to use it once installed. Installing is done with xverctl app install, after the person accepts the terms.", readOnly,
		func(ctx context.Context, in marketAppInput) (*mcp.CallToolResult, error) {
			return s.call(ctx, http.MethodGet, "/marketplace/apps/"+seg(in.App), nil, nil)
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
}
