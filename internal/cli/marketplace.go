package cli

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/xver-cloud/xverctl/internal/api"
	"github.com/xver-cloud/xverctl/internal/exitcode"
	"github.com/xver-cloud/xverctl/internal/output"
)

// The Marketplace: 'xverctl app' reads the catalog and installs apps; 'xverctl install' looks after what
// was installed.

var (
	marketAppCols     = output.Cols("SLUG=slug", "NAME=name", "CATEGORY=category", "TARGETS=targets", "FROM_PLAN=price_from.plan", "MONTHLY=price_from.monthly", "INSTALLABLE=installable")
	marketBundleCols  = output.Cols("SLUG=slug", "NAME=name.en", "APPS=apps", "FROM_PLAN=price_from.plan", "MONTHLY=price_from.monthly")
	installCols       = output.Cols("ID=id", "REF=ref", "STATUS=status", "TARGET=target", "HOSTNAME=hostname", "IPV4=ipv4", "SERVER=server_id", "CREATED=created_at")
	installCheckCols  = output.Cols("CHECK=code", "OK=ok", "MISSING=missing", "APPS=apps")
	installDoneStates = []string{"succeeded", "partial", "failed", "server_failed", "released", "uninstalled", "uninstall_failed"}
)

func (a *app) marketAppCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "app",
		Aliases: []string{"apps", "marketplace"},
		Short:   "Marketplace: install apps (AI agents, n8n, databases...) on a new server, a server you have, or as a Container App",
		Long: `The Marketplace installs apps for you: on a new Cloud Server (created with them), on a server you have
whose XVer agent is connected (--server), or one app as a Container App (--container). The apps cost
nothing more than the server or the Container App they run on.

Every app has terms of its owner (a vendor's product such as Claude Code uses your own account with
them). Installing accepts them: 'xverctl app terms <app>' shows the words, and --accept-terms sends
their version (text_id) with the request; the proof of consent records this token. Without a terminal
--accept-terms is required.

The token needs marketplace:read to look, marketplace:manage to install (servers:manage too for a new
server, containers:manage for a Container App), marketplace:delete to uninstall, and
marketplace:secrets to read an app's secrets ('xverctl install secret'). The catalog needs no token.`,
		Example: `  xverctl app list
  xverctl app terms claude-code
  xverctl app install n8n --plan s-2vcpu-4gb --accept-terms --wait
  xverctl app install postgresql --server db-01 --accept-terms --remote-allow 203.0.113.10/32 --wait
  xverctl app install vaultwarden --container --accept-terms --dry-run
  xverctl install list
  xverctl install secret <install> n8n`,
	}
	cmd.AddCommand(a.marketAppListCmd(), a.marketAppGetCmd(), a.marketAppTermsCmd(), a.marketBundlesCmd(), a.marketCheckCmd(), a.marketInstallCmd())
	return cmd
}

func (a *app) marketAppListCmd() *cobra.Command {
	var category string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the apps of the Marketplace with their smallest plan and its price",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.publicAPI()
			if err != nil {
				return err
			}
			res, err := c.Do(cmd.Context(), api.Request{Method: http.MethodGet, Path: "/marketplace/apps"})
			if err != nil {
				return err
			}
			doc := res.Body
			if category != "" {
				var l struct {
					Data       []map[string]any `json:"data"`
					Categories any              `json:"categories"`
					MaxApps    any              `json:"max_apps"`
				}
				if err := json.Unmarshal(doc, &l); err != nil {
					return err
				}
				l.Data = slices.DeleteFunc(l.Data, func(m map[string]any) bool { return m["category"] != category })
				doc, _ = json.Marshal(l)
			}
			return a.printer().Raw(doc, marketAppCols)
		},
	}
	cmd.Flags().StringVar(&category, "category", "", "only apps of this category (ai-agents, coding-agents, databases...)")
	return cmd
}

func (a *app) marketAppGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <app>",
		Short: "Show an app: what it needs, what it brings, its terms and how to use it once installed",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.publicAPI()
			if err != nil {
				return err
			}
			return a.get(cmd.Context(), c, "/marketplace/apps/"+seg(args[0]))
		},
	}
}

// marketConsent is the part of an app that its terms are.
type marketConsent struct {
	Slug    string `json:"slug"`
	Name    string `json:"name"`
	Vendor  string `json:"vendor"`
	Targets []string
	Terms   struct {
		URL     string `json:"url"`
		Privacy string `json:"privacy"`
	} `json:"terms"`
	Consent struct {
		TextID string `json:"text_id"`
		Kind   string `json:"kind"`
		Text   struct {
			EN consentLines `json:"en"`
			TH consentLines `json:"th"`
		} `json:"text"`
	} `json:"consent"`
	Web    *struct{} `json:"web"`
	Remote *struct{} `json:"remote"`
}

