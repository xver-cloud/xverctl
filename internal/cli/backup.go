package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/xver-cloud/xverctl/internal/api"
	"github.com/xver-cloud/xverctl/internal/exitcode"
	"github.com/xver-cloud/xverctl/internal/output"
)

var backupCols = output.Cols("ID=id", "NAME=name", "KIND=kind", "STATUS=status", "SIZE_BYTES=size_bytes", "EXPIRES=expires_at", "CREATED=created_at")

func (a *app) backupCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "backup",
		Aliases: []string{"backups"},
		Short:   "Manage the backups of servers",
	}
	cmd.AddCommand(a.backupListCmd(), a.backupGetCmd(), a.backupCreateCmd(), a.backupRestoreCmd(), a.backupDeleteCmd(), a.backupPolicyCmd())
	return cmd
}

func (a *app) backupListCmd() *cobra.Command {
	var (
		o      listOpts
		server string
	)
	cmd := &cobra.Command{
		Use:     "list --server <server>",
		Aliases: []string{"ls"},
		Short:   "List the backups of a server",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveServer(cmd.Context(), c, server)
			if err != nil {
				return err
			}
			return a.list(cmd.Context(), c, "/servers/"+seg(id)+"/backups", nil, &o, backupCols)
		},
	}
	cmd.Flags().StringVar(&server, "server", "", "server ID or hostname (required)")
	_ = cmd.MarkFlagRequired("server")
	o.bind(cmd)
	return cmd
}

func (a *app) backupGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <backup-id>",
		Short: "Show a backup",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := backupID(args[0])
			if err != nil {
				return err
			}
			return a.get(cmd.Context(), c, "/backups/"+seg(id))
		},
	}
}

func backupID(ref string) (string, error) {
	if !isUUID(ref) {
		return "", fail(exitcode.Usage, "usage_error", "give the ID of the backup (see 'xverctl backup list --server <server>')")
	}
	return ref, nil
}

func (a *app) backupCreateCmd() *cobra.Command {
	var (
		o      writeOpts
		dryRun bool
		server string
	)
	cmd := &cobra.Command{
		Use:   "create --server <server>",
		Short: "Back a server up now (automatic backups must be on)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveServer(ctx, c, server)
			if err != nil {
				return err
			}
			return a.startWork(ctx, c, http.MethodPost, "/servers/"+seg(id)+"/backups", nil, &o, dryRun)
		},
	}
	cmd.Flags().StringVar(&server, "server", "", "server ID or hostname (required)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "check and show the price, without backing up")
	_ = cmd.MarkFlagRequired("server")
	o.bind(cmd, true)
	return cmd
}

