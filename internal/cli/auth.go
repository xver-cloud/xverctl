package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/xver-cloud/xverctl/internal/api"
	"github.com/xver-cloud/xverctl/internal/config"
	"github.com/xver-cloud/xverctl/internal/credstore"
	"github.com/xver-cloud/xverctl/internal/exitcode"
	"github.com/xver-cloud/xverctl/internal/output"
	"github.com/xver-cloud/xverctl/internal/version"
)

func (a *app) authCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "auth", Short: "Sign in, sign out and see who you are signed in as"}
	cmd.AddCommand(a.authLoginCmd(), a.authLogoutCmd(), a.authStatusCmd())
	return cmd
}

func (a *app) authLoginCmd() *cobra.Command {
	var withToken bool
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Sign in and keep the token in the system keychain",
		Long: `Sign in to XVer Cloud.

Without flags, xverctl shows a code to approve at ` + ConsoleURL + `/device and waits.
With --with-token it reads a token you made in the console from standard input; there is no flag
that takes the token itself, so it never shows up in the process list or the shell history.

The token goes into the system keychain. When there is none, xverctl asks before it writes the token
to a file only you can read (XVER_CREDENTIAL_STORE=file skips the question). In CI, do not sign in:
set XVER_TOKEN.`,
		Example: `  xverctl auth login
  echo "$TOKEN" | xverctl auth login --with-token
  xverctl auth login --profile staging --api-url https://api.example.test/v2 --with-token < token.txt`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if a.profileFlag != "" {
				if err := config.ValidProfileName(a.profileFlag); err != nil {
					return &exitError{code: exitcode.Usage, problemCode: "usage_error", err: err}
				}
			}
			if truthy(a.Getenv("CI")) {
				return fail(exitcode.Usage, "usage_error", "in CI, set XVER_TOKEN instead of signing in: nothing is stored there")
			}
			var token string
			var err error
			if withToken {
				token, err = a.readToken()
			} else {
				token, err = a.deviceLogin(ctx)
			}
			if err != nil {
				return err
			}
			c, err := a.newClient(token)
			if err != nil {
				return err
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodGet, Path: "/token"})
			if err != nil {
				return err
			}
			var info tokenInfo
			_ = json.Unmarshal(res.Body, &info)
			kind, err := a.storeToken(a.profileName(), token)
			if err != nil {
				return err
			}
			p := a.cfg.Profile(a.profileName(), true)
			p.CredentialRef = kind
			if u := a.explicitAPIURL(); u != "" {
				p.APIURL = u
			}
			if a.cfg.CurrentProfile == "" || a.profileFlag != "" {
				a.cfg.CurrentProfile = a.profileName()
			}
			if p.ProjectID == "" && len(info.ProjectIDs) == 1 {
				p.ProjectID = info.ProjectIDs[0]
			}
			if err := a.cfg.Save(); err != nil {
				return err
			}
			where := "the system keychain"
			if kind == credstore.File {
				if fs, err := credstore.NewFileStore(); err == nil {
					where = fs.Path(a.profileName())
				}
			}
			a.note("Signed in to %s as token %q (%s...), profile %q. The token is kept in %s.", c.BaseURL(), output.Clean(info.Name), info.DisplayPrefix, a.profileName(), where)
			if a.Getenv("XVER_TOKEN") != "" {
				a.note("Note: XVER_TOKEN is set and is used instead of the stored token.")
			}
			if a.format() != output.Table {
				return a.printer().Raw(res.Body, nil)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&withToken, "with-token", false, "read a token from standard input")
	return cmd
}

func truthy(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "0", "false", "no", "off":
		return false
	}
	return true
}

// explicitAPIURL is the API address given on the command line or in the environment, if any.
func (a *app) explicitAPIURL() string {
	if a.apiURLFlag != "" {
		return a.apiURLFlag
	}
	return a.Getenv("XVER_API_URL")
}