type consentLines struct {
	Box       string `json:"box"`
	Statement string `json:"statement"`
	Full      string `json:"full"`
	Warning   string `json:"warning"`
	Access    string `json:"access"`
	Note      string `json:"note"`
}

func (l consentLines) lines(termsURL string) []string {
	box := strings.NewReplacer("<terms>", "", "</terms>", "").Replace(l.Box)
	if termsURL != "" {
		box += " (" + termsURL + ")"
	}
	out := []string{box, l.Statement, l.Full}
	for _, s := range []string{l.Warning, l.Note, l.Access} {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (a *app) consentOf(ctx context.Context, c *api.Client, slug string) (*marketConsent, error) {
	var m marketConsent
	if err := getJSON(ctx, c, "/marketplace/apps/"+seg(slug), nil, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// thai says whether the person reads Thai (XVER_LANG or LANG th).
func (a *app) thai() bool {
	for _, v := range []string{a.Getenv("XVER_LANG"), a.Getenv("LANG")} {
		if strings.HasPrefix(strings.ToLower(v), "th") {
			return true
		}
	}
	return false
}

func (a *app) termsText(m *marketConsent) string {
	l := m.Consent.Text.EN
	if a.thai() {
		l = m.Consent.Text.TH
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Terms of %s (text_id %s):\n", output.Clean(m.Name), m.Consent.TextID)
	for _, line := range l.lines(m.Terms.URL) {
		fmt.Fprintf(&b, "  %s\n", output.Clean(line))
	}
	if m.Terms.Privacy != "" {
		fmt.Fprintf(&b, "  Privacy: %s\n", output.Clean(m.Terms.Privacy))
	}
	return b.String()
}

func (a *app) marketAppTermsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "terms <app>",
		Short: "Show the terms an install of the app accepts, and their version (text_id)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.publicAPI()
			if err != nil {
				return err
			}
			m, err := a.consentOf(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			if a.format() != output.Table {
				doc, _ := json.Marshal(map[string]any{"app": m.Slug, "text_id": m.Consent.TextID, "kind": m.Consent.Kind, "terms_url": m.Terms.URL,
					"privacy_url": m.Terms.Privacy, "text": m.Consent.Text})
				return a.printer().Raw(doc, nil)
			}
			_, err = fmt.Fprint(a.Out, a.termsText(m))
			return err
		},
	}
}

func (a *app) marketBundlesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "bundles",
		Short: "List bundles: apps installed together on one server (install them with --bundle)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.publicAPI()
			if err != nil {
				return err
			}
			res, err := c.Do(cmd.Context(), api.Request{Method: http.MethodGet, Path: "/marketplace/bundles"})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, marketBundleCols)
		},
	}
}

// installFlags are the flags of 'app install' and 'app check'.
type installFlags struct {
	server, plan, hostname, bundle, timezone string
	container, acceptTerms, private          bool
	sshKeys, terms, remoteAllow, webAllow    []string
	domain                                   string
}

func (f *installFlags) bind(cmd *cobra.Command, consent bool) {
	fl := cmd.Flags()
	fl.StringVar(&f.server, "server", "", "install on this server (ID or hostname) instead of a new one; its XVer agent must be connected")
	fl.BoolVar(&f.container, "container", false, "install the app as a Container App of the project")
	fl.StringVar(&f.plan, "plan", "", "plan of the new server (the smallest the apps fit on when left out)")
	fl.StringVar(&f.hostname, "hostname", "", "hostname of the new server (named after the apps when left out)")
	fl.StringArrayVar(&f.sshKeys, "ssh-key", nil, "SSH key (ID or name) for the new server (repeatable)")
	fl.StringVar(&f.timezone, "timezone", "", "time zone of the new server (Asia/Bangkok)")
	fl.StringVar(&f.bundle, "bundle", "", "install a bundle of the catalog (its apps, without naming them)")
	fl.StringVar(&f.domain, "domain", "", "a web app opens at this domain (an A record to the server) instead of the server's IP")
	fl.BoolVar(&f.private, "private", false, "do not open a web app from the internet")
	fl.StringArrayVar(&f.webAllow, "web-allow", nil, "only this address or CIDR may open the web app (repeatable)")
	fl.StringArrayVar(&f.remoteAllow, "remote-allow", nil, "a database takes connections from this address or CIDR (repeatable)")
	if consent {
		fl.BoolVar(&f.acceptTerms, "accept-terms", false, "accept the current terms of every app ('xverctl app terms <app>' shows them)")
		fl.StringArrayVar(&f.terms, "terms", nil, "app=text_id: accept that version of an app's terms only (repeatable)")
	}
}

