package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/xver-cloud/xverctl/internal/api"
	"github.com/xver-cloud/xverctl/internal/exitcode"
	"github.com/xver-cloud/xverctl/internal/output"
)

var (
	bucketCols     = output.Cols("NAME=name", "PUBLIC=public", "SIZE_BYTES=size_bytes", "OBJECTS=object_count", "PUBLIC_URL=public_url", "CREATED=created_at")
	storageKeyCols = output.Cols("ACCESS_KEY_ID=access_key_id", "NAME=name", "PERMISSION=permission", "ALL_BUCKETS=all_buckets", "BUCKETS=buckets", "CREATED=created_at")
	usageCols      = output.Cols("AT=at", "BYTES=bytes")
)

func (a *app) storageCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "storage",
		Aliases: []string{"object-storage", "s3"},
		Short:   "Object Storage (S3): buckets, S3 configuration and usage",
		Long: `Object Storage keeps files in buckets behind an S3 endpoint (https://bkk1.xverstorage.com, region bkk1,
path-style). It belongs to the account, not to a project. It costs 0.5 THB per GB-month from the first
byte (there is no free allowance), billed by the hour on what is stored; there is no fee for data out
or for requests. Speed: 200 Mbit/s with
identity verification level 1, 500 Mbit/s with level 2.

Make buckets with xverctl; upload and download with any S3 client (aws-cli, rclone, SDKs). The S3
credentials come with an API token: a token with a storage permission is also an S3 key ('xverctl token
create --name <name> --storage write [--bucket <bucket>]'). 'xverctl storage key config' prints a ready
configuration from a token (the rclone one sets no_check_bucket, because an S3 key cannot create
buckets). A public bucket is read at https://<bucket>.bkk1.xverstorage.com/<object>.

Object Storage is in beta: an account that is not in it gets storage_not_available (exit code 3).
The token needs storage:read to look, storage:manage to enable it and make buckets, and storage:delete
to delete a bucket or a legacy key.`,
		Example: `  xverctl storage show -o json
  xverctl storage enable
  xverctl storage bucket create my-backups
  (umask 077; xverctl token create --name backup --storage write --bucket my-backups -o json > backup-token.json)
  (umask 077; jq -r .token backup-token.json | xverctl storage key config --token-stdin --format rclone > xver-rclone.conf)
  rclone --config xver-rclone.conf copy ./backups xver:my-backups/
  xverctl storage bucket public my-site
  xverctl storage bucket cors set my-site --origin https://example.com --method GET`,
	}
	cmd.AddCommand(a.storageShowCmd(), a.storageEnableCmd(), a.storageUsageCmd(), a.storageCapCmd(), a.bucketCmd(), a.storageKeyCmd())
	return cmd
}

func (a *app) storageShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "show",
		Aliases: []string{"get", "status"},
		Short:   "Show whether Object Storage is enabled, its endpoint, prices, limits and what it holds",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			return a.get(cmd.Context(), c, "/storage")
		},
	}
}

func (a *app) storageEnableCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "enable",
		Short: "Enable Object Storage for the account (needs a verified identity and credit)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			res, err := c.Do(cmd.Context(), api.Request{Method: http.MethodPost, Path: "/storage/enable"})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
}

func (a *app) storageUsageCmd() *cobra.Command {
	var rng string
	cmd := &cobra.Command{
		Use:   "usage",
		Short: "Show what the account stored over time (hourly up to 7 days, then the highest of each day)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			res, err := c.Do(cmd.Context(), api.Request{Method: http.MethodGet, Path: "/storage/usage", Query: url.Values{"range": {rng}}})
			if err != nil {
				return err
			}
			if a.format() != output.Table {
				return a.printer().Raw(res.Body, nil)
			}
			var u struct {
				Points json.RawMessage `json:"points"`
			}
			if err := json.Unmarshal(res.Body, &u); err != nil {
				return a.printer().Raw(res.Body, nil)
			}
			return a.printer().Raw(u.Points, usageCols)
		},
	}
	cmd.Flags().StringVar(&rng, "range", "7d", "24h, 7d, 30d or 90d")
	return cmd
}

