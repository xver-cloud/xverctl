package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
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
		Short:   "Object Storage (S3): buckets, access keys and usage",
		Long: `Object Storage keeps files in buckets behind an S3 endpoint (https://bkk1.xverstorage.com, region bkk1,
path-style). It belongs to the account, not to a project. The first 10 GB are free, then 0.5 THB per
GB-month, billed by the hour; there is no fee for data out or for requests. Speed: 200 Mbit/s with
identity verification level 1, 500 Mbit/s with level 2.

Make buckets with xverctl; upload and download with any S3 client (aws-cli, rclone, SDKs) and an access
key. 'xverctl storage key create --format' and 'xverctl storage key config' print a ready configuration
(the rclone one sets no_check_bucket, because a key cannot create buckets). A public bucket is read at
https://<bucket>.bkk1.xverstorage.com/<object>.

Object Storage is in beta: an account that is not in it gets storage_not_available (exit code 3).
The token needs storage:read to look, storage:manage to enable it, make buckets and keys, and
storage:delete to delete a bucket or a key.`,
		Example: `  xverctl storage show -o json
  xverctl storage enable
  xverctl storage bucket create my-backups
  (umask 077; xverctl storage key create --name backup --bucket my-backups --format rclone > xver-rclone.conf)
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
		Short:   "Manage the access keys of S3 clients",
	}
	cmd.AddCommand(a.storageKeyListCmd(), a.storageKeyGetCmd(), a.storageKeyCreateCmd(), a.storageKeyDeleteCmd(), a.storageKeyConfigCmd())
	return cmd
}

func (a *app) storageKeyListCmd() *cobra.Command {
	var o listOpts
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List the access keys (never their secrets)",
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
		Short: "Show an access key (never its secret)",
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
export AWS_DEFAULT_REGION=%[4]s
export AWS_ENDPOINT_URL=%[3]s
`, k.AccessKeyID, k.Secret, k.Endpoint, k.Region, k.Label), nil
	}
	return "", fail(exitcode.Usage, "usage_error", "--format must be one of %s", strings.Join(configFormats, ", "))
}

var profileNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