// installBody builds the body of createInstall and checkInstall.
func (a *app) installBody(ctx context.Context, c *api.Client, apps []string, f *installFlags, consent bool) (map[string]any, error) {
	if f.container && f.server != "" {
		return nil, fail(exitcode.Usage, "usage_error", "--container and --server do not go together")
	}
	if f.server != "" || f.container {
		for name, set := range map[string]bool{"--plan": f.plan != "", "--hostname": f.hostname != "", "--ssh-key": len(f.sshKeys) > 0, "--timezone": f.timezone != ""} {
			if set {
				return nil, fail(exitcode.Usage, "usage_error", "%s is for a new server", name)
			}
		}
	}
	if f.bundle != "" {
		var l struct {
			Data []struct {
				Slug string   `json:"slug"`
				Apps []string `json:"apps"`
			} `json:"data"`
		}
		if err := getJSON(ctx, c, "/marketplace/bundles", nil, &l); err != nil {
			return nil, err
		}
		i := slices.IndexFunc(l.Data, func(b struct {
			Slug string   `json:"slug"`
			Apps []string `json:"apps"`
		}) bool {
			return b.Slug == f.bundle
		})
		if i < 0 {
			return nil, fail(exitcode.NotFound, "resource_not_found", "no bundle %q in the Marketplace ('xverctl app bundles')", output.Clean(f.bundle))
		}
		for _, s := range l.Data[i].Apps {
			if !slices.Contains(apps, s) {
				apps = append(apps, s)
			}
		}
	}
	if len(apps) == 0 {
		return nil, fail(exitcode.Usage, "usage_error", "name at least one app ('xverctl app list'), or --bundle")
	}
	pinned := map[string]string{}
	for _, t := range f.terms {
		app, id, ok := strings.Cut(t, "=")
		if !ok || app == "" || id == "" {
			return nil, fail(exitcode.Usage, "usage_error", "--terms takes app=text_id")
		}
		pinned[app] = id
	}
	body := map[string]any{}
	items := []map[string]any{}
	var web, remote []string
	for _, slug := range apps {
		it := map[string]any{"app": slug}
		m, err := a.consentOf(ctx, c, slug)
		if err != nil {
			return nil, err
		}
		if m.Web != nil {
			web = append(web, slug)
		}
		if m.Remote != nil {
			remote = append(remote, slug)
		}
		if consent {
			switch id, ok := pinned[slug]; {
			case ok:
				it["accept_terms"] = id
			case f.acceptTerms:
				it["accept_terms"] = m.Consent.TextID
				a.note("%s", strings.TrimRight(a.termsText(m), "\n"))
			case a.InTTY:
				a.note("%s", strings.TrimRight(a.termsText(m), "\n"))
				if err := a.askYesNo("Accept the terms of " + output.Clean(m.Name) + "?"); err != nil {
					return nil, err
				}
				it["accept_terms"] = m.Consent.TextID
			default:
				return nil, fail(exitcode.Usage, "consent_required", "installing %s accepts its terms: read them with 'xverctl app terms %s', then add --accept-terms", output.Clean(slug), output.Clean(slug))
			}
		}
		items = append(items, it)
	}
	if f.domain != "" || f.private || len(f.webAllow) > 0 {
		if len(web) != 1 {
			return nil, fail(exitcode.Usage, "usage_error", "--domain, --private and --web-allow are for one web app; these apps have %d", len(web))
		}
		w := map[string]any{"public": !f.private}
		if f.domain != "" {
			w["domain"] = f.domain
		}
		if len(f.webAllow) > 0 {
			w["allow"] = f.webAllow
		}
		items[slices.Index(apps, web[0])]["web"] = w
	}
	if len(f.remoteAllow) > 0 {
		if len(remote) != 1 {
			return nil, fail(exitcode.Usage, "usage_error", "--remote-allow is for one database; these apps have %d", len(remote))
		}
		items[slices.Index(apps, remote[0])]["remote"] = map[string]any{"allow": f.remoteAllow}
	}
	body["apps"] = items
	if f.bundle != "" {
		body["bundle"] = f.bundle
	}
	switch {
	case f.server != "":
		id, err := a.resolveServer(ctx, c, f.server)
		if err != nil {
			return nil, err
		}
		body["server_id"] = id
	default:
		project, err := a.projectID(ctx, c)
		if err != nil {
			return nil, err
		}
		if project != "" {
			body["project_id"] = project
		}
		if f.container {
			body["target"] = "container_app"
			break
		}
		plan := f.plan
		if plan == "" {
			var chk struct {
				MinPlan *struct {
					Plan string `json:"plan"`
				} `json:"min_plan"`
			}
			probe := map[string]any{"apps": items, "plan": "s-1vcpu-1gb"}
			if project != "" {
				probe["project_id"] = project
			}
			if f.bundle != "" {
				probe["bundle"] = f.bundle
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodPost, Path: "/marketplace/installs/check", Body: probe})
			if err != nil {
				return nil, err
			}
			if json.Unmarshal(res.Body, &chk) != nil || chk.MinPlan == nil || chk.MinPlan.Plan == "" {
				return nil, fail(exitcode.Usage, "usage_error", "no plan fits these apps; choose one with --plan ('xverctl plan list')")
			}
			plan = chk.MinPlan.Plan
			a.note("Plan %s: the smallest the apps fit on (--plan to choose).", plan)
		}
		body["plan"] = plan
		if f.hostname != "" {
			body["hostname"] = f.hostname
		}
		if f.timezone != "" {
			body["timezone"] = f.timezone
		}
		if len(f.sshKeys) > 0 {
			ids := []string{}
			for _, k := range f.sshKeys {
				id, err := a.resolveSSHKey(ctx, c, k)
				if err != nil {
					return nil, err
				}
				ids = append(ids, id)
			}
			body["ssh_key_ids"] = ids
		}
	}
	return body, nil
}

