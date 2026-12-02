package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/xver-cloud/xverctl/internal/api"
	"github.com/xver-cloud/xverctl/internal/exitcode"
	"github.com/xver-cloud/xverctl/internal/output"
)

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func isUUID(s string) bool { return uuidRe.MatchString(s) }

var idempotencyKeyRe = regexp.MustCompile(`^[A-Za-z0-9_-]{16,100}$`)

// listOpts are the flags of every list command.
type listOpts struct {
	limit  int
	cursor string
	all    bool
}

func (o *listOpts) bind(cmd *cobra.Command) {
	cmd.Flags().IntVar(&o.limit, "limit", 0, "items per page (1-100, the API's default is 25)")
	cmd.Flags().StringVar(&o.cursor, "cursor", "", "the next_cursor of the previous page")
	cmd.Flags().BoolVar(&o.all, "all", false, "fetch every page")
	cmd.MarkFlagsMutuallyExclusive("all", "cursor")
}

func (o *listOpts) query(q url.Values) url.Values {
	if q == nil {
		q = url.Values{}
	}
	if o.limit != 0 {
		q.Set("limit", strconv.Itoa(o.limit))
	}
	if o.cursor != "" {
		q.Set("cursor", o.cursor)
	}
	return q
}

// list fetches a list and prints it.
func (a *app) list(ctx context.Context, c *api.Client, path string, q url.Values, o *listOpts, cols []output.Column) error {
	q = o.query(q)
	var doc []byte
	if o.all {
		var err error
		if doc, err = c.ListAll(ctx, api.Request{Method: http.MethodGet, Path: path, Query: q}); err != nil {
			return err
		}
	} else {
		res, err := c.Do(ctx, api.Request{Method: http.MethodGet, Path: path, Query: q})
		if err != nil {
			return err
		}
		doc = res.Body
		if a.format() == output.Table {
			defer a.morePages(doc)
		}
	}
	return a.printer().Raw(doc, cols)
}

func (a *app) morePages(doc []byte) {
	var l api.List
	if json.Unmarshal(doc, &l) == nil && l.NextCursor != nil && *l.NextCursor != "" {
		a.note("More items: add --all, or --cursor %s", *l.NextCursor)
	}
}

// get fetches one object and prints it.
func (a *app) get(ctx context.Context, c *api.Client, path string) error {
	res, err := c.Do(ctx, api.Request{Method: http.MethodGet, Path: path})
	if err != nil {
		return err
	}
	return a.printer().Raw(res.Body, nil)
}

// getJSON fetches path into v.
func getJSON(ctx context.Context, c *api.Client, path string, q url.Values, v any) error {
	res, err := c.Do(ctx, api.Request{Method: http.MethodGet, Path: path, Query: q})
	if err != nil {
		return err
	}
	return json.Unmarshal(res.Body, v)
}

func seg(id string) string { return url.PathEscape(id) }

// writeOpts are the flags of commands that start work on the server.
type writeOpts struct {
	idempotencyKey string
	wait           bool
	timeout        time.Duration
	// afterWait, when set, runs once --wait saw the operation succeed (its answer printed), with what is left
	// of --timeout: for example to wait for a new Windows server's desktop too.
	afterWait func(ctx context.Context, op *Operation, left time.Duration) error
}

func (o *writeOpts) bind(cmd *cobra.Command, canWait bool) {
	cmd.Flags().StringVar(&o.idempotencyKey, "idempotency-key", "", "key that makes retrying this request safe (random when not given)")
	if canWait {
		cmd.Flags().BoolVar(&o.wait, "wait", false, "wait until the operation finishes")
		cmd.Flags().DurationVar(&o.timeout, "timeout", 30*time.Minute, "how long --wait waits")
	}
}

func (o *writeOpts) key() (string, error) {
	if o.idempotencyKey == "" {
		return api.NewIdempotencyKey(), nil
	}
	if !idempotencyKeyRe.MatchString(o.idempotencyKey) {
		return "", fail(exitcode.Usage, "usage_error", "--idempotency-key must be 16 to 100 letters, digits, '_' or '-'")
	}
	return o.idempotencyKey, nil
}