func (a *app) storageKeyCreateCmd() *cobra.Command {
	var (
		o                                 writeOpts
		name, permission, format, profile string
		buckets                           []string
		allBuckets                        bool
	)
	cmd := &cobra.Command{
		Use:   "create --name <name> (--bucket <bucket>... | --all-buckets)",
		Short: "Create an access key; its secret is shown this once",
		Long: `Create an access key for S3 clients. The secret is in this answer only and cannot be shown again: keep it,
or ask for a ready configuration with --format aws, rclone or env. A key cannot create, delete or make
public a bucket.`,
		Example: `  xverctl storage key create --name backup --bucket my-backups --format rclone >> ~/.config/rclone/rclone.conf
  xverctl storage key create --name ci --permission read_only --all-buckets -o json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if format != "" {
				if _, err := (s3Config{}).render(format); err != nil {
					return err
				}
			}
			if !profileNameRe.MatchString(profile) {
				return fail(exitcode.Usage, "usage_error", "--profile-name must be 1-64 letters, digits, '_', '.' or '-'")
			}
			if !allBuckets && len(buckets) == 0 {
				return fail(exitcode.Usage, "usage_error", "name the buckets with --bucket, or give --all-buckets")
			}
			body := map[string]any{"name": name, "permission": permission}
			if allBuckets {
				body["all_buckets"] = true
			} else {
				body["buckets"] = buckets
			}
			c, err := a.api()
			if err != nil {
				return err
			}
			key, err := o.key()
			if err != nil {
				return err
			}
			res, err := c.Do(cmd.Context(), api.Request{Method: http.MethodPost, Path: "/storage/keys", Body: body, IdempotencyKey: key})
			if err != nil {
				return err
			}
			if format == "" {
				if a.format() == output.Table {
					a.note("The secret is shown only now; it cannot be read again.")
				}
				return a.printer().Raw(res.Body, nil)
			}
			var k struct {
				AccessKeyID string `json:"access_key_id"`
				Secret      string `json:"secret_access_key"`
				Name        string `json:"name"`
				Endpoint    string `json:"endpoint"`
				Region      string `json:"region"`
			}
			if err := json.Unmarshal(res.Body, &k); err != nil || k.Secret == "" {
				return fmt.Errorf("the API answered without a secret: %s", output.Clean(string(res.Body)))
			}
			text, err := s3Config{AccessKeyID: k.AccessKeyID, Secret: k.Secret, Endpoint: k.Endpoint, Region: k.Region, Name: profile,
				Label: " (" + output.Clean(k.Name) + ")"}.render(format)
			if err != nil {
				return err
			}
			a.note("The secret is in this configuration only; it cannot be read again.")
			_, err = io.WriteString(a.Out, text)
			return err
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "name of the key, up to 64 characters (required)")
	f.StringVar(&permission, "permission", "read_write", "read_write or read_only")
	f.StringSliceVar(&buckets, "bucket", nil, "bucket the key may use (repeatable)")
	f.BoolVar(&allBuckets, "all-buckets", false, "every bucket of the account, also those made later")
	f.StringVar(&format, "format", "", "print a ready configuration instead: aws, rclone or env")
	f.StringVar(&profile, "profile-name", "xver", "name of the aws profile or rclone remote in --format")
	o.bind(cmd, false)
	_ = cmd.MarkFlagRequired("name")
	cmd.MarkFlagsMutuallyExclusive("bucket", "all-buckets")
	_ = cmd.RegisterFlagCompletionFunc("format", cobra.FixedCompletions(configFormats, cobra.ShellCompDirectiveNoFileComp))
	return cmd
}

func (a *app) storageKeyDeleteCmd() *cobra.Command {
	var g guardOpts
	cmd := &cobra.Command{
		Use:   "delete <access-key-id>",
		Short: "Delete an access key; whatever uses it stops working at once",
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
		format, profile, secretFile string
		secretStdin                 bool
	)
	cmd := &cobra.Command{
		Use:   "config <access-key-id> --format aws|rclone|env",
		Short: "Print a ready aws-cli, rclone or environment configuration for an access key",
		Long: `Print the configuration of an S3 client for an access key: the endpoint, the region, path-style
addressing and the key. The API never shows a secret again after the key was created: give it with
--secret-file or --secret-stdin to have it in the configuration, otherwise a placeholder stands there.`,
		Example: `  xverctl storage key config XVK1234 --format aws --secret-file ./secret > xver-aws.conf
  AWS_CONFIG_FILE=xver-aws.conf aws --profile xver s3 cp ./backup.tar.gz s3://my-backups/
  xverctl storage key config XVK1234 --format rclone --secret-stdin < ./secret >> ~/.config/rclone/rclone.conf`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := (s3Config{}).render(format); err != nil {
				return err
			}
			if !profileNameRe.MatchString(profile) {
				return fail(exitcode.Usage, "usage_error", "--profile-name must be 1-64 letters, digits, '_', '.' or '-'")
			}
			if secretFile != "" && secretStdin {
				return fail(exitcode.Usage, "usage_error", "give --secret-file or --secret-stdin, not both")
			}
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			var k struct {
				AccessKeyID string `json:"access_key_id"`
				Name        string `json:"name"`
			}
			if err := getJSON(ctx, c, "/storage/keys/"+seg(args[0]), nil, &k); err != nil {
				return err
			}
			var st struct {
				Endpoint string `json:"endpoint"`
				Region   string `json:"region"`
			}
			if err := getJSON(ctx, c, "/storage", nil, &st); err != nil {
				return err
			}
			secret := "<secret shown when the key was created>"
			switch {
			case secretFile != "" || secretStdin:
				path := secretFile
				if secretStdin {
					path = "-"
				}
				raw, err := a.readFileArg(path)
				if err != nil {
					return err
				}
				secret = strings.TrimSpace(strings.SplitN(string(raw), "\n", 2)[0])
				if secret == "" {
					return fail(exitcode.Usage, "usage_error", "the secret is empty")
				}
			default:
				a.note("No secret given: put the secret of %s where the placeholder is, or give --secret-file.", k.AccessKeyID)
			}
			text, err := s3Config{AccessKeyID: k.AccessKeyID, Secret: secret, Endpoint: st.Endpoint, Region: st.Region, Name: profile,
				Label: " (" + output.Clean(k.Name) + ")"}.render(format)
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
	f.StringVar(&secretFile, "secret-file", "", "file whose first line is the secret ('-' reads standard input)")
	f.BoolVar(&secretStdin, "secret-stdin", false, "read the secret from standard input")
	_ = cmd.MarkFlagRequired("format")
	_ = cmd.RegisterFlagCompletionFunc("format", cobra.FixedCompletions(configFormats, cobra.ShellCompDirectiveNoFileComp))
	return cmd
}
