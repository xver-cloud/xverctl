// Package cli holds the commands of xverctl.
package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/xver-cloud/xverctl/internal/api"
	"github.com/xver-cloud/xverctl/internal/config"
	"github.com/xver-cloud/xverctl/internal/credstore"
	"github.com/xver-cloud/xverctl/internal/exitcode"
	"github.com/xver-cloud/xverctl/internal/output"
	"github.com/xver-cloud/xverctl/internal/version"
)

// ConsoleURL is the customer console, where tokens are made and termination protection is turned off.
const ConsoleURL = "https://my.xver.cloud"

// Env is what the commands read from outside: streams, variables and whether there is a terminal.
// Tests fill it in; Main takes it from the process.
type Env struct {
	In  io.Reader
	Out io.Writer
	Err io.Writer
	// InTTY says whether the standard input is a terminal someone can answer on.
	InTTY bool
	// OutTTY says whether the standard output is a terminal.
	OutTTY bool
	Getenv func(string) string
	// Environ lists the variables as KEY=value; only used to tell whether an AI agent runs xverctl.
	Environ func() []string
	// Transport replaces the HTTP transport (tests).
	Transport http.RoundTripper
	// Store replaces the credential stores (tests).
	Store func(kind string) (credstore.Store, error)
	// ReadSecret reads a line without echo from the terminal.
	ReadSecret func() (string, error)
	// Sleep replaces waiting between retries and polls (tests).
	Sleep func(context.Context, time.Duration) error
}

type app struct {
	Env
	cfg *config.Config

	// global flags
	profileFlag string
	projectFlag string
	outputFlag  string
	apiURLFlag  string
	noColor     bool

	client     *api.Client
	lineReader *bufio.Reader
}

// exitError carries an exit code with the message.
type exitError struct {
	code int
	// problemCode names the error in -o json, for errors that start in xverctl.
	problemCode string
	err         error
}

func (e *exitError) Error() string { return e.err.Error() }
func (e *exitError) Unwrap() error { return e.err }

func fail(code int, problemCode, format string, args ...any) error {
	return &exitError{code: code, problemCode: problemCode, err: fmt.Errorf(format, args...)}
}

