package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/xver-cloud/xverctl/internal/api"
	"github.com/xver-cloud/xverctl/internal/exitcode"
	"github.com/xver-cloud/xverctl/internal/output"
)

// Updates of the Marketplace apps installed on a server: what each runs and what is newer, its known
// vulnerabilities, the server's weekly update window and the runs, with update now, automatic updates,
// skip, keep the snapshot and roll back.

var serverAppCols = output.Cols("ID=item_id", "APP=app", "VERSION=version", "NEW=new", "KIND=kind", "AUTO=auto", "ADVISORIES=advisories")

// serverApps is the part of GET /servers/{id}/apps that xverctl reads.
type serverApps struct {
	Window struct {
		Weekday  string `json:"weekday"`
		Hour     int    `json:"hour"`
		Timezone string `json:"timezone"`
		NextAt   string `json:"next_at"`
	} `json:"window"`
	Invite bool        `json:"invite"`
	Apps   []serverApp `json:"apps"`
	Runs   []appRun    `json:"runs"`
}

type serverApp struct {
	ItemID     string `json:"item_id"`
	App        string `json:"app"`
	Name       string `json:"name"`
	Version    string `json:"version"`
	Managed    string `json:"managed"`
	AutoUpdate bool   `json:"auto_update"`
	Available  *struct {
		Version         string `json:"version"`
		Kind            string `json:"kind"`
		ConsentRequired bool   `json:"consent_required"`
	} `json:"available"`
	Advisories []struct {
		Severity string `json:"severity"`
	} `json:"advisories"`
}

type appReason struct {
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

type appRun struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Status     string     `json:"status"`
	Reason     *appReason `json:"reason"`
	DueAt      string     `json:"due_at"`
	FinishedAt *string    `json:"finished_at"`
	Snapshot   struct {
		Status    string  `json:"status"`
		BackupID  *string `json:"backup_id"`
		TakenAt   *string `json:"taken_at"`
		ExpiresAt *string `json:"expires_at"`
		Kept      bool    `json:"kept"`
	} `json:"snapshot"`
	Rollback struct {
		Status    string     `json:"status"`
		Available bool       `json:"available"`
		BlockedBy *appReason `json:"blocked_by"`
	} `json:"rollback"`
	Items []struct {
		App    string `json:"app"`
		From   string `json:"from"`
		To     string `json:"to"`
		Status string `json:"status"`
	} `json:"items"`
}

// open: the run has not ended.
func (r *appRun) open() bool {
	return r.Status == "scheduled" || r.Status == "snapshotting" || r.Status == "updating"
}

var severityRank = map[string]int{"low": 1, "medium": 2, "high": 3, "critical": 4}

func (s *serverApp) row() map[string]any {
	row := map[string]any{"item_id": s.ItemID, "app": s.App, "version": orDash(s.Version), "new": "-", "kind": "-", "advisories": "-"}
	switch {
	case s.Managed == "self":
		row["auto"] = "self-updating"
	case s.AutoUpdate:
		row["auto"] = "on"
	default:
		row["auto"] = "off"
	}
	if s.Available != nil {
		row["new"], row["kind"] = s.Available.Version, s.Available.Kind
		if s.Available.ConsentRequired {
			row["kind"] = s.Available.Kind + " (new terms)"
		}
	}
	if n := len(s.Advisories); n > 0 {
		worst := ""
		for _, a := range s.Advisories {
			if severityRank[a.Severity] > severityRank[worst] {
				worst = a.Severity
			}
		}
		row["advisories"] = fmt.Sprintf("%d (%s)", n, orDash(worst))
	}
	return row
}

var weekdayNames = map[string]string{"sun": "Sunday", "mon": "Monday", "tue": "Tuesday", "wed": "Wednesday", "thu": "Thursday", "fri": "Friday", "sat": "Saturday"}

// parseDay is a day of the week as the API writes it: sun, mon, ... (a full name or 0-6 from Sunday too).
func parseDay(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	for short, long := range weekdayNames {
		if s == short || s == strings.ToLower(long) {
			return short, true
		}
	}
	if len(s) == 1 && s[0] >= '0' && s[0] <= '6' {
		return []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}[s[0]-'0'], true
	}
	return "", false
}