func (a *app) marketCheckCmd() *cobra.Command {
	var f installFlags
	cmd := &cobra.Command{
		Use:   "check <app>...",
		Short: "Check an install: every gate (credit, quota, plan, agent...), the plan it needs and the price",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			body, err := a.installBody(cmd.Context(), c, args, &f, false)
			if err != nil {
				return err
			}
			res, err := c.Do(cmd.Context(), api.Request{Method: http.MethodPost, Path: "/marketplace/installs/check", Body: body})
			if err != nil {
				return err
			}
			if a.format() == output.Table {
				var chk struct {
					CanInstall bool            `json:"can_install"`
					Checks     json.RawMessage `json:"checks"`
					MinPlan    *struct {
						Plan string `json:"plan"`
					} `json:"min_plan"`
					Price *Price `json:"price"`
				}
				if json.Unmarshal(res.Body, &chk) == nil {
					if err := a.printer().Raw([]byte(`{"data":`+string(chk.Checks)+`}`), installCheckCols); err != nil {
						return err
					}
					if chk.MinPlan != nil {
						a.note("Smallest plan: %s", chk.MinPlan.Plan)
					}
					if chk.Price != nil {
						a.note("Price: %s", chk.Price)
					}
					a.note("Can install: %s", yesNo(chk.CanInstall))
					if !chk.CanInstall {
						return &exitError{code: exitcode.Conflict, err: errors.New("the install would not go through now: see the checks that are not ok")}
					}
					return nil
				}
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
	f.bind(cmd, false)
	return cmd
}

func (a *app) marketInstallCmd() *cobra.Command {
	var (
		f      installFlags
		o      writeOpts
		dryRun bool
	)
	cmd := &cobra.Command{
		Use:   "install <app>...",
		Short: "Install apps on a new server (the default), on a server you have (--server) or as a Container App (--container)",
		Long: `Installs the apps and prints the install. On a new server it creates the server (billed as any server;
--dry-run shows the price) and XVer adds what the apps need. The install runs in the background:
--wait follows it until it ends, or 'xverctl install get <id>'.

Installing accepts the terms of each app: --accept-terms accepts the version shown now ('xverctl app
terms <app>'), --terms app=text_id a version you read before; on a terminal it asks.`,
		Example: `  xverctl app install n8n --accept-terms --wait
  xverctl app install claude-code docker --plan s-2vcpu-4gb --hostname agents --accept-terms --dry-run
  xverctl app install postgresql --server db-01 --remote-allow 203.0.113.10/32 --accept-terms --wait
  xverctl app install vaultwarden --container --accept-terms --wait -o json`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			body, err := a.installBody(ctx, c, args, &f, true)
			if err != nil {
				return err
			}
			if dryRun {
				return a.dryRun(ctx, c, http.MethodPost, "/marketplace/installs", body)
			}
			key, err := o.key()
			if err != nil {
				return err
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodPost, Path: "/marketplace/installs", Body: body, IdempotencyKey: key})
			if err != nil {
				return err
			}
			return a.finishInstall(ctx, c, res.Body, &o)
		},
	}
	f.bind(cmd, true)
	o.bind(cmd, true)
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "check everything and show the price, installing nothing")
	return cmd
}