// Main runs xverctl with the process's streams and returns the exit code.
func Main(args []string, stdin *os.File, stdout, stderr *os.File) int {
	env := Env{
		In: stdin, Out: stdout, Err: stderr,
		InTTY:   term.IsTerminal(int(stdin.Fd())),
		OutTTY:  term.IsTerminal(int(stdout.Fd())),
		Getenv:  os.Getenv,
		Environ: os.Environ,
		ReadSecret: func() (string, error) {
			b, err := term.ReadPassword(int(stdin.Fd()))
			fmt.Fprintln(stderr)
			return string(b), err
		},
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return Run(ctx, env, args)
}

// Run runs xverctl in env and returns the exit code.
func Run(ctx context.Context, env Env, args []string) int {
	if env.Getenv == nil {
		env.Getenv = func(string) string { return "" }
	}
	if env.Store == nil {
		env.Store = credstore.ByKind
	}
	a := &app{Env: env}
	root := a.rootCmd()
	root.SetArgs(args)
	root.SetIn(env.In)
	root.SetOut(env.Out)
	root.SetErr(env.Err)
	err := root.ExecuteContext(ctx)
	if err == nil {
		return exitcode.OK
	}
	return a.report(err)
}

// report prints an error and returns its exit code. Under an AI agent it adds one hint line on stderr.
func (a *app) report(err error) int {
	code := a.printError(err)
	if !errors.Is(err, context.Canceled) && a.underAgent() {
		fmt.Fprintln(a.Err, agentHint)
	}
	return code
}

// printError prints an error and returns its exit code. With -o json the problem goes to stdout as the
// one JSON document; the message always goes to stderr.
func (a *app) printError(err error) int {
	jsonOut := a.format() == output.JSON || a.format() == output.YAML
	var pe *api.ProblemError
	var ee *exitError
	var unknown *api.OutcomeUnknownError
	var netErr *api.NetworkError
	code := exitcode.General
	switch {
	case errors.As(err, &pe):
		code = exitcode.FromHTTP(pe.Status, pe.Problem.Code)
		if jsonOut {
			raw := pe.Raw
			if raw == nil {
				raw, _ = json.Marshal(pe.Problem)
			}
			a.printDoc(raw)
		}
		a.printProblem(pe)
		return code
	case errors.As(err, &unknown):
		code = exitcode.General
		if jsonOut {
			a.localProblem("outcome_unknown", err.Error())
		}
		fmt.Fprintf(a.Err, "Error: %v\n", err)
		if unknown.IdempotencyKey != "" {
			fmt.Fprintf(a.Err, "To finish it safely, run the same command again with --idempotency-key %s\n", unknown.IdempotencyKey)
			fmt.Fprintln(a.Err, "or look for it with: xverctl operation list")
		}
		return code
	case errors.As(err, &ee):
		code = ee.code
		if jsonOut && ee.problemCode != "" {
			a.localProblem(ee.problemCode, ee.err.Error())
		}
	case errors.As(err, &netErr):
		if jsonOut {
			a.localProblem("network_error", err.Error())
		}
	case errors.Is(err, context.Canceled):
		fmt.Fprintln(a.Err, "Stopped.")
		return exitcode.General
	default:
		// cobra's own errors: unknown command or flag, wrong number of arguments.
		if isUsageError(err) {
			code = exitcode.Usage
			if jsonOut {
				a.localProblem("usage_error", err.Error())
			}
			fmt.Fprintf(a.Err, "Error: %v\nRun 'xverctl --help' for usage.\n", err)
			return code
		}
		if jsonOut {
			a.localProblem("error", err.Error())
		}
	}
	fmt.Fprintf(a.Err, "Error: %s\n", output.Clean(err.Error()))
	return code
}

func isUsageError(err error) bool {
	msg := err.Error()
	for _, s := range []string{"unknown command", "unknown flag", "unknown shorthand flag", "accepts ", "requires at least", "requires at most", "invalid argument", "flag needs an argument", "required flag", "if any flags in the group", "none of the others can be"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

func (a *app) localProblem(code, detail string) {
	doc, _ := json.Marshal(map[string]any{"type": "about:blank", "title": "xverctl error", "status": 0, "code": code, "detail": detail})
	a.printDoc(doc)
}

func (a *app) printDoc(doc []byte) {
	p := output.Printer{Out: a.Out, Format: a.format()}
	if p.Format == output.Table {
		p.Format = output.JSON
	}
	_ = p.Raw(doc, nil)
}

func (a *app) printProblem(pe *api.ProblemError) {
	p := pe.Problem
	fmt.Fprintf(a.Err, "Error: %s\n", output.Clean(pe.Error()))
	for _, fe := range p.Errors {
		fmt.Fprintf(a.Err, "  %s: %s\n", output.Clean(fe.Field), output.Clean(fe.Message))
	}
	switch {
	case p.Code == "insufficient_scope" && p.RequiredScope != "":
		fmt.Fprintf(a.Err, "This token needs the scope %s. Make a token that has it at %s/account/api-tokens\n", p.RequiredScope, ConsoleURL)
	case p.Code == "token_expired" || p.Code == "token_revoked" || p.Code == "token_invalid":
		fmt.Fprintln(a.Err, "Sign in again with: xverctl auth login")
	case p.Code == "termination_protected":
		fmt.Fprintln(a.Err, "Termination protection is on. Only you can turn it off, by hand, on the server's page in the console.")
	case p.Code == "beta_not_enabled":
		fmt.Fprintln(a.Err, "The API is not open to this account yet.")
	}
	if p.ActionURL != "" {
		fmt.Fprintf(a.Err, "Go to: %s\n", output.Clean(p.ActionURL))
	}
	if p.RetryAfter > 0 && (pe.Status == 429 || pe.Status == 503 || pe.Status == 409) {
		fmt.Fprintf(a.Err, "Try again in %d seconds.\n", p.RetryAfter)
	}
	if p.Code != "" || p.RequestID != "" {
		fmt.Fprintf(a.Err, "(code: %s, request id: %s)\n", orDash(p.Code), orDash(p.RequestID))
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func (a *app) rootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "xverctl",
		Short: "Manage XVer Cloud from the command line",
		Long: `xverctl manages XVer Cloud servers, volumes, backups, SSH keys, Reserved IPs and Object Storage
with an API token.

Sign in with 'xverctl auth login', or set XVER_TOKEN. Every command can print JSON (-o json)
for scripts; the exit code tells what happened (see 'xverctl help exit-codes').`,
		SilenceUsage:      true,
		SilenceErrors:     true,
		CompletionOptions: cobra.CompletionOptions{HiddenDefaultCmd: false},
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if err := a.loadConfig(); err != nil {
				return err
			}
			if a.outputFlag != "" {
				if err := output.ValidFormat(a.outputFlag); err != nil {
					return &exitError{code: exitcode.Usage, problemCode: "usage_error", err: err}
				}
			}
			if err := output.ValidFormat(a.format()); err != nil {
				return &exitError{code: exitcode.Usage, problemCode: "usage_error", err: err}
			}
			return nil
		},
	}
	pf := root.PersistentFlags()
	pf.StringVar(&a.profileFlag, "profile", "", "profile to use (env XVER_PROFILE)")
	pf.StringVarP(&a.projectFlag, "project", "p", "", "project ID or name (env XVER_PROJECT)")
	pf.StringVarP(&a.outputFlag, "output", "o", "", "output format: table, json or yaml (env XVER_OUTPUT)")
	pf.StringVar(&a.apiURLFlag, "api-url", "", "API address (env XVER_API_URL)")
	pf.BoolVar(&a.noColor, "no-color", false, "print no colour (env NO_COLOR)")
	_ = pf.MarkHidden("api-url")
	_ = root.RegisterFlagCompletionFunc("output", cobra.FixedCompletions([]string{"table", "json", "yaml"}, cobra.ShellCompDirectiveNoFileComp))

	root.AddCommand(
		a.authCmd(),
		a.profileCmd(),
		a.projectCmd(),
		a.serverCmd(),
		a.volumeCmd(),
		a.backupCmd(),
		a.reservedIPCmd(),
		a.vpcCmd(),
		a.storageCmd(),
		a.containerCmd(),
		a.marketAppCmd(),
		a.installCmd(),
		a.sshKeyCmd(),
		a.operationCmd(),
		a.auditCmd(),
		a.tokenCmd(),
		a.planCmd(),
		a.imageCmd(),
		a.pricingCmd(),
		a.balanceCmd(),
		a.apiCmd(),
		a.mcpCmd(),
		a.skillCmd(),
		a.agentsCmd(),
		a.versionCmd(),
	)
	root.SetHelpCommand(a.helpCmd(root))
	root.SetHelpTemplate(root.HelpTemplate() + helpFooter)
	return root
}

func (a *app) loadConfig() error {
	if a.cfg != nil {
		return nil
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	a.cfg = cfg
	return nil
}

// profileName is --profile, XVER_PROFILE, the current profile, or "default".
func (a *app) profileName() string {
	switch {
	case a.profileFlag != "":
		return a.profileFlag
	case a.Getenv("XVER_PROFILE") != "":
		return a.Getenv("XVER_PROFILE")
	case a.cfg != nil && a.cfg.CurrentProfile != "":
		return a.cfg.CurrentProfile
	}
	return config.DefaultProfile
}

func (a *app) profile() *config.Profile {
	if a.cfg == nil {
		return &config.Profile{}
	}
	if p := a.cfg.Profile(a.profileName(), false); p != nil {
		return p
	}
	return &config.Profile{}
}

func (a *app) format() string {
	switch {
	case a.outputFlag != "":
		return a.outputFlag
	case a.Getenv("XVER_OUTPUT") != "":
		return a.Getenv("XVER_OUTPUT")
	case a.profile().Output != "":
		return a.profile().Output
	}
	return output.Table
}

func (a *app) apiURL() string {
	switch {
	case a.apiURLFlag != "":
		return a.apiURLFlag
	case a.Getenv("XVER_API_URL") != "":
		return a.Getenv("XVER_API_URL")
	case a.profile().APIURL != "":
		return a.profile().APIURL
	}
	return api.DefaultBaseURL
}

// tokenSource finds the token: XVER_TOKEN, then the store of the profile.
func (a *app) tokenSource() (token, source string, err error) {
	if t := strings.TrimSpace(a.Getenv("XVER_TOKEN")); t != "" {
		return t, "XVER_TOKEN", nil
	}
	p := a.profile()
	if p.CredentialRef == "" {
		return "", "", nil
	}
	store, err := a.Store(p.CredentialRef)
	if err != nil {
		return "", "", err
	}
	t, err := store.Get(a.profileName())
	if errors.Is(err, credstore.ErrNotFound) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	return t, p.CredentialRef, nil
}

// newClient makes a client with token (which may be empty).
func (a *app) newClient(token string) (*api.Client, error) {
	c, err := api.New(api.Options{
		BaseURL:      a.apiURL(),
		Token:        token,
		UserAgent:    version.UserAgent(),
		ClientHeader: version.ClientHeader("cli"),
		Transport:    a.Transport,
	})
	if err != nil {
		return nil, &exitError{code: exitcode.Usage, problemCode: "usage_error", err: err}
	}
	if a.Sleep != nil {
		c.Sleep = a.Sleep
	}
	return c, nil
}

// api is the client of the signed-in profile. Without a token it fails with exit code 4.
func (a *app) api() (*api.Client, error) {
	if a.client != nil {
		return a.client, nil
	}
	tok, _, err := a.tokenSource()
	if err != nil {
		return nil, err
	}
	if tok == "" {
		return nil, fail(exitcode.Unauthorized, "not_signed_in", "not signed in: run 'xverctl auth login', or set XVER_TOKEN")
	}
	c, err := a.newClient(tok)
	if err != nil {
		return nil, err
	}
	a.client = c
	return c, nil
}

// publicAPI is a client that sends no token, for the catalog.
func (a *app) publicAPI() (*api.Client, error) {
	if c, err := a.api(); err == nil {
		return c, nil
	}
	return a.newClient("")
}

func (a *app) printer() *output.Printer {
	return &output.Printer{Out: a.Out, Format: a.format()}
}

// note prints a message for people on stderr.
func (a *app) note(format string, args ...any) {
	fmt.Fprintf(a.Err, format+"\n", args...)
}