var sizeRe = regexp.MustCompile(`^(?i)\s*([0-9]+)\s*(b|k|kb|kib|m|mb|mib|g|gb|gib|t|tb|tib)?\s*$`)

// parseSize reads a size; GB and GiB are both 2^30 bytes, as the console counts.
func parseSize(s string) (int64, error) {
	m := sizeRe.FindStringSubmatch(s)
	if m == nil {
		return 0, fail(exitcode.Usage, "usage_error", "%q is not a size such as 50GiB, 1TiB or a number of bytes", output.Clean(s))
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, fail(exitcode.Usage, "usage_error", "%q is too big", output.Clean(s))
	}
	shift := map[string]uint{"": 0, "b": 0, "k": 10, "kb": 10, "kib": 10, "m": 20, "mb": 20, "mib": 20, "g": 30, "gb": 30, "gib": 30, "t": 40, "tb": 40, "tib": 40}[strings.ToLower(m[2])]
	return n << shift, nil
}

func (a *app) storageCapCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "cap <size>|none",
		Short: "Limit what the account may store, below what it is allowed (none removes the limit)",
		Example: `  xverctl storage cap 50GiB
  xverctl storage cap none`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var capBytes any
			if !strings.EqualFold(args[0], "none") {
				n, err := parseSize(args[0])
				if err != nil {
					return err
				}
				capBytes = n
			}
			c, err := a.api()
			if err != nil {
				return err
			}
			res, err := c.Do(cmd.Context(), api.Request{Method: http.MethodPut, Path: "/storage/cap", Body: map[string]any{"cap_bytes": capBytes}})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
}

func (a *app) bucketCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "bucket",
		Aliases: []string{"buckets"},
		Short:   "Manage buckets",
	}
	cmd.AddCommand(a.bucketListCmd(), a.bucketGetCmd(), a.bucketCreateCmd(), a.bucketPublicCmd(true), a.bucketPublicCmd(false), a.bucketDeleteCmd(), a.bucketCORSCmd())
	return cmd
}

func (a *app) bucketListCmd() *cobra.Command {
	var o listOpts
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List the buckets",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			return a.list(cmd.Context(), c, "/storage/buckets", nil, &o, bucketCols)
		},
	}
	o.bind(cmd)
	return cmd
}

func (a *app) bucketGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <bucket>",
		Short: "Show a bucket",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			return a.get(cmd.Context(), c, "/storage/buckets/"+seg(args[0]))
		},
	}
}