type tokenInfo struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Kind          string   `json:"kind"`
	DisplayPrefix string   `json:"display_prefix"`
	Scopes        []string `json:"scopes"`
	ProjectIDs    []string `json:"project_ids"`
	ExpiresAt     string   `json:"expires_at"`
	LastUsedAt    *string  `json:"last_used_at"`
}

// readToken reads a token from standard input, without echo when it is a terminal.
func (a *app) readToken() (string, error) {
	var raw string
	if a.InTTY && a.ReadSecret != nil {
		fmt.Fprint(a.Err, "Paste the token: ")
		s, err := a.ReadSecret()
		if err != nil {
			return "", err
		}
		raw = s
	} else {
		data, err := io.ReadAll(io.LimitReader(a.In, 4096))
		if err != nil {
			return "", err
		}
		raw = string(data)
	}
	token := strings.TrimSpace(raw)
	if token == "" {
		return "", fail(exitcode.Usage, "usage_error", "no token on standard input")
	}
	if !api.ValidToken(token) {
		return "", fail(exitcode.Usage, "usage_error", "this is not an XVer token: it should start with %s and was copied whole", api.TokenPrefix)
	}
	return token, nil
}

// storeToken keeps a token for a profile and returns the kind of store used.
func (a *app) storeToken(profile, token string) (string, error) {
	if strings.EqualFold(a.Getenv("XVER_CREDENTIAL_STORE"), credstore.File) {
		return credstore.File, a.setIn(credstore.File, profile, token)
	}
	if err := a.setIn(credstore.Keychain, profile, token); err == nil {
		return credstore.Keychain, nil
	} else {
		a.note("No system keychain can be used: %v", err)
	}
	fs, err := credstore.NewFileStore()
	if err != nil {
		return "", err
	}
	if !a.InTTY {
		return "", fail(exitcode.Confirm, "confirmation_required",
			"cannot ask whether to store the token in %s: run in a terminal, set XVER_CREDENTIAL_STORE=file, or use XVER_TOKEN", fs.Path(profile))
	}
	if err := a.askYesNo(fmt.Sprintf("Store the token in %s, readable only by you?", fs.Path(profile))); err != nil {
		return "", err
	}
	return credstore.File, a.setIn(credstore.File, profile, token)
}

func (a *app) setIn(kind, profile, token string) error {
	store, err := a.Store(kind)
	if err != nil {
		return err
	}
	return store.Set(profile, token)
}