func (a *app) backupRestoreCmd() *cobra.Command {
	var g guardOpts
	cmd := &cobra.Command{
		Use:   "restore <backup-id>",
		Short: "Overwrite the disk of a server with a backup",
		Long: `Restore a backup onto the server it was taken from. Everything written on the server's disk since
the backup is lost. A server with termination protection cannot be restored. The token needs
servers:delete and backups:read.

The API does not restore for a token yet (method_not_allowed): restore from the server page in the
console meanwhile.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.precheck(&g); err != nil {
				return err
			}
			id, err := backupID(args[0])
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			path := "/backups/" + seg(id) + "/restore"
			if g.dryRun || g.yes {
				return a.runGuarded(ctx, c, guarded{method: http.MethodPost, path: path}, &g)
			}
			var b struct {
				ServerID string `json:"server_id"`
			}
			if err := getJSON(ctx, c, "/backups/"+seg(id), nil, &b); err != nil {
				return err
			}
			return a.runGuarded(ctx, c, guarded{kind: "server", resource: "/servers/" + seg(b.ServerID), method: http.MethodPost, path: path,
				typed: true, hasDryRun: true, action: "OVERWRITE the disk, with backup " + id + ", of"}, &g)
		},
	}
	g.bind(cmd, true, true)
	return cmd
}

func (a *app) backupDeleteCmd() *cobra.Command {
	var g guardOpts
	cmd := &cobra.Command{
		Use:   "delete <backup-id>",
		Short: "Delete a backup, for good",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.precheck(&g); err != nil {
				return err
			}
			id, err := backupID(args[0])
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			path := "/backups/" + seg(id)
			return a.runGuarded(ctx, c, guarded{kind: "backup", resource: path, method: http.MethodDelete, path: path, typed: true, hasDryRun: true, action: "DELETE"}, &g)
		},
	}
	g.bind(cmd, true, true)
	return cmd
}

func (a *app) backupPolicyCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "policy", Short: "Show or set the automatic backups of a server"}
	var server string
	get := &cobra.Command{
		Use:   "get --server <server>",
		Short: "Show the automatic backup settings of a server",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveServer(cmd.Context(), c, server)
			if err != nil {
				return err
			}
			return a.get(cmd.Context(), c, "/servers/"+seg(id)+"/backup-policy")
		},
	}
	get.Flags().StringVar(&server, "server", "", "server ID or hostname (required)")
	_ = get.MarkFlagRequired("server")

	var (
		setServer      string
		input          string
		enabled        bool
		frequency      string
		everyHours     int
		weekdays       []string
		dayOfMonth     int
		startingAt     string
		retentionCount int
		retentionUnit  string
	)
	set := &cobra.Command{
		Use:   "set --server <server> [flags]",
		Short: "Set the automatic backup settings of a server",
		Long: `Set the automatic backups of a server. Flags that are not given keep their current value.
Changing the settings does not delete backups that exist. --enabled=false turns them off and keeps
the rest. The token needs backups:manage.`,
		Example: `  xverctl backup policy set --server web-01 --enabled --frequency daily --every-hours 12 --retention-count 7 --retention-unit day
  xverctl backup policy set --server web-01 --frequency weekly --weekday mon --weekday thu --starting-at 02:00
  xverctl backup policy set --server web-01 --input policy.json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveServer(ctx, c, setServer)
			if err != nil {
				return err
			}
			path := "/servers/" + seg(id) + "/backup-policy"
			var body map[string]any
			if input != "" {
				data, err := a.readFileArg(input)
				if err != nil {
					return err
				}
				if err := json.Unmarshal(data, &body); err != nil {
					return fail(exitcode.Usage, "usage_error", "%s is not a JSON object: %v", input, err)
				}
			} else {
				if err := getJSON(ctx, c, path, nil, &body); err != nil {
					return err
				}
				f := cmd.Flags()
				if f.Changed("enabled") {
					body["enabled"] = enabled
				}
				if f.Changed("frequency") {
					body["frequency"] = frequency
				}
				if f.Changed("every-hours") {
					body["every_hours"] = everyHours
				}
				if f.Changed("weekday") {
					days, err := backupWeekdays(weekdays)
					if err != nil {
						return err
					}
					body["weekdays"] = days
				}
				if f.Changed("day-of-month") {
					body["day_of_month"] = dayOfMonth
				}
				if f.Changed("starting-at") {
					at, err := startingTime(startingAt, time.Now())
					if err != nil {
						return err
					}
					body["starting_at"] = at
				}
				if f.Changed("retention-count") {
					body["retention_count"] = retentionCount
				}
				if f.Changed("retention-unit") {
					body["retention_unit"] = retentionUnit
				}
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodPut, Path: path, Body: body})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
	f := set.Flags()
	f.StringVar(&setServer, "server", "", "server ID or hostname (required)")
	f.StringVar(&input, "input", "", "JSON file with the whole policy ('-' reads standard input)")
	f.BoolVar(&enabled, "enabled", false, "automatic backups on (--enabled=false turns them off)")
	f.StringVar(&frequency, "frequency", "", "daily, weekly or monthly")
	f.IntVar(&everyHours, "every-hours", 0, "hours between backups")
	f.StringSliceVar(&weekdays, "weekday", nil, "day of a weekly backup: mon, tue, wed, thu, fri, sat or sun, or 0-6 with 0 = Sunday (repeatable, or comma-separated)")
	f.IntVar(&dayOfMonth, "day-of-month", 0, "day of the month")
	f.StringVar(&startingAt, "starting-at", "", "when to start: HH:MM today, Bangkok time, or an RFC 3339 time")
	f.IntVar(&retentionCount, "retention-count", 0, "how many to keep")
	f.StringVar(&retentionUnit, "retention-unit", "", "day, week, month or year")
	_ = set.MarkFlagRequired("server")
	cmd.AddCommand(get, set)
	return cmd
}

// backupWeekdays turns --weekday values into the names the API takes (parseDay), each once.
func backupWeekdays(values []string) ([]string, error) {
	out := []string{}
	for _, v := range values {
		day, ok := parseDay(v)
		if !ok {
			return nil, fail(exitcode.Usage, "usage_error", "--weekday %q is not a day: use mon, tue, wed, thu, fri, sat or sun", v)
		}
		if !slices.Contains(out, day) {
			out = append(out, day)
		}
	}
	return out, nil
}

// bangkok is the time of the console's backup settings.
var bangkok = time.FixedZone("ICT", 7*60*60)

// startingTime is --starting-at as the API takes it: an RFC 3339 time, or HH:MM of the day of now in
// Bangkok.
func startingTime(value string, now time.Time) (string, error) {
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t.UTC().Format(time.RFC3339), nil
	}
	var h, m int
	if _, err := fmt.Sscanf(value, "%d:%d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 || len(value) > 5 {
		return "", fail(exitcode.Usage, "usage_error", "--starting-at %q is not HH:MM or an RFC 3339 time", value)
	}
	day := now.In(bangkok)
	return time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, bangkok).UTC().Format(time.RFC3339), nil
}