func (a *app) bucketCreateCmd() *cobra.Command {
	var (
		public bool
		o      writeOpts
	)
	cmd := &cobra.Command{
		Use:   "create <bucket>",
		Short: "Create a bucket (private unless --public)",
		Long: `Create a bucket. Names are shared by every account: 3-63 lower-case letters, digits and '-', starting and
ending with a letter or a digit, no dots, not starting with xver- or xn--.`,
		Example: `  xverctl storage bucket create my-backups
  xverctl storage bucket create my-site --public`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			key, err := o.key()
			if err != nil {
				return err
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodPost, Path: "/storage/buckets", Body: map[string]any{"name": args[0]}, IdempotencyKey: key})
			if err != nil {
				return err
			}
			if public {
				if res, err = c.Do(ctx, api.Request{Method: http.MethodPatch, Path: "/storage/buckets/" + seg(args[0]), Body: map[string]any{"public": true}}); err != nil {
					return err
				}
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
	cmd.Flags().BoolVar(&public, "public", false, "let anyone read its objects (not list them) at its public URL")
	o.bind(cmd, false)
	return cmd
}

func (a *app) bucketPublicCmd(public bool) *cobra.Command {
	use, short := "public <bucket>", "Let anyone read the objects of a bucket (not list them) at its public URL"
	if !public {
		use, short = "private <bucket>", "Make a bucket private again"
	}
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			res, err := c.Do(cmd.Context(), api.Request{Method: http.MethodPatch, Path: "/storage/buckets/" + seg(args[0]), Body: map[string]any{"public": public}})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
}

func (a *app) bucketDeleteCmd() *cobra.Command {
	var (
		g     guardOpts
		force bool
	)
	cmd := &cobra.Command{
		Use:   "delete <bucket>",
		Short: "Delete a bucket (it must be empty, unless --force deletes every object in it too)",
		Long: `Delete a bucket. It must be empty; with --force every object in it is deleted with it, for good.
The token needs storage:delete.`,
		Example: `  xverctl storage bucket delete old-logs
  xverctl storage bucket delete old-logs --force --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.precheck(&g); err != nil {
				return err
			}
			c, err := a.api()
			if err != nil {
				return err
			}
			path := "/storage/buckets/" + seg(args[0])
			action := "DELETE"
			var q url.Values
			if force {
				action, q = "DELETE, with every object in it,", url.Values{"force": {"true"}}
			}
			if err := a.runGuarded(cmd.Context(), c, guarded{kind: "bucket", resource: path, method: http.MethodDelete, path: path, query: q, typed: true, action: action}, &g); err != nil {
				return err
			}
			if a.format() == output.Table {
				a.note("Deleted bucket %s.", output.Clean(args[0]))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "delete every object in the bucket too, for good")
	g.bind(cmd, false, false)
	return cmd
}

func (a *app) bucketCORSCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "cors", Short: "Show or set the CORS rules of a bucket (for browsers on other sites)"}
	get := &cobra.Command{
		Use:   "get <bucket>",
		Short: "Show the CORS rules of a bucket",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			return a.get(cmd.Context(), c, "/storage/buckets/"+seg(args[0])+"/cors")
		},
	}
	var (
		file             string
		origins, methods []string
		headers, expose  []string
		maxAge           int
	)
	set := &cobra.Command{
		Use:   "set <bucket> (--file <rules.json> | --origin <origin> --method <method> ...)",
		Short: "Replace the CORS rules of a bucket",
		Long: `Replace the CORS rules of a bucket: the same rules S3 PutBucketCors sets. Give one rule with flags, or
every rule in a JSON file: {"rules": [{"allowed_origins": [...], "allowed_methods": [...],
"allowed_headers": [...], "expose_headers": [...], "max_age_seconds": 3600}]} ('-' reads standard input).`,
		Example: `  xverctl storage bucket cors set my-site --origin https://example.com --method GET --method PUT --header '*'
  xverctl storage bucket cors set my-site --file cors.json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var body any
			switch {
			case file != "" && len(origins) > 0:
				return fail(exitcode.Usage, "usage_error", "give --file or the flags of one rule, not both")
			case file != "":
				raw, err := a.readFileArg(file)
				if err != nil {
					return err
				}
				var doc any
				if err := json.Unmarshal(raw, &doc); err != nil {
					return fail(exitcode.Usage, "usage_error", "%s is not JSON: %v", file, err)
				}
				if list, ok := doc.([]any); ok {
					doc = map[string]any{"rules": list}
				}
				body = doc
			case len(origins) > 0 && len(methods) > 0:
				rule := map[string]any{"allowed_origins": origins, "allowed_methods": methods}
				if len(headers) > 0 {
					rule["allowed_headers"] = headers
				}
				if len(expose) > 0 {
					rule["expose_headers"] = expose
				}
				if maxAge > 0 {
					rule["max_age_seconds"] = maxAge
				}
				body = map[string]any{"rules": []any{rule}}
			default:
				return fail(exitcode.Usage, "usage_error", "give --file, or at least one --origin and one --method")
			}
			return a.putCORS(cmd.Context(), args[0], body)
		},
	}
	set.Flags().StringVar(&file, "file", "", "JSON file with every rule ('-' reads standard input)")
	set.Flags().StringSliceVar(&origins, "origin", nil, "allowed origin: https://example.com, https://*.example.com or * (repeatable)")
	set.Flags().StringSliceVar(&methods, "method", nil, "allowed method: GET, PUT, POST, DELETE or HEAD (repeatable)")
	set.Flags().StringSliceVar(&headers, "header", nil, "allowed request header, or * (repeatable)")
	set.Flags().StringSliceVar(&expose, "expose-header", nil, "response header the browser may read, such as ETag (repeatable)")
	set.Flags().IntVar(&maxAge, "max-age", 0, "seconds a browser may cache the answer to a preflight (at most 86400)")
	clear := &cobra.Command{
		Use:   "clear <bucket>",
		Short: "Remove every CORS rule of a bucket",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.putCORS(cmd.Context(), args[0], map[string]any{"rules": []any{}})
		},
	}
	cmd.AddCommand(get, set, clear)
	return cmd
}