func (a *app) serverAppsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "apps <server>",
		Short: "List the Marketplace apps of a server: versions, newer releases, advisories, update window and runs",
		Long: `List the Marketplace apps installed on a server: the release each runs, a newer one and its kind
(minor: installed in the server's weekly window when automatic updates are on; security: at once when
they are on; major: only when asked), automatic updates on or off, and known vulnerabilities (how many,
and the worst). Then the server's update window and its latest run.

Every update run first takes a snapshot of the whole server, billed as a backup and deleted after
seven days unless kept. A run can be rolled back to its snapshot while it is the server's latest.`,
		Example: `  xverctl server apps web-01
  xverctl server apps update web-01 --wait
  xverctl server apps auto web-01 n8n on
  xverctl server apps window web-01 --day sun --hour 3
  xverctl server apps rollback web-01 <run-id>`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveServer(ctx, c, args[0])
			if err != nil {
				return err
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodGet, Path: appsPath(id)})
			if err != nil {
				return err
			}
			if a.format() != output.Table {
				return a.printer().Raw(res.Body, nil)
			}
			var v serverApps
			if err := json.Unmarshal(res.Body, &v); err != nil {
				return fmt.Errorf("the API answered with something that is not the apps of a server: %w", err)
			}
			return a.printServerApps(&v, args[0])
		},
	}
	cmd.AddCommand(a.serverAppsUpdateCmd(), a.serverAppsAutoCmd(), a.serverAppsWindowCmd(), a.serverAppsRollbackCmd(),
		a.serverAppsRunCmd("skip", "Skip an update run that waits for the server's window", http.MethodPost, "/skip"),
		a.serverAppsKeepCmd())
	return cmd
}

func appsPath(serverID string) string { return "/servers/" + seg(serverID) + "/apps" }

func appRunPath(serverID, runID string) string {
	return "/servers/" + seg(serverID) + "/app-updates/" + seg(runID)
}

func (a *app) printServerApps(v *serverApps, server string) error {
	rows := make([]any, 0, len(v.Apps))
	for i := range v.Apps {
		rows = append(rows, v.Apps[i].row())
	}
	if len(rows) == 0 {
		fmt.Fprintln(a.Out, "No Marketplace app on this server.")
	} else if err := output.WriteTable(a.Out, serverAppCols, rows); err != nil {
		return err
	}
	w := v.Window
	fmt.Fprintf(a.Out, "\nUpdate window: %s %02d:00 %s (next %s)\n", orDash(weekdayNames[w.Weekday]), w.Hour, w.Timezone, orDash(w.NextAt))
	if len(v.Runs) == 0 {
		fmt.Fprintln(a.Out, "Latest run: none")
	} else {
		fmt.Fprintln(a.Out, "Latest run: "+v.Runs[0].summary())
	}
	if v.Invite {
		a.note("Apps installed before automatic updates have them off. Turn them on with: xverctl server apps auto %s <app> on", server)
	}
	return nil
}

// summary is a run in one line, for people.
func (r *appRun) summary() string {
	var apps []string
	for _, it := range r.Items {
		apps = append(apps, fmt.Sprintf("%s %s→%s %s", output.Clean(it.App), orDash(output.Clean(it.From)), orDash(output.Clean(it.To)), it.Status))
	}
	when := "due " + r.DueAt
	if r.FinishedAt != nil {
		when = "finished " + *r.FinishedAt
	}
	out := fmt.Sprintf("%s %s %s, %s", r.ID, r.Kind, r.Status, when)
	if r.Reason != nil {
		out += " (" + output.Clean(r.Reason.Detail) + ")"
	}
	if len(apps) > 0 {
		out += "; " + strings.Join(apps, ", ")
	}
	switch s := r.Snapshot; {
	case s.Status == "ready" && s.Kept:
		out += "; snapshot kept"
	case s.Status == "ready" && s.ExpiresAt != nil:
		out += "; snapshot until " + *s.ExpiresAt
	default:
		out += "; snapshot " + s.Status
	}
	switch {
	case r.Rollback.Status == "done":
		out += "; rolled back"
	case r.Rollback.Available:
		out += "; can be rolled back"
	}
	return out
}

// serverAndApps resolves the server and reads its apps.
func (a *app) serverAndApps(ctx context.Context, c *api.Client, ref string) (string, *serverApps, error) {
	id, err := a.resolveServer(ctx, c, ref)
	if err != nil {
		return "", nil, err
	}
	var v serverApps
	if err := getJSON(ctx, c, appsPath(id), nil, &v); err != nil {
		return "", nil, err
	}
	return id, &v, nil
}

// findApp is an app of the server by its item ID or its slug.
func findApp(v *serverApps, ref, server string) (*serverApp, error) {
	for i := range v.Apps {
		if strings.EqualFold(v.Apps[i].ItemID, ref) || v.Apps[i].App == ref {
			return &v.Apps[i], nil
		}
	}
	return nil, fail(exitcode.NotFound, "resource_not_found", "no app %q on server %s: see 'xverctl server apps %s'", output.Clean(ref), server, server)
}

