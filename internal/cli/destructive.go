package cli

import (
	"context"
	"encoding/json"
	"net/url"

	"github.com/spf13/cobra"

	"github.com/xver-cloud/xverctl/internal/api"
)

// guardOpts are the flags of commands that ask before they act.
type guardOpts struct {
	yes    bool
	dryRun bool
	writeOpts
}

func (o *guardOpts) bind(cmd *cobra.Command, dryRun, canWait bool) {
	cmd.Flags().BoolVarP(&o.yes, "yes", "y", false, "do not ask for confirmation")
	if dryRun {
		cmd.Flags().BoolVar(&o.dryRun, "dry-run", false, "check everything and show the price and what would be lost, without doing it")
	}
	o.writeOpts.bind(cmd, canWait)
}

// guarded is a request that is shown and confirmed before it is sent.
type guarded struct {
	kind string
	// resource is the path of the thing acted on, read to show its name.
	resource string
	method   string
	path     string
	query    url.Values
	body     any
	// typed asks for the name to be typed; otherwise y/N.
	typed bool
	// hasDryRun says whether the endpoint takes dry_run.
	hasDryRun bool
	action    string
}

// precheck runs before anything is resolved or sent: without a terminal and --yes it fails at once.
func (a *app) precheck(o *guardOpts) error {
	if o.dryRun {
		return nil
	}
	return a.requireConfirmable(o.yes)
}

// runGuarded carries out g after a dry run (when asked) and a confirmation (unless --yes).
func (a *app) runGuarded(ctx context.Context, c *api.Client, g guarded, o *guardOpts) error {
	if o.dryRun {
		res, err := c.Do(ctx, dryRunRequest(g.method, g.path, g.body, g.query))
		if err != nil {
			return err
		}
		return a.printDryRun(res.Body)
	}
	if !o.yes {
		s, err := describe(ctx, c, g.kind, g.resource)
		if err != nil {
			return err
		}
		a.note("You are about to %s %s.", g.action, s)
		if g.hasDryRun {
			res, err := c.Do(ctx, dryRunRequest(g.method, g.path, g.body, g.query))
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
		}
		if g.typed {
			if err := a.askTyped(s.Name); err != nil {
				return err
			}
		} else if err := a.askYesNo("Continue?"); err != nil {
			return err
		}
	}
	key, err := o.key()
	if err != nil {
		return err
	}
	return a.submit(ctx, c, api.Request{Method: g.method, Path: g.path, Query: g.query, Body: g.body, IdempotencyKey: key}, &o.writeOpts)
}

// dryRun sends a request with dry_run=true and prints what the API found.
func (a *app) dryRun(ctx context.Context, c *api.Client, method, path string, body any) error {
	res, err := c.Do(ctx, dryRunRequest(method, path, body))
	if err != nil {
		return err
	}
	return a.printDryRun(res.Body)
}

// dryRunRequest is a request with dry_run=true. The API wants an Idempotency-Key on every write,
// dry runs included, but does not keep it for a dry run; a fresh one is sent so that the key of the
// real request stays unused.
func dryRunRequest(method, path string, body any, query ...url.Values) api.Request {
	q := url.Values{"dry_run": {"true"}}
	for _, extra := range query {
		for k, v := range extra {
			q[k] = v
		}
	}
	return api.Request{Method: method, Path: path, Query: q, Body: body, IdempotencyKey: api.NewIdempotencyKey()}
}

// startWork sends a write that is not confirmed (create, start, attach...), honouring --dry-run when
// dryRun is not nil.
func (a *app) startWork(ctx context.Context, c *api.Client, method, path string, body any, o *writeOpts, dryRun bool) error {
	if dryRun {
		return a.dryRun(ctx, c, method, path, body)
	}
	key, err := o.key()
	if err != nil {
		return err
	}
	return a.submit(ctx, c, api.Request{Method: method, Path: path, Body: body, IdempotencyKey: key}, o)
}