func (a *app) putCORS(ctx context.Context, bucket string, body any) error {
	c, err := a.api()
	if err != nil {
		return err
	}
	res, err := c.Do(ctx, api.Request{Method: http.MethodPut, Path: "/storage/buckets/" + seg(bucket) + "/cors", Body: body})
	if err != nil {
		return err
	}
	return a.printer().Raw(res.Body, nil)
}

func (a *app) storageKeyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "key",
		Aliases: []string{"keys", "access-key"},
		Short:   "Write the S3 configuration of a token; list and delete legacy access keys",
		Long: `S3 credentials come with API tokens: a token with a storage permission is also an S3 key
('xverctl token create --storage read|write'). 'storage key config' writes the configuration of an S3
client from a token. list, get and delete are for the legacy access keys made before 2026-11-30, which
keep working until they are deleted.`,
	}
	cmd.AddCommand(a.storageKeyListCmd(), a.storageKeyGetCmd(), a.storageKeyCreateCmd(), a.storageKeyDeleteCmd(), a.storageKeyConfigCmd())
	return cmd
}

func (a *app) storageKeyListCmd() *cobra.Command {
	var o listOpts
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List the legacy access keys, made before 2026-11-30 (never their secrets)",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			return a.list(cmd.Context(), c, "/storage/keys", nil, &o, storageKeyCols)
		},
	}
	o.bind(cmd)
	return cmd
}

func (a *app) storageKeyGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <access-key-id>",
		Short: "Show a legacy access key, made before 2026-11-30 (never its secret)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			return a.get(cmd.Context(), c, "/storage/keys/"+seg(args[0]))
		},
	}
}

// s3Config is what a configuration of an S3 client is made of.
type s3Config struct {
	AccessKeyID, Secret, Endpoint, Region, Name, Label string
}

var configFormats = []string{"aws", "rclone", "env"}

// render writes the configuration of one client.
func (k s3Config) render(format string) (string, error) {
	switch format {
	case "aws":
		return fmt.Sprintf(`# AWS CLI profile for the XVer Object Storage key %[1]s%[6]s.
# Save it as a file, then: AWS_CONFIG_FILE=<file> aws --profile %[5]s s3 ls
# aws-cli older than 2.13 ignores endpoint_url: add --endpoint-url %[3]s --region %[4]s to each command.
# In ~/.aws/credentials the same key is [%[5]s] with aws_access_key_id and aws_secret_access_key.
[profile %[5]s]
region = %[4]s
endpoint_url = %[3]s
aws_access_key_id = %[1]s
aws_secret_access_key = %[2]s
s3 =
  addressing_style = path
`, k.AccessKeyID, k.Secret, k.Endpoint, k.Region, k.Name, k.Label), nil
	case "rclone":
		return fmt.Sprintf(`# rclone remote for the XVer Object Storage key %[1]s%[6]s.
# Add it to rclone.conf (rclone config file), then: rclone lsd %[5]s:
[%[5]s]
type = s3
provider = Other
access_key_id = %[1]s
secret_access_key = %[2]s
endpoint = %[3]s
region = %[4]s
force_path_style = true
no_check_bucket = true
`, k.AccessKeyID, k.Secret, k.Endpoint, k.Region, k.Name, k.Label), nil
	case "env":
		return fmt.Sprintf(`# Environment of S3 clients for the XVer Object Storage key %[1]s%[5]s.
export AWS_ACCESS_KEY_ID=%[1]s
export AWS_SECRET_ACCESS_KEY=%[2]s
export AWS_ENDPOINT_URL=%[3]s
export AWS_REGION=%[4]s
export AWS_DEFAULT_REGION=%[4]s
`, k.AccessKeyID, k.Secret, k.Endpoint, k.Region, k.Label), nil
	}
	return "", fail(exitcode.Usage, "usage_error", "--format must be one of %s", strings.Join(configFormats, ", "))
}

var profileNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

func (a *app) storageKeyCreateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:    "create",
		Short:  "Moved: S3 keys come with API tokens (xverctl token create --storage write)",
		Hidden: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return fail(exitcode.Usage, "storage_keys_moved",
				"S3 access keys now come with API tokens: xverctl token create --name <name> --storage write [--bucket <bucket>]..., then xverctl storage key config --token-stdin --format rclone|aws|env")
		},
	}
	// The flags of the old command are still read, so that it fails with where to go, not with an unknown flag.
	f := cmd.Flags()
	f.String("name", "", "")
	f.String("permission", "", "")
	f.StringSlice("bucket", nil, "")
	f.Bool("all-buckets", false, "")
	f.String("format", "", "")
	f.String("profile-name", "", "")
	f.String("idempotency-key", "", "")
	return cmd
}

func (a *app) storageKeyDeleteCmd() *cobra.Command {
	var g guardOpts
	cmd := &cobra.Command{
		Use:   "delete <access-key-id>",
		Short: "Delete a legacy access key, made before 2026-11-30; whatever uses it stops working at once",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.precheck(&g); err != nil {
				return err
			}
			c, err := a.api()
			if err != nil {
				return err
			}
			path := "/storage/keys/" + seg(args[0])
			if err := a.runGuarded(cmd.Context(), c, guarded{kind: "access key", resource: path, method: http.MethodDelete, path: path, typed: true, action: "DELETE"}, &g); err != nil {
				return err
			}
			if a.format() == output.Table {
				a.note("Deleted access key %s.", output.Clean(args[0]))
			}
			return nil
		},
	}
	g.bind(cmd, false, false)
	return cmd
}