// deviceLogin runs the device flow (RFC 8628): a person approves the code in the console.
func (a *app) deviceLogin(ctx context.Context) (string, error) {
	c, err := a.newClient("")
	if err != nil {
		return "", err
	}
	host, _ := os.Hostname()
	form := url.Values{"client_id": {"xverctl"}, "client_version": {version.Version}, "device_name": {truncate(host, 64)}}
	res, err := c.Do(ctx, api.Request{Method: http.MethodPost, Path: "/auth/device", RawBody: []byte(form.Encode()), ContentType: "application/x-www-form-urlencoded", NoAuth: true})
	if err != nil {
		var pe *api.ProblemError
		if errors.As(err, &pe) && (pe.Status == http.StatusNotFound || pe.Status == http.StatusMethodNotAllowed) {
			return "", fail(exitcode.General, "device_login_unavailable",
				"signing in through the browser is not available yet: make a token at %s/account/api-tokens, then run: xverctl auth login --with-token", ConsoleURL)
		}
		return "", err
	}
	var d struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		VerificationURI string `json:"verification_uri"`
		ExpiresIn       int    `json:"expires_in"`
		Interval        int    `json:"interval"`
	}
	if err := json.Unmarshal(res.Body, &d); err != nil || d.DeviceCode == "" {
		return "", fail(exitcode.General, "error", "the API answered the sign-in request with something unexpected")
	}
	if d.VerificationURI == "" {
		d.VerificationURI = ConsoleURL + "/device"
	}
	interval := time.Duration(d.Interval) * time.Second
	if interval < 5*time.Second {
		interval = 5 * time.Second
	}
	expires := time.Duration(d.ExpiresIn) * time.Second
	if expires <= 0 {
		expires = 10 * time.Minute
	}
	a.note("Open %s and enter the code: %s", output.Clean(d.VerificationURI), output.Clean(d.UserCode))
	a.note("Waiting for approval (the code works for %s)...", expires)
	deadline := time.Now().Add(expires)
	poll := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "device_code": {d.DeviceCode}, "client_id": {"xverctl"}}
	for {
		if time.Now().Add(interval).After(deadline) {
			return "", fail(exitcode.Timeout, "expired_token", "the code expired before it was approved; run 'xverctl auth login' again")
		}
		if err := c.Sleep(ctx, interval); err != nil {
			return "", err
		}
		res, err := c.Do(ctx, api.Request{Method: http.MethodPost, Path: "/auth/device/token", RawBody: []byte(poll.Encode()), ContentType: "application/x-www-form-urlencoded", NoAuth: true})
		if err == nil {
			var t struct {
				AccessToken string `json:"access_token"`
			}
			if err := json.Unmarshal(res.Body, &t); err != nil || !api.ValidToken(t.AccessToken) {
				return "", fail(exitcode.General, "error", "the API answered with something that is not a token")
			}
			return t.AccessToken, nil
		}
		var pe *api.ProblemError
		if !errors.As(err, &pe) || pe.Status != http.StatusBadRequest {
			return "", err
		}
		var de struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(pe.Body, &de)
		switch de.Error {
		case "authorization_pending":
		case "slow_down":
			interval += 5 * time.Second
		case "access_denied":
			return "", fail(exitcode.Forbidden, "access_denied", "the sign-in was refused in the console")
		case "expired_token":
			return "", fail(exitcode.Timeout, "expired_token", "the code expired before it was approved; run 'xverctl auth login' again")
		default:
			return "", err
		}
	}
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func (a *app) authLogoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Revoke the token of the profile and remove it from this computer",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if a.Getenv("XVER_TOKEN") != "" {
				return fail(exitcode.Usage, "usage_error", "XVER_TOKEN is set: unset it first. logout revokes the token stored for the profile; revoke other tokens in the console")
			}
			name := a.profileName()
			p := a.profile()
			if p.CredentialRef == "" {
				return fail(exitcode.Unauthorized, "not_signed_in", "profile %q is not signed in", name)
			}
			store, err := a.Store(p.CredentialRef)
			if err != nil {
				return err
			}
			tok, err := store.Get(name)
			if err != nil && !errors.Is(err, credstore.ErrNotFound) {
				return err
			}
			if tok != "" {
				c, err := a.newClient(tok)
				if err != nil {
					return err
				}
				_, err = c.Do(cmd.Context(), api.Request{Method: http.MethodDelete, Path: "/token"})
				var pe *api.ProblemError
				switch {
				case err == nil:
				case errors.As(err, &pe) && pe.Status == http.StatusUnauthorized:
					// Already expired or revoked: there is nothing left to revoke.
				default:
					return fmt.Errorf("the token was not revoked, so it is still stored: %w", err)
				}
			}
			if err := store.Delete(name); err != nil {
				return err
			}
			if cp := a.cfg.Profile(name, false); cp != nil {
				cp.CredentialRef = ""
			}
			if err := a.cfg.Save(); err != nil {
				return err
			}
			a.note("Signed out of profile %q: the token was revoked and removed from this computer.", name)
			return nil
		},
	}
}