// Operation is the part of an operation that xverctl reads.
type Operation struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Status   string `json:"status"`
	Resource struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"resource"`
	Error *struct {
		Code   string `json:"code"`
		Detail string `json:"detail"`
	} `json:"error"`
}

func (o *Operation) done() bool { return o.Status == "succeeded" || o.Status == "failed" }

// submit sends a write that answers with an operation (and maybe the resource), prints the answer,
// and waits for the operation when asked. field is where the operation is in the answer.
func (a *app) submit(ctx context.Context, c *api.Client, r api.Request, o *writeOpts) error {
	res, err := c.Do(ctx, r)
	if err != nil {
		return err
	}
	if res.Status == http.StatusNoContent || len(res.Body) == 0 {
		return nil
	}
	var env map[string]json.RawMessage
	if err := json.Unmarshal(res.Body, &env); err != nil {
		return a.printer().Raw(res.Body, nil)
	}
	if _, isDry := env["dry_run"]; isDry {
		return a.printDryRun(res.Body)
	}
	raw, ok := env["operation"]
	if !ok {
		return a.printer().Raw(res.Body, nil)
	}
	var op Operation
	if err := json.Unmarshal(raw, &op); err != nil || op.ID == "" {
		return a.printer().Raw(res.Body, nil)
	}
	if !o.wait {
		if a.format() == output.Table {
			a.note("Started %s (operation %s). Follow it with: xverctl operation wait %s", op.Kind, op.ID, op.ID)
		}
		return a.printer().Raw(res.Body, nil)
	}
	started := time.Now()
	final, finalRaw, err := a.waitOperation(ctx, c, op.ID, o.timeout)
	if finalRaw != nil {
		env["operation"] = finalRaw
		doc, _ := json.Marshal(env)
		if perr := a.printer().Raw(doc, nil); perr != nil && err == nil {
			err = perr
		}
	}
	if err != nil {
		return err
	}
	if err := operationResult(final); err != nil {
		return err
	}
	if o.afterWait != nil {
		timeout := o.timeout
		if timeout <= 0 {
			timeout = 30 * time.Minute
		}
		return o.afterWait(ctx, final, timeout-time.Since(started))
	}
	return nil
}

func operationResult(op *Operation) error {
	if op.Status == "failed" {
		code, detail := "", ""
		if op.Error != nil {
			code, detail = op.Error.Code, op.Error.Detail
		}
		return &exitError{code: exitcode.FromCode(code), err: fmt.Errorf("operation %s (%s) failed: %s (code: %s)", op.ID, op.Kind, orDash(output.Clean(detail)), orDash(code))}
	}
	return nil
}

// waitOperation polls an operation until it finishes or timeout passes.
func (a *app) waitOperation(ctx context.Context, c *api.Client, id string, timeout time.Duration) (*Operation, json.RawMessage, error) {
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	deadline := time.Now().Add(timeout)
	last := ""
	for {
		res, err := c.Do(ctx, api.Request{Method: http.MethodGet, Path: "/operations/" + seg(id)})
		if err != nil {
			return nil, nil, err
		}
		var op Operation
		if err := json.Unmarshal(res.Body, &op); err != nil {
			return nil, nil, fmt.Errorf("the API answered with something that is not an operation: %w", err)
		}
		if op.Status != last {
			a.note("Operation %s (%s): %s", op.ID, op.Kind, op.Status)
			last = op.Status
		}
		if op.done() {
			return &op, res.Body, nil
		}
		wait := res.RetryAfter()
		if wait <= 0 {
			wait = 2 * time.Second
		}
		if wait > 15*time.Second {
			wait = 15 * time.Second
		}
		if time.Now().Add(wait).After(deadline) {
			// No problem document: the operation, still running, is the one JSON document printed.
			return &op, res.Body, &exitError{code: exitcode.Timeout,
				err: fmt.Errorf("stopped waiting after %s; operation %s is still %s. Keep waiting with: xverctl operation wait %s", timeout, op.ID, op.Status, op.ID)}
		}
		if err := c.Sleep(ctx, wait); err != nil {
			return nil, nil, err
		}
	}
}

// DryRun is the answer of a dry run.
type DryRun struct {
	CanExecute  bool     `json:"can_execute"`
	Destructive bool     `json:"destructive"`
	Warnings    []string `json:"warnings"`
	Blockers    []struct {
		Code   string `json:"code"`
		Detail string `json:"detail"`
	} `json:"blockers"`
	Price         *Price   `json:"price"`
	PreviousPrice *Price   `json:"previous_price"`
	PriceNotes    []string `json:"price_notes"`
}

// Price is money as the API writes it: decimal strings.
type Price struct {
	Currency   string `json:"currency"`
	Hourly     string `json:"hourly"`
	MonthlyMax string `json:"monthly_max"`
}

func (p *Price) String() string {
	if p == nil {
		return "unchanged"
	}
	return fmt.Sprintf("%s %s/hour, at most %s %s/month", p.Hourly, p.Currency, p.MonthlyMax, p.Currency)
}

// printDryRun prints a dry run and fails with the exit code of its first blocker.
func (a *app) printDryRun(doc []byte) error {
	var d DryRun
	if err := json.Unmarshal(doc, &d); err != nil {
		return a.printer().Raw(doc, nil)
	}
	if a.format() == output.Table {
		a.describeDryRun(&d, a.Out)
	} else if err := a.printer().Raw(doc, nil); err != nil {
		return err
	}
	return dryRunResult(&d)
}

func dryRunResult(d *DryRun) error {
	if d.CanExecute {
		return nil
	}
	code := exitcode.Usage
	if len(d.Blockers) > 0 {
		code = exitcode.FromCode(d.Blockers[0].Code)
	}
	return &exitError{code: code, err: errors.New("the dry run found something that stops this request")}
}

func (a *app) describeDryRun(d *DryRun, w interface{ Write([]byte) (int, error) }) {
	fmt.Fprintf(w, "Can be carried out: %s\n", yesNo(d.CanExecute))
	if d.Destructive {
		fmt.Fprintln(w, "Destructive: yes, data will be deleted or overwritten")
	}
	if d.PreviousPrice != nil {
		fmt.Fprintf(w, "Price now: %s\n", d.PreviousPrice)
	}
	if d.Price != nil {
		fmt.Fprintf(w, "Price after: %s\n", d.Price)
	}
	for _, n := range d.PriceNotes {
		fmt.Fprintf(w, "  %s\n", output.Clean(n))
	}
	for _, warn := range d.Warnings {
		fmt.Fprintf(w, "Warning: %s\n", output.Clean(warn))
	}
	for _, b := range d.Blockers {
		fmt.Fprintf(w, "Blocked: %s (%s)\n", output.Clean(b.Detail), b.Code)
	}
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// requireConfirmable fails at once, before any request, when nobody can answer and --yes is absent.
func (a *app) requireConfirmable(yes bool) error {
	if yes || a.InTTY {
		return nil
	}
	return fail(exitcode.Confirm, "confirmation_required", "this command needs confirmation: run it in a terminal, or add --yes")
}

// askYesNo asks a y/N question on the terminal.
func (a *app) askYesNo(question string) error {
	fmt.Fprintf(a.Err, "%s [y/N]: ", question)
	answer, err := a.readLine()
	if err != nil {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return nil
	}
	return fail(exitcode.Confirm, "not_confirmed", "not confirmed, nothing was changed")
}

// askTyped asks the person to type name to go on.
func (a *app) askTyped(name string) error {
	fmt.Fprintf(a.Err, "Type %q to confirm: ", output.Clean(name))
	answer, err := a.readLine()
	if err != nil {
		return err
	}
	if strings.TrimSpace(answer) != name {
		return fail(exitcode.Confirm, "not_confirmed", "the name did not match, nothing was changed")
	}
	return nil
}

func (a *app) readLine() (string, error) {
	if a.lineReader == nil {
		a.lineReader = bufio.NewReader(a.In)
	}
	line, err := a.lineReader.ReadString('\n')
	if err != nil && line == "" {
		return "", fail(exitcode.Confirm, "not_confirmed", "no answer, nothing was changed")
	}
	return line, nil
}