func (a *app) storageKeyConfigCmd() *cobra.Command {
	var (
		format, profile string
		tokenStdin      bool
		secretFile      string
		secretStdin     bool
	)
	cmd := &cobra.Command{
		Use:   "config --format aws|rclone|env [--token-stdin] [--secret-file <file> | --secret-stdin]",
		Short: "Print a ready aws-cli, rclone or environment configuration for the S3 key of a token",
		Long: `Print the configuration of an S3 client for the S3 key of a token: the endpoint, the region,
path-style addressing, the Access Key ID and the Secret Access Key. It uses the token of the profile,
or with --token-stdin a token read from standard input (such as one 'xverctl token create' made).

The Access Key ID comes from the API. For a token made on or after 2026-11-30 the secret is worked out
from the token on this computer and is never sent or asked for. The token needs a storage permission:
make one with 'xverctl token create --name <name> --storage write [--bucket <bucket>]...'.

A token made before 2026-11-30 gets an S3 key when Object Storage is turned on for it in the console.
The secret of that key is random: it was shown once, in the console, and cannot be worked out from the
token ('xverctl token show' says so). Give it with --secret-file or --secret-stdin, or paste it when
asked in a terminal; without it nothing is written. Or make a new token, whose secret xverctl can work
out. --secret-file and --secret-stdin are refused for a key whose secret comes from the token.

Legacy access keys made before 2026-11-30 ('storage key list') have their own secret, shown once when
they were made; xverctl cannot write a configuration for them.`,
		Example: `  (umask 077; xverctl storage key config --format rclone > xver-rclone.conf)
  rclone --config xver-rclone.conf copy ./backups xver:my-backups/
  jq -r .token backup-token.json | xverctl storage key config --token-stdin --format aws > xver-aws.conf
  AWS_CONFIG_FILE=xver-aws.conf aws --profile xver s3 cp ./backup.tar.gz s3://my-backups/
  # a token made before 2026-11-30, with the secret the console showed kept in a file:
  (umask 077; xverctl storage key config --format rclone --secret-file s3-secret.txt > xver-rclone.conf)`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := (s3Config{}).render(format); err != nil {
				return err
			}
			if !profileNameRe.MatchString(profile) {
				return fail(exitcode.Usage, "usage_error", "--profile-name must be 1-64 letters, digits, '_', '.' or '-'")
			}
			if secretFile != "" && secretStdin {
				return fail(exitcode.Usage, "usage_error", "give the secret with --secret-file or with --secret-stdin, not both")
			}
			if secretStdin && tokenStdin {
				return fail(exitcode.Usage, "usage_error", "the token and the secret cannot both come from standard input: give the secret with --secret-file <file>")
			}
			var (
				c     *api.Client
				token string
				err   error
			)
			if tokenStdin {
				if token, err = a.readToken(); err != nil {
					return err
				}
				if c, err = a.newClient(token); err != nil {
					return err
				}
			} else {
				if c, err = a.api(); err != nil {
					return err
				}
				if token, _, err = a.tokenSource(); err != nil {
					return err
				}
			}
			ctx := cmd.Context()
			var t tokenDetail
			if err := getJSON(ctx, c, "/token", nil, &t); err != nil {
				return err
			}
			if t.S3 == nil || t.S3.Access == "none" || t.S3.AccessKeyID == "" {
				if t.S3 == nil && slices.ContainsFunc(t.Scopes, func(s string) bool { return strings.HasPrefix(s, "storage:") }) {
					return fail(exitcode.Forbidden, "no_s3_key", "token %q was made before tokens had S3 keys (2026-11-30) and has none yet: turn Object Storage on for it in the console, which shows its secret once (then give it here with --secret-file), or make a new token with 'xverctl token create --name <name> --storage write [--bucket <bucket>]...'", output.Clean(t.Name))
				}
				return fail(exitcode.Forbidden, "no_s3_key", "token %q has no storage permission, so it has no S3 key: make one with 'xverctl token create --name <name> --storage write [--bucket <bucket>]...'", output.Clean(t.Name))
			}
			if len(args) == 1 {
				if args[0] != t.S3.AccessKeyID {
					return fail(exitcode.Usage, "usage_error", "%s is not the S3 key of token %q (%s). 'storage key config' takes no access key ID any more: it writes the S3 key of the token in use, or of a token given with --token-stdin. The secret of a legacy key (made before 2026-11-30) cannot be shown again; make a token instead: xverctl token create --name <name> --storage write",
						output.Clean(args[0]), output.Clean(t.Name), t.S3.AccessKeyID)
				}
				a.note("The access key ID argument is no longer needed: 'storage key config' writes the S3 key of the token.")
			}
			var secret string
			if t.S3.secretFromToken() {
				if secretFile != "" || secretStdin {
					return fail(exitcode.Usage, "usage_error", "the secret of S3 key %s is worked out from token %q, so --secret-file and --secret-stdin are not needed: leave them out", t.S3.AccessKeyID, output.Clean(t.Name))
				}
				secret = s3Secret(token)
			} else if secret, err = a.givenS3Secret(&t, secretFile, secretStdin); err != nil {
				return err
			}
			if !t.S3.Active {
				a.note("The S3 key %s does not work right now: Object Storage may not be enabled yet (xverctl storage show).", t.S3.AccessKeyID)
			}
			endpoint, region := t.S3.Endpoint, t.S3.Region
			if endpoint == "" || region == "" {
				var st struct {
					Endpoint string `json:"endpoint"`
					Region   string `json:"region"`
				}
				if err := getJSON(ctx, c, "/storage", nil, &st); err != nil {
					return err
				}
				endpoint, region = st.Endpoint, st.Region
			}
			text, err := s3Config{AccessKeyID: t.S3.AccessKeyID, Secret: secret, Endpoint: endpoint, Region: region, Name: profile,
				Label: " (token " + output.Clean(t.Name) + ")"}.render(format)
			if err != nil {
				return err
			}
			_, err = io.WriteString(a.Out, text)
			return err
		},
	}
	f := cmd.Flags()
	f.StringVar(&format, "format", "", "aws, rclone or env (required)")
	f.StringVar(&profile, "profile-name", "xver", "name of the aws profile or rclone remote")
	f.BoolVar(&tokenStdin, "token-stdin", false, "read the token from standard input instead of using the profile's")
	f.StringVar(&secretFile, "secret-file", "", "read the Secret Access Key from this file: only for a token made before 2026-11-30, whose secret the console showed once")
	f.BoolVar(&secretStdin, "secret-stdin", false, "read the Secret Access Key from standard input: only for a token made before 2026-11-30, whose secret the console showed once")
	_ = cmd.MarkFlagRequired("format")
	_ = cmd.RegisterFlagCompletionFunc("format", cobra.FixedCompletions(configFormats, cobra.ShellCompDirectiveNoFileComp))
	return cmd
}