// installState is the part of an install that waiting reads.
type installState struct {
	ID     string `json:"id"`
	Ref    string `json:"ref"`
	Status string `json:"status"`
	Target string `json:"target"`
	IPv4   string `json:"ipv4"`
	Error  *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Container *struct {
		URL *string `json:"url"`
	} `json:"container"`
	Apps []struct {
		ID      string `json:"id"`
		App     string `json:"app"`
		Status  string `json:"status"`
		Step    string `json:"step"`
		Secrets []struct {
			Key string `json:"key"`
		} `json:"secrets"`
		Web *struct {
			URL string `json:"url"`
		} `json:"web"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Uninstall *struct {
			Status string `json:"status"`
		} `json:"uninstall"`
	} `json:"apps"`
}

func (s *installState) summary() string {
	parts := []string{s.Status}
	for _, it := range s.Apps {
		st := it.Status
		if it.Uninstall != nil {
			st = "uninstall " + it.Uninstall.Status
		} else if it.Step != "" && (it.Status == "installing" || it.Status == "verifying") {
			st += " (" + it.Step + ")"
		}
		parts = append(parts, it.App+": "+st)
	}
	return strings.Join(parts, ", ")
}

// finishInstall prints the answer of an install, or waits for its end when asked.
func (a *app) finishInstall(ctx context.Context, c *api.Client, body []byte, o *writeOpts) error {
	var s installState
	if err := json.Unmarshal(body, &s); err != nil || s.ID == "" {
		return a.printer().Raw(body, nil)
	}
	if !o.wait {
		if a.format() == output.Table {
			a.note("Install %s (%s): %s. Follow it with: xverctl install get %s (or add --wait)", s.Ref, s.ID, s.summary(), s.ID)
		}
		return a.printer().Raw(body, nil)
	}
	return a.waitInstall(ctx, c, s.ID, o.timeout)
}

// waitInstall polls an install until it ends, then prints it.
func (a *app) waitInstall(ctx context.Context, c *api.Client, id string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 45 * time.Minute
	}
	deadline := time.Now().Add(timeout)
	last := ""
	for {
		res, err := c.Do(ctx, api.Request{Method: http.MethodGet, Path: "/marketplace/installs/" + seg(id)})
		if err != nil {
			return err
		}
		var s installState
		if err := json.Unmarshal(res.Body, &s); err != nil {
			return fmt.Errorf("the API answered with something that is not an install: %w", err)
		}
		if sum := s.summary(); sum != last {
			a.note("Install %s: %s", s.Ref, output.Clean(sum))
			last = sum
		}
		if slices.Contains(installDoneStates, s.Status) {
			perr := a.printer().Raw(res.Body, nil)
			switch s.Status {
			case "succeeded", "released", "uninstalled":
				if a.format() == output.Table {
					for _, it := range s.Apps {
						if it.Web != nil && it.Web.URL != "" {
							a.note("%s: %s", it.App, it.Web.URL)
						}
						if len(it.Secrets) > 0 {
							a.note("%s: its %s with: xverctl install secret %s %s", it.App, it.Secrets[0].Key, s.ID, it.App)
						}
					}
				}
				return perr
			}
			why := ""
			if s.Error != nil {
				why = ": " + output.Clean(s.Error.Message) + " (code: " + s.Error.Code + ")"
			}
			for _, it := range s.Apps {
				if it.Error != nil && why == "" {
					why = ": " + it.App + ": " + output.Clean(it.Error.Message) + " (code: " + it.Error.Code + ")"
				}
			}
			return &exitError{code: exitcode.General, err: fmt.Errorf("install %s ended %s%s. Try again with: xverctl install retry %s", s.Ref, s.Status, why, s.ID)}
		}
		if time.Now().Add(5 * time.Second).After(deadline) {
			_ = a.printer().Raw(res.Body, nil)
			return &exitError{code: exitcode.Timeout, err: fmt.Errorf("stopped waiting after %s; the install is still %s. Look again with: xverctl install get %s", timeout, s.Status, id)}
		}
		if err := c.Sleep(ctx, 5*time.Second); err != nil {
			return err
		}
	}
}

func (a *app) installCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "install",
		Aliases: []string{"installs"},
		Short:   "Marketplace installs: look, wait, retry, cancel, open to the internet, read app secrets, uninstall",
		Long: `An install is apps put on one server ('xverctl app install'), or one app as a Container App. <install>
is its ID, or its ref (the short code support asks for).

The token needs marketplace:read to look, marketplace:manage to retry, cancel and change web or remote
access, marketplace:delete to uninstall and marketplace:secrets for 'install secret'. Uninstalling
removes the apps and their data; the server stays (and is billed) until 'xverctl server delete'.`,
		Example: `  xverctl install list
  xverctl install get <install>
  xverctl install wait <install>
  xverctl install secret <install> n8n
  xverctl install web <install> n8n --domain n8n.example.com
  xverctl install remote <install> postgresql --allow 203.0.113.10/32
  xverctl install uninstall <install> --dry-run`,
	}
	cmd.AddCommand(a.installListCmd(), a.installGetCmd(), a.installWaitCmd(), a.installRetryCmd(), a.installCancelCmd(), a.installReleaseCmd(),
		a.installDismissCmd(), a.installWebCmd(), a.installRemoteCmd(), a.installSecretCmd(), a.installUninstallCmd())
	return cmd
}

// resolveInstall turns an install ID or ref into an ID.
func (a *app) resolveInstall(ctx context.Context, c *api.Client, ref string) (string, error) {
	if isUUID(ref) {
		return strings.ToLower(ref), nil
	}
	q, err := a.projectQuery(ctx, c)
	if err != nil {
		return "", err
	}
	for range 20 {
		var l struct {
			Data []struct {
				ID       string `json:"id"`
				Ref      string `json:"ref"`
				Hostname string `json:"hostname"`
			} `json:"data"`
			NextCursor *string `json:"next_cursor"`
		}
		if err := getJSON(ctx, c, "/marketplace/installs", q, &l); err != nil {
			return "", err
		}
		for _, i := range l.Data {
			if strings.EqualFold(i.Ref, ref) {
				return i.ID, nil
			}
		}
		if l.NextCursor == nil || *l.NextCursor == "" {
			break
		}
		q.Set("cursor", *l.NextCursor)
	}
	return "", fail(exitcode.NotFound, "resource_not_found", "no install %q: give its ID or ref ('xverctl install list')", output.Clean(ref))
}

func (a *app) installArg(ctx context.Context, ref string) (*api.Client, string, error) {
	c, err := a.api()
	if err != nil {
		return nil, "", err
	}
	id, err := a.resolveInstall(ctx, c, ref)
	return c, id, err
}

func (a *app) installListCmd() *cobra.Command {
	var (
		server string
		o      listOpts
	)
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the installs of the project, or of one server, newest first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			q := url.Values{}
			if server != "" {
				id, err := a.resolveServer(cmd.Context(), c, server)
				if err != nil {
					return err
				}
				q.Set("server_id", id)
			} else if q, err = a.projectQuery(cmd.Context(), c); err != nil {
				return err
			}
			o.limit = 0 // the installs come in pages of the API's size
			return a.list(cmd.Context(), c, "/marketplace/installs", q, &o, installCols)
		},
	}
	cmd.Flags().StringVar(&server, "server", "", "only the installs of this server (ID or hostname)")
	cmd.Flags().StringVar(&o.cursor, "cursor", "", "the next_cursor of the previous page")
	cmd.Flags().BoolVar(&o.all, "all", false, "fetch every page")
	return cmd
}

func (a *app) installGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <install>",
		Short: "Show an install: its status, server, and each app with its address, secrets and what may be done",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.installArg(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.get(cmd.Context(), c, "/marketplace/installs/"+seg(id))
		},
	}
}

func (a *app) installWaitCmd() *cobra.Command {
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "wait <install>",
		Short: "Wait until an install (or its removal) ends, then show it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.installArg(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.waitInstall(cmd.Context(), c, id, timeout)
		},
	}
	cmd.Flags().DurationVar(&timeout, "timeout", 45*time.Minute, "how long to wait")
	return cmd
}

// installAction posts an action of an install and prints it, or waits when asked.
func (a *app) installAction(cmd *cobra.Command, ref, method, rest string, body any, o *writeOpts) error {
	ctx := cmd.Context()
	c, id, err := a.installArg(ctx, ref)
	if err != nil {
		return err
	}
	res, err := c.Do(ctx, api.Request{Method: method, Path: "/marketplace/installs/" + seg(id) + rest, Body: body})
	if err != nil {
		return err
	}
	return a.finishInstall(ctx, c, res.Body, o)
}

func bindInstallWait(cmd *cobra.Command, o *writeOpts) {
	cmd.Flags().BoolVar(&o.wait, "wait", false, "wait until the install ends")
	cmd.Flags().DurationVar(&o.timeout, "timeout", 45*time.Minute, "how long --wait waits")
}

func (a *app) installRetryCmd() *cobra.Command {
	var (
		o           writeOpts
		appName     string
		acceptTerms []string
	)
	cmd := &cobra.Command{
		Use:   "retry <install>",
		Short: "Try the apps that failed again, or one app (--app)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
			if appName != "" {
				body["app"] = appName
			}
			if len(acceptTerms) > 0 {
				terms := map[string]string{}
				for _, t := range acceptTerms {
					app, id, ok := strings.Cut(t, "=")
					if !ok {
						return fail(exitcode.Usage, "usage_error", "--terms takes app=text_id ('xverctl app terms <app>')")
					}
					terms[app] = id
				}
				body["accept_terms"] = terms
			}
			return a.installAction(cmd, args[0], http.MethodPost, "/retry", body, &o)
		},
	}
	cmd.Flags().StringVar(&appName, "app", "", "only this app")
	cmd.Flags().StringArrayVar(&acceptTerms, "terms", nil, "app=text_id: accept the new terms of an app that changed since the install (repeatable)")
	bindInstallWait(cmd, &o)
	return cmd
}

func (a *app) installCancelCmd() *cobra.Command {
	var o writeOpts
	cmd := &cobra.Command{
		Use:   "cancel <install>",
		Short: "Cancel an install: the apps not started are skipped (the server stays)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.installAction(cmd, args[0], http.MethodPost, "/cancel", nil, &o)
		},
	}
	return cmd
}

func (a *app) installReleaseCmd() *cobra.Command {
	var o writeOpts
	return &cobra.Command{
		Use:   "release <install>",
		Short: "Keep the server of a failed install as a plain server",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.installAction(cmd, args[0], http.MethodPost, "/release", nil, &o)
		},
	}
}

func (a *app) installDismissCmd() *cobra.Command {
	var o writeOpts
	return &cobra.Command{
		Use:   "dismiss <install> <app>",
		Short: "Stop showing an app that failed; nothing is removed from the server",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.installAction(cmd, args[0], http.MethodPost, "/apps/"+seg(args[1])+"/dismiss", nil, &o)
		},
	}
}

func (a *app) installWebCmd() *cobra.Command {
	var (
		o       writeOpts
		domain  string
		private bool
		allow   []string
	)
	cmd := &cobra.Command{
		Use:   "web <install> <app>",
		Short: "Open a web app from the internet over HTTPS at a domain or the server's IP, or close it (--private)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{"public": !private, "domain": domain}
			if len(allow) > 0 {
				body["allow"] = allow
			}
			return a.installAction(cmd, args[0], http.MethodPut, "/apps/"+seg(args[1])+"/web", body, &o)
		},
	}
	cmd.Flags().StringVar(&domain, "domain", "", "a domain that points at the server (an A record); empty: the server's IP")
	cmd.Flags().BoolVar(&private, "private", false, "close it to the internet")
	cmd.Flags().StringArrayVar(&allow, "allow", nil, "only this address or CIDR may open it (repeatable)")
	bindInstallWait(cmd, &o)
	return cmd
}

func (a *app) installRemoteCmd() *cobra.Command {
	var (
		o       writeOpts
		allow   []string
		disable bool
	)
	cmd := &cobra.Command{
		Use:   "remote <install> <app>",
		Short: "Open a database to connections from these addresses only (--allow), or close it (--disable)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !disable && len(allow) == 0 {
				return fail(exitcode.Usage, "usage_error", "give --allow <address or CIDR> (0.0.0.0/0 is every address), or --disable")
			}
			body := map[string]any{"enabled": !disable, "allow": allow}
			if allow == nil {
				body["allow"] = []string{}
			}
			return a.installAction(cmd, args[0], http.MethodPut, "/apps/"+seg(args[1])+"/remote", body, &o)
		},
	}
	cmd.Flags().StringArrayVar(&allow, "allow", nil, "an IPv4 address or CIDR that may connect (repeatable)")
	cmd.Flags().BoolVar(&disable, "disable", false, "close it to connections from outside")
	bindInstallWait(cmd, &o)
	return cmd
}

func (a *app) installUninstallCmd() *cobra.Command {
	var o guardOpts
	cmd := &cobra.Command{
		Use:   "uninstall <install> [app]",
		Short: "Remove the apps of an install (or one app) and their data from the server; the server stays",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.precheck(&o); err != nil {
				return err
			}
			ctx := cmd.Context()
			c, id, err := a.installArg(ctx, args[0])
			if err != nil {
				return err
			}
			// An app installed as a Container App goes with its Container App.
			if res, err := c.Do(ctx, api.Request{Method: http.MethodGet, Path: "/marketplace/installs/" + seg(id)}); err == nil {
				var v struct {
					Target    string `json:"target"`
					Container *struct {
						Name string `json:"name"`
					} `json:"container"`
				}
				if json.Unmarshal(res.Body, &v) == nil && v.Target == "container_app" {
					name := "<name>"
					if v.Container != nil && v.Container.Name != "" {
						name = output.Clean(v.Container.Name)
					}
					return fail(exitcode.Forbidden, "action_not_allowed", "this app is a Container App: remove it with 'xverctl container delete %s'", name)
				}
			}
			path, what := "/marketplace/installs/"+seg(id), "uninstall every app of"
			if len(args) == 2 {
				path, what = path+"/apps/"+seg(args[1]), "uninstall "+output.Clean(args[1])+" of"
			}
			if o.dryRun {
				return a.dryRun(ctx, c, http.MethodDelete, path, nil)
			}
			if !o.yes {
				s, err := describe(ctx, c, "install", "/marketplace/installs/"+seg(id))
				if err != nil {
					return err
				}
				a.note("You are about to %s %s.", what, s)
				res, err := c.Do(ctx, dryRunRequest(http.MethodDelete, path, nil))
				if err != nil {
					return err
				}
				var d DryRun
				if err := json.Unmarshal(res.Body, &d); err == nil {
					a.describeDryRun(&d, a.Err)
					if err := dryRunResult(&d); err != nil {
						return err
					}
				}
				if err := a.askYesNo("Continue?"); err != nil {
					return err
				}
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodDelete, Path: path})
			if err != nil {
				return err
			}
			return a.finishInstall(ctx, c, res.Body, &o.writeOpts)
		},
	}
	cmd.Flags().BoolVarP(&o.yes, "yes", "y", false, "do not ask for confirmation")
	cmd.Flags().BoolVar(&o.dryRun, "dry-run", false, "show what would be removed, removing nothing")
	bindInstallWait(cmd, &o.writeOpts)
	return cmd
}

func (a *app) installSecretCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "secret <install> <app> [key]",
		Short: "Show a secret of an installed app, such as its admin password (marketplace:secrets)",
		Long: `Reads the secret live. On a server it is sealed on the server itself to a key made for this request
and opened here: XVer never sees it. Every read is recorded. Without key, the app's first secret
('xverctl install get' lists them).`,
		Args: cobra.RangeArgs(2, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, id, err := a.installArg(ctx, args[0])
			if err != nil {
				return err
			}
			var s installState
			if err := getJSON(ctx, c, "/marketplace/installs/"+seg(id), nil, &s); err != nil {
				return err
			}
			i := slices.IndexFunc(s.Apps, func(x struct {
				ID      string `json:"id"`
				App     string `json:"app"`
				Status  string `json:"status"`
				Step    string `json:"step"`
				Secrets []struct {
					Key string `json:"key"`
				} `json:"secrets"`
				Web *struct {
					URL string `json:"url"`
				} `json:"web"`
				Error *struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
				Uninstall *struct {
					Status string `json:"status"`
				} `json:"uninstall"`
			}) bool {
				return x.App == args[1] || x.ID == args[1]
			})
			if i < 0 {
				return fail(exitcode.NotFound, "resource_not_found", "the install has no app %q", output.Clean(args[1]))
			}
			item := s.Apps[i]
			key := ""
			if len(args) == 3 {
				key = args[2]
			} else if len(item.Secrets) > 0 {
				key = item.Secrets[0].Key
			} else {
				return fail(exitcode.NotFound, "resource_not_found", "%s has no secret to show", output.Clean(item.App))
			}
			priv, err := ecdh.X25519().GenerateKey(rand.Reader)
			if err != nil {
				return err
			}
			pub := priv.PublicKey().Bytes()
			res, err := c.Do(ctx, api.Request{Method: http.MethodPost, Path: "/marketplace/installs/" + seg(id) + "/apps/" + seg(item.App) + "/secrets/" + seg(key) + "/reveal",
				Body: map[string]any{"reply_key": base64.StdEncoding.EncodeToString(pub)}})
			if err != nil {
				return err
			}
			var got struct {
				InstallID string `json:"install_id"`
				ItemID    string `json:"item_id"`
				Key       string `json:"key"`
				JobID     string `json:"job_id"`
				Sealed    string `json:"sealed"`
				Value     string `json:"value"`
			}
			if err := json.Unmarshal(res.Body, &got); err != nil {
				return err
			}
			value := got.Value
			if got.Sealed != "" {
				sealed, err := base64.StdEncoding.DecodeString(got.Sealed)
				if err != nil {
					return fmt.Errorf("the sealed secret is not base64: %w", err)
				}
				if got.InstallID != id {
					return errors.New("the secret is of another install")
				}
				if value, err = openSealed(sealed, priv, got.JobID, got.InstallID, got.ItemID, key); err != nil {
					return fmt.Errorf("the secret does not open: %w", err)
				}
			}
			if a.format() != output.Table {
				doc, _ := json.Marshal(map[string]string{"install_id": id, "app": item.App, "key": key, "value": value})
				return a.printer().Raw(doc, nil)
			}
			_, err = fmt.Fprintln(a.Out, value)
			return err
		},
	}
	return cmd
}

// openSealed opens a secret the server's agent sealed to priv (the same as the console):
//
//	sealed = ephemeral X25519 public (32) || nonce (12) || AES-256-GCM ciphertext and tag
//	key    = HKDF-SHA256(X25519(priv, ephemeral), salt = ephemeral || public of priv, info = "xver-agent/seal/v1\0secret.reveal")
//	AAD    = "xver-agent/secret/v1\0" job_id "\0" install_id "\0" item_id "\0" key
func openSealed(sealed []byte, priv *ecdh.PrivateKey, jobID, installID, itemID, key string) (string, error) {
	if len(sealed) < 32+12+16 || len(sealed) > 1024 {
		return "", errors.New("bad size")
	}
	eph, err := ecdh.X25519().NewPublicKey(sealed[:32])
	if err != nil {
		return "", err
	}
	shared, err := priv.ECDH(eph)
	if err != nil {
		return "", err
	}
	zero := true
	for _, b := range shared {
		zero = zero && b == 0
	}
	if zero {
		return "", errors.New("bad point")
	}
	salt := append(append([]byte{}, sealed[:32]...), priv.PublicKey().Bytes()...)
	k, err := hkdf.Key(sha256.New, shared, salt, "xver-agent/seal/v1\x00secret.reveal", 32)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	aad := []byte("xver-agent/secret/v1\x00" + jobID + "\x00" + installID + "\x00" + itemID + "\x00" + key)
	plain, err := gcm.Open(nil, sealed[32:44], sealed[44:], aad)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(plain) {
		return "", errors.New("not text")
	}
	return string(plain), nil
}