func (a *app) serverAppsUpdateCmd() *cobra.Command {
	var w writeOpts
	cmd := &cobra.Command{
		Use:   "update <server> [app...]",
		Short: "Update apps of a server now (without apps: every app with a newer release)",
		Long: `Update apps of a server to their newer release now, major releases too. Name apps by slug or ID;
without any, every app that has a newer release, apart from those whose new terms must first be
accepted by a person in the console (server page, Apps).

The run first takes a snapshot of the whole server, billed as a backup and kept seven days, then
updates the apps one by one. --wait follows it to its end.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id, v, err := a.serverAndApps(ctx, c, args[0])
			if err != nil {
				return err
			}
			var apps []string
			if len(args) > 1 {
				for _, ref := range args[1:] {
					app, err := findApp(v, ref, args[0])
					if err != nil {
						return err
					}
					if !contains(apps, app.ItemID) {
						apps = append(apps, app.ItemID)
					}
				}
			} else {
				for _, app := range v.Apps {
					switch {
					case app.Available == nil:
					case app.Available.ConsentRequired:
						a.note("%s %s has new terms: a person accepts them in the console (server page, Apps) before it is updated.", output.Clean(app.App), app.Available.Version)
					default:
						apps = append(apps, app.ItemID)
					}
				}
				if len(apps) == 0 {
					a.note("No app of %s has a newer release to install.", args[0])
					return nil
				}
			}
			key, err := w.key()
			if err != nil {
				return err
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodPost, Path: "/servers/" + seg(id) + "/app-updates", Body: map[string]any{"apps": apps}, IdempotencyKey: key})
			if err != nil {
				return err
			}
			var run appRun
			if err := json.Unmarshal(res.Body, &run); err != nil || run.ID == "" {
				return a.printer().Raw(res.Body, nil)
			}
			if !w.wait {
				if a.format() == output.Table {
					a.note("Started update run %s: a snapshot of the whole server (billed as a backup, kept 7 days), then the apps. Follow it with: xverctl server apps %s", run.ID, args[0])
				}
				return a.printer().Raw(res.Body, nil)
			}
			return a.waitAppRun(ctx, c, id, run.ID, w.timeout)
		},
	}
	w.bind(cmd, true)
	cmd.Flag("wait").Usage = "wait until the run ends"
	return cmd
}

// waitAppRun polls the server's apps until run ends, then prints it; a run that did not succeed is an error.
func (a *app) waitAppRun(ctx context.Context, c *api.Client, serverID, runID string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	deadline := time.Now().Add(timeout)
	last := ""
	for {
		res, err := c.Do(ctx, api.Request{Method: http.MethodGet, Path: appsPath(serverID)})
		if err != nil {
			return err
		}
		var doc struct {
			Runs []json.RawMessage `json:"runs"`
		}
		if err := json.Unmarshal(res.Body, &doc); err != nil {
			return fmt.Errorf("the API answered with something that is not the apps of a server: %w", err)
		}
		var raw json.RawMessage
		var run appRun
		for _, r := range doc.Runs {
			if json.Unmarshal(r, &run) == nil && run.ID == runID {
				raw = r
				break
			}
		}
		if raw == nil {
			return fail(exitcode.NotFound, "resource_not_found", "update run %s is not among the server's runs", runID)
		}
		if run.Status != last {
			a.note("Update run %s: %s", run.ID, run.Status)
			last = run.Status
		}
		if !run.open() {
			if err := a.printer().Raw(raw, nil); err != nil {
				return err
			}
			if run.Status != "succeeded" {
				code := ""
				if run.Reason != nil {
					code = run.Reason.Code
				}
				return &exitError{code: exitcode.General, problemCode: code, err: fmt.Errorf("update run %s ended %s", run.ID, run.Status)}
			}
			return nil
		}
		wait := res.RetryAfter()
		if wait <= 0 {
			wait = 5 * time.Second
		}
		if time.Now().Add(wait).After(deadline) {
			_ = a.printer().Raw(raw, nil)
			return &exitError{code: exitcode.Timeout, err: fmt.Errorf("stopped waiting after %s; update run %s is still %s. Look again with: xverctl server apps %s", timeout, run.ID, run.Status, serverID)}
		}
		if err := c.Sleep(ctx, wait); err != nil {
			return err
		}
	}
}

func (a *app) serverAppsAutoCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "auto <server> <app> on|off",
		Short: "Turn automatic updates of an app on or off",
		Long: `Turn automatic updates of an app on or off. On: minor releases in the server's weekly window and
security releases at once, each after a snapshot of the whole server billed as a backup. Major
releases are never installed on their own.`,
		Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			var on bool
			switch strings.ToLower(args[2]) {
			case "on":
				on = true
			case "off":
			default:
				return fail(exitcode.Usage, "usage_error", "say on or off, not %q", output.Clean(args[2]))
			}
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id, v, err := a.serverAndApps(ctx, c, args[0])
			if err != nil {
				return err
			}
			app, err := findApp(v, args[1], args[0])
			if err != nil {
				return err
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodPatch, Path: appsPath(id) + "/" + seg(app.ItemID), Body: map[string]any{"auto_update": on}})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
}

func (a *app) serverAppsWindowCmd() *cobra.Command {
	var (
		day  string
		hour int
	)
	cmd := &cobra.Command{
		Use:   "window <server> --day <day> --hour <hour>",
		Short: "Set the weekly hour in which a server's apps are updated (Asia/Bangkok)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, ok := parseDay(day)
			if !ok {
				return fail(exitcode.Usage, "usage_error", "--day is one of sun, mon, tue, wed, thu, fri, sat")
			}
			if hour < 0 || hour > 23 {
				return fail(exitcode.Usage, "usage_error", "--hour is 0 to 23 (Asia/Bangkok)")
			}
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveServer(ctx, c, args[0])
			if err != nil {
				return err
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodPut, Path: "/servers/" + seg(id) + "/app-update-window", Body: map[string]any{"weekday": d, "hour": hour}})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
	cmd.Flags().StringVar(&day, "day", "", "day of the week: sun, mon, tue, wed, thu, fri or sat (required)")
	cmd.Flags().IntVar(&hour, "hour", 0, "hour of the day, 0-23, Asia/Bangkok (required)")
	_ = cmd.MarkFlagRequired("day")
	_ = cmd.MarkFlagRequired("hour")
	return cmd
}

func (a *app) serverAppsRollbackCmd() *cobra.Command {
	var g guardOpts
	cmd := &cobra.Command{
		Use:   "rollback <server> <run-id>",
		Short: "Roll a server back to the snapshot taken before an update run (data written since is lost)",
		Long: `Put the whole server back as it was when the run's snapshot was taken: everything written since is
lost and the server restarts. Only the server's latest run can be rolled back, while its snapshot
exists and nothing was installed or removed since. It asks you to type the server's hostname;
--yes does not. Needs a token with servers:delete.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.precheck(&g); err != nil {
				return err
			}
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id, v, err := a.serverAndApps(ctx, c, args[0])
			if err != nil {
				return err
			}
			var run *appRun
			for i := range v.Runs {
				if strings.EqualFold(v.Runs[i].ID, args[1]) {
					run = &v.Runs[i]
				}
			}
			if run == nil {
				return fail(exitcode.NotFound, "resource_not_found", "no update run %s on server %s: see 'xverctl server apps %s'", output.Clean(args[1]), args[0], args[0])
			}
			if !run.Rollback.Available {
				why := "only the latest update with its snapshot can be (rollback_unavailable)"
				switch b := run.Rollback.BlockedBy; {
				case b != nil:
					why = fmt.Sprintf("%s (%s)", output.Clean(b.Detail), b.Code)
				case run.Rollback.Status == "done":
					why = "it was rolled back already"
				case run.Rollback.Status == "rolling_back":
					why = "it is being rolled back now"
				}
				return fail(exitcode.Conflict, "rollback_unavailable", "update run %s cannot be rolled back: %s", run.ID, why)
			}
			if !g.yes {
				taken := "its snapshot"
				if run.Snapshot.TakenAt != nil {
					taken = *run.Snapshot.TakenAt
				}
				a.note("Rolling back update run %s puts the whole server back to %s: everything written since is lost, and it restarts.", run.ID, taken)
			}
			return a.runGuarded(ctx, c, guarded{kind: "server", resource: "/servers/" + seg(id), method: http.MethodPost,
				path: appRunPath(id, run.ID) + "/rollback", typed: true, action: "roll back"}, &g)
		},
	}
	g.bind(cmd, false, false)
	return cmd
}

func (a *app) serverAppsRunCmd(use, short, method, suffix string) *cobra.Command {
	return &cobra.Command{
		Use:   use + " <server> <run-id>",
		Short: short,
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveServer(ctx, c, args[0])
			if err != nil {
				return err
			}
			res, err := c.Do(ctx, api.Request{Method: method, Path: appRunPath(id, args[1]) + suffix})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
}

func (a *app) serverAppsKeepCmd() *cobra.Command {
	var off bool
	cmd := &cobra.Command{
		Use:   "keep <server> <run-id>",
		Short: "Keep the snapshot of an update run until deleted (--off: delete it at seven days again)",
		Long: `Keep the snapshot of an update run until it is deleted on the Backups page; it is billed as a backup
while kept. --off lets it be deleted seven days after it was taken.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveServer(ctx, c, args[0])
			if err != nil {
				return err
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodPut, Path: appRunPath(id, args[1]) + "/snapshot", Body: map[string]any{"keep": !off}})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
	cmd.Flags().BoolVar(&off, "off", false, "stop keeping it: deleted seven days after it was taken")
	return cmd
}