// s3SecretRe is the form of a Secret Access Key of XVer: 40 hex characters.
var s3SecretRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

// givenS3Secret is the Secret Access Key of the S3 key of t, which cannot be worked out from the token: read
// from file, from standard input, or asked for in a terminal. Without one it fails, saying where the secret is.
func (a *app) givenS3Secret(t *tokenDetail, file string, stdin bool) (string, error) {
	var raw string
	switch {
	case file != "":
		fh, err := os.Open(file)
		if err != nil {
			return "", fail(exitcode.Usage, "usage_error", "--secret-file: %v", err)
		}
		data, err := io.ReadAll(io.LimitReader(fh, 4096))
		fh.Close()
		if err != nil {
			return "", fail(exitcode.Usage, "usage_error", "--secret-file: %v", err)
		}
		raw = string(data)
	case stdin && !a.InTTY:
		data, err := io.ReadAll(io.LimitReader(a.In, 4096))
		if err != nil {
			return "", err
		}
		raw = string(data)
	case a.InTTY && a.ReadSecret != nil:
		fmt.Fprintf(a.Err, "The secret of S3 key %s was shown once, in the console, when Object Storage was turned on for token %q.\nPaste the Secret Access Key: ", t.S3.AccessKeyID, output.Clean(t.Name))
		s, err := a.ReadSecret()
		if err != nil {
			return "", err
		}
		raw = s
	default:
		return "", fail(exitcode.Usage, "s3_secret_needed",
			"xverctl cannot work out the secret of S3 key %s from token %q: the token was made before 2026-11-30, and the secret was shown once, in the console, when Object Storage was turned on for it. Give it with --secret-file <file> or --secret-stdin, or make a new token, whose secret xverctl can work out: xverctl token create --name <name> --storage write [--bucket <bucket>]...",
			t.S3.AccessKeyID, output.Clean(t.Name))
	}
	secret := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case secret == "":
		return "", fail(exitcode.Usage, "s3_secret_needed", "no Secret Access Key given for S3 key %s", t.S3.AccessKeyID)
	case strings.HasPrefix(secret, api.TokenPrefix):
		return "", fail(exitcode.Usage, "usage_error", "this is a token, not the Secret Access Key of S3 key %s: the secret is 40 characters, 0-9 and a-f", t.S3.AccessKeyID)
	case !s3SecretRe.MatchString(secret):
		return "", fail(exitcode.Usage, "usage_error", "this is not a Secret Access Key of XVer: it is 40 characters, 0-9 and a-f; copy it whole")
	}
	return secret, nil
}