func (a *app) authStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the token in use and where it comes from",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			tok, source, err := a.tokenSource()
			if err != nil {
				return err
			}
			if tok == "" {
				return fail(exitcode.Unauthorized, "not_signed_in", "not signed in (profile %q): run 'xverctl auth login', or set XVER_TOKEN", a.profileName())
			}
			c, err := a.newClient(tok)
			if err != nil {
				return err
			}
			res, err := c.Do(cmd.Context(), api.Request{Method: http.MethodGet, Path: "/token"})
			if err != nil {
				return err
			}
			if a.format() != output.Table {
				return a.printer().Raw(res.Body, nil)
			}
			var info tokenInfo
			if err := json.Unmarshal(res.Body, &info); err != nil {
				return err
			}
			w := a.Out
			fmt.Fprintf(w, "API:        %s\n", c.BaseURL())
			fmt.Fprintf(w, "Profile:    %s\n", a.profileName())
			fmt.Fprintf(w, "Token from: %s\n", source)
			fmt.Fprintf(w, "Token:      %s (%s..., %s)\n", output.Clean(info.Name), info.DisplayPrefix, info.Kind)
			fmt.Fprintf(w, "Scopes:     %s\n", strings.Join(info.Scopes, " "))
			fmt.Fprintf(w, "Projects:   %s\n", strings.Join(info.ProjectIDs, " "))
			fmt.Fprintf(w, "Expires:    %s\n", info.ExpiresAt)
			if ref := a.projectRef(); ref != "" {
				fmt.Fprintf(w, "Project:    %s\n", output.Clean(ref))
			}
			if t, err := time.Parse(time.RFC3339, info.ExpiresAt); err == nil && time.Until(t) < 7*24*time.Hour {
				a.note("The token expires in less than 7 days. Make a new one at %s/account/api-tokens", ConsoleURL)
			}
			return nil
		},
	}
}

func (a *app) profileCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "profile", Aliases: []string{"profiles"}, Short: "Switch between profiles (API address, token, project)"}
	list := &cobra.Command{
		Use: "list", Aliases: []string{"ls"}, Short: "List the profiles", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			type row struct {
				Name       string `json:"name"`
				Current    bool   `json:"current"`
				APIURL     string `json:"api_url"`
				ProjectID  string `json:"project_id"`
				Credential string `json:"credential_ref"`
			}
			rows := []row{}
			for _, n := range a.cfg.Names() {
				p := a.cfg.Profiles[n]
				u := p.APIURL
				if u == "" {
					u = api.DefaultBaseURL
				}
				rows = append(rows, row{n, n == a.profileName(), u, p.ProjectID, p.CredentialRef})
			}
			doc, _ := json.Marshal(map[string]any{"data": rows, "next_cursor": nil})
			return a.printer().Raw(doc, output.Cols("NAME=name", "CURRENT=current", "API=api_url", "PROJECT=project_id", "TOKEN_IN=credential_ref"))
		},
	}
	use := &cobra.Command{
		Use: "use <name>", Short: "Make a profile the current one", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if a.cfg.Profile(args[0], false) == nil {
				return fail(exitcode.NotFound, "not_found", "no profile named %q (sign in with: xverctl auth login --profile %s)", args[0], args[0])
			}
			a.cfg.CurrentProfile = args[0]
			if err := a.cfg.Save(); err != nil {
				return err
			}
			a.note("Now using profile %q.", args[0])
			return nil
		},
	}
	del := &cobra.Command{
		Use: "delete <name>", Short: "Forget a profile and remove its token from this computer (the token is not revoked)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p := a.cfg.Profile(args[0], false)
			if p == nil {
				return fail(exitcode.NotFound, "not_found", "no profile named %q", args[0])
			}
			if p.CredentialRef != "" {
				if store, err := a.Store(p.CredentialRef); err == nil {
					if err := store.Delete(args[0]); err != nil {
						return err
					}
				}
			}
			delete(a.cfg.Profiles, args[0])
			if a.cfg.CurrentProfile == args[0] {
				a.cfg.CurrentProfile = ""
			}
			if err := a.cfg.Save(); err != nil {
				return err
			}
			a.note("Deleted profile %q. To revoke its token, use 'xverctl auth logout' before deleting, or the console.", args[0])
			return nil
		},
	}
	cmd.AddCommand(list, use, del)
	return cmd
}
