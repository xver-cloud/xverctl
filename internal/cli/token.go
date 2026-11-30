package cli

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/xver-cloud/xverctl/internal/api"
	"github.com/xver-cloud/xverctl/internal/exitcode"
	"github.com/xver-cloud/xverctl/internal/output"
)

var tokenCols = output.Cols("ID=id", "NAME=name", "SCOPES=scopes", "S3_KEY=s3.access_key_id", "S3_ACCESS=s3.access", "EXPIRES=expires_at", "LAST_USED=last_used_at")

// s3SecretMessage is what the Secret Access Key of a token is derived from, with the token as the key.
const s3SecretMessage = "xver-s3-secret-v1"

// s3Secret is the Secret Access Key of the S3 key of a token: the first 40 lower-case hex characters
// of HMAC-SHA256(key = token, message = "xver-s3-secret-v1"). The API derives it the same way, so the
// holder of a token can always write its S3 configuration again without the API showing a secret.
func s3Secret(token string) string {
	m := hmac.New(sha256.New, []byte(token))
	m.Write([]byte(s3SecretMessage))
	return hex.EncodeToString(m.Sum(nil))[:40]
}

// tokenS3 is the S3 key of a token, as GET /token, GET /tokens and POST /tokens answer it.
type tokenS3 struct {
	AccessKeyID string  `json:"access_key_id"`
	Secret      string  `json:"secret_access_key"`
	Access      string  `json:"access"`
	Active      bool    `json:"active"`
	Endpoint    string  `json:"endpoint"`
	Region      string  `json:"region"`
	LastUsedAt  *string `json:"last_used_at"`
	// FromToken is s3.secret_from_token: false when the secret is random (a key given to a token made
	// before 2026-11-30), so it cannot be worked out from the token. An API without the field means true.
	FromToken *bool `json:"secret_from_token"`
}

// secretFromToken reports whether the Secret Access Key of the key is s3Secret of its token.
func (k *tokenS3) secretFromToken() bool { return k.FromToken == nil || *k.FromToken }

// tokenDetail is a token with its storage permission.
type tokenDetail struct {
	tokenInfo
	Token             string   `json:"token"`
	StorageAllBuckets *bool    `json:"storage_all_buckets"`
	StorageBuckets    []string `json:"storage_buckets"`
	S3                *tokenS3 `json:"s3"`
}

// storageAccess says what the token may do in Object Storage, in words.
func (t *tokenDetail) storageAccess() string {
	access := ""
	if t.S3 != nil {
		access = t.S3.Access
	}
	if access == "" {
		switch {
		case slices.Contains(t.Scopes, "storage:delete"), slices.Contains(t.Scopes, "storage:manage"):
			access = "read_write"
		case slices.Contains(t.Scopes, "storage:read"):
			access = "read_only"
		default:
			access = "none"
		}
	}
	words := map[string]string{"none": "none", "read_only": "read only", "read_write": "read and write"}[access]
	if words == "" {
		words = output.Clean(access)
	}
	if access == "none" {
		return words
	}
	if t.StorageAllBuckets != nil && !*t.StorageAllBuckets {
		return words + ", buckets: " + output.Clean(strings.Join(t.StorageBuckets, ", "))
	}
	return words + ", every bucket"
}

func (a *app) tokenCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "token",
		Aliases: []string{"tokens"},
		Short:   "Show the token in use and make narrower tokens, with S3 credentials",
		Long: `Show the token in use, and make, list and revoke the tokens it made.

A token with a storage permission is also an S3 key of Object Storage, like an R2 API token: it has an
Access Key ID and a Secret Access Key for https://bkk1.xverstorage.com (region bkk1, path-style).
Revoking or expiring the token stops both. 'xverctl storage key config' writes the S3 configuration of
a token again at any time: the secret is worked out from the token itself. A token made before
2026-11-30 gets an S3 key when Object Storage is turned on for it in the console; that secret is random,
shown there once, and 'storage key config' needs it (--secret-file or --secret-stdin).`,
		Example: `  xverctl token show
  (umask 077; xverctl token create --name backup --storage write --bucket my-backups -o json > backup-token.json)
  xverctl token list
  xverctl token revoke 6f1c...`,
	}
	cmd.AddCommand(a.tokenShowCmd(), a.tokenCreateCmd(), a.tokenListCmd(), a.tokenRevokeCmd())
	return cmd
}

func (a *app) tokenShowCmd() *cobra.Command {
	return &cobra.Command{
		Use: "show", Short: "Show the token in use (never its value), its storage permission and S3 key", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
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
			var t tokenDetail
			if err := json.Unmarshal(res.Body, &t); err != nil {
				return a.printer().Raw(res.Body, nil)
			}
			w := a.Out
			fmt.Fprintf(w, "ID:          %s\n", output.Clean(t.ID))
			fmt.Fprintf(w, "Name:        %s (%s..., %s)\n", output.Clean(t.Name), output.Clean(t.DisplayPrefix), output.Clean(t.Kind))
			fmt.Fprintf(w, "Scopes:      %s\n", output.Clean(strings.Join(t.Scopes, " ")))
			fmt.Fprintf(w, "Projects:    %s\n", output.Clean(strings.Join(t.ProjectIDs, " ")))
			fmt.Fprintf(w, "Expires:     %s\n", output.Clean(t.ExpiresAt))
			fmt.Fprintf(w, "Last used:   %s\n", output.Clean(output.Scalar(strOrNil(t.LastUsedAt))))
			fmt.Fprintf(w, "Storage:     %s\n", t.storageAccess())
			switch {
			case t.S3 == nil:
				fmt.Fprintf(w, "S3 key:      none\n")
			default:
				state := "active"
				if !t.S3.Active {
					state = "not active"
				}
				fmt.Fprintf(w, "S3 key:      %s (%s)\n", output.Clean(t.S3.AccessKeyID), state)
				if t.S3.secretFromToken() {
					fmt.Fprintf(w, "S3 secret:   worked out from the token ('xverctl storage key config' writes it)\n")
				} else {
					fmt.Fprintf(w, "S3 secret:   shown once in the console; 'xverctl storage key config' needs it (--secret-file)\n")
				}
				if t.S3.Endpoint != "" {
					fmt.Fprintf(w, "S3 endpoint: %s (region %s)\n", output.Clean(t.S3.Endpoint), output.Clean(t.S3.Region))
				}
			}
			return nil
		},
	}
}

func strOrNil(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

var tokenExpiryDays = []int{7, 30, 90, 365}

func (a *app) tokenCreateCmd() *cobra.Command {
	var (
		name, storage   string
		buckets, scopes []string
		days            int
	)
	cmd := &cobra.Command{
		Use:   "create --name <name> [--storage read|write] [--bucket <bucket>]... [--scope <scope>]...",
		Short: "Make a narrower token from the token in use; with --storage it is also an S3 key",
		Long: `Make a token from the token in use. It can do no more than the token in use: its scopes, buckets and
projects must be within those of the token in use, and it expires no later. Revoking the token in use
revokes the tokens it made.

--storage read gives the scope storage:read (the S3 key only reads), --storage write gives
storage:manage (the S3 key reads, writes and deletes objects; it cannot create or delete buckets).
--bucket limits the token to some buckets (repeatable); without it the token may use every bucket of
the account, also those made later.

The answer holds the token and, with a storage permission, the S3 Access Key ID and Secret Access Key.
They are shown this once: keep them in a file only you can read, never in a log. 'xverctl storage key
config --token-stdin' writes an S3 configuration from the token again later.`,
		Example: `  (umask 077; xverctl token create --name backup --storage write --bucket my-backups -o json > backup-token.json)
  xverctl token create --name ci --scope servers:read --scope volumes:read --expires-in-days 7
  jq -r .token backup-token.json | xverctl storage key config --token-stdin --format rclone > xver-rclone.conf`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			all := []string{}
			for _, s := range scopes {
				if s = strings.TrimSpace(s); s != "" && !slices.Contains(all, s) {
					all = append(all, s)
				}
			}
			switch storage {
			case "":
			case "read":
				all = append(all, "storage:read")
			case "write":
				all = append(all, "storage:manage")
			default:
				return fail(exitcode.Usage, "usage_error", "--storage must be read or write")
			}
			if len(all) == 0 {
				return fail(exitcode.Usage, "usage_error", "give at least one --scope, or --storage read|write")
			}
			if len(buckets) > 0 && storage == "" && !slices.ContainsFunc(all, func(s string) bool { return strings.HasPrefix(s, "storage:") }) {
				return fail(exitcode.Usage, "usage_error", "--bucket needs --storage read or --storage write")
			}
			if !slices.Contains(tokenExpiryDays, days) {
				return fail(exitcode.Usage, "usage_error", "--expires-in-days must be 7, 30, 90 or 365")
			}
			body := map[string]any{"name": name, "scopes": all, "storage_buckets": nil, "expires_in_days": days}
			if len(buckets) > 0 {
				body["storage_buckets"] = buckets
			}
			c, err := a.api()
			if err != nil {
				return err
			}
			res, err := c.Do(cmd.Context(), api.Request{Method: http.MethodPost, Path: "/tokens", Body: body})
			if err != nil {
				return err
			}
			if a.format() != output.Table {
				return a.printer().Raw(res.Body, nil)
			}
			var t tokenDetail
			if err := json.Unmarshal(res.Body, &t); err != nil || t.Token == "" {
				return fmt.Errorf("the API answered without a token: %s", output.Clean(string(res.Body)))
			}
			w := a.Out
			fmt.Fprintf(w, "Token:             %s\n", t.Token)
			fmt.Fprintf(w, "ID:                %s\n", output.Clean(t.ID))
			fmt.Fprintf(w, "Name:              %s\n", output.Clean(t.Name))
			fmt.Fprintf(w, "Scopes:            %s\n", output.Clean(strings.Join(t.Scopes, " ")))
			fmt.Fprintf(w, "Expires:           %s\n", output.Clean(t.ExpiresAt))
			if t.S3 != nil {
				fmt.Fprintf(w, "\nS3 credentials\n")
				fmt.Fprintf(w, "Access Key ID:     %s\n", output.Clean(t.S3.AccessKeyID))
				fmt.Fprintf(w, "Secret Access Key: %s\n", output.Clean(t.S3.Secret))
				fmt.Fprintf(w, "Endpoint:          %s\n", output.Clean(t.S3.Endpoint))
				fmt.Fprintf(w, "Region:            %s\n", output.Clean(t.S3.Region))
				fmt.Fprintf(w, "Access:            %s\n", t.storageAccess())
				if !t.S3.Active {
					a.note("The S3 key does not work yet: Object Storage is not enabled on the account (xverctl storage enable).")
				}
			}
			a.note("The token and the Secret Access Key are shown only now and cannot be read again: keep them where only you can read them.")
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "name of the token, up to 64 characters (required)")
	f.StringVar(&storage, "storage", "", "Object Storage permission, also of its S3 key: read or write")
	f.StringSliceVar(&buckets, "bucket", nil, "bucket the token may use (repeatable; needs --storage; default every bucket)")
	f.StringSliceVar(&scopes, "scope", nil, "scope, such as servers:read (repeatable; see 'xverctl token show' for the scopes of the token in use)")
	f.IntVar(&days, "expires-in-days", 30, "days until it expires: 7, 30, 90 or 365 (never later than the token in use)")
	_ = cmd.MarkFlagRequired("name")
	_ = cmd.RegisterFlagCompletionFunc("storage", cobra.FixedCompletions([]string{"read", "write"}, cobra.ShellCompDirectiveNoFileComp))
	expiry := make([]string, len(tokenExpiryDays))
	for i, d := range tokenExpiryDays {
		expiry[i] = strconv.Itoa(d)
	}
	_ = cmd.RegisterFlagCompletionFunc("expires-in-days", cobra.FixedCompletions(expiry, cobra.ShellCompDirectiveNoFileComp))
	return cmd
}

func (a *app) tokenListCmd() *cobra.Command {
	var o listOpts
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List the tokens the token in use made that still work (never their values)",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			return a.list(cmd.Context(), c, "/tokens", nil, &o, tokenCols)
		},
	}
	o.bind(cmd)
	return cmd
}

func (a *app) tokenRevokeCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "revoke <token-id>",
		Short: "Revoke a token the token in use made; it and its S3 key stop working at once",
		Long: `Revoke one of the tokens the token in use made, by ID or by name. The token, its S3 key and the
tokens it made stop working at once. To revoke the token in use itself, use 'xverctl auth logout'.`,
		Example: `  xverctl token revoke backup
  xverctl token revoke 6f1c0f9e-... --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.requireConfirmable(yes); err != nil {
				return err
			}
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			id := args[0]
			if !yes || !isUUID(id) {
				doc, err := c.ListAll(ctx, api.Request{Method: http.MethodGet, Path: "/tokens"})
				if err != nil {
					return err
				}
				var l struct {
					Data []tokenInfo `json:"data"`
				}
				if err := json.Unmarshal(doc, &l); err != nil {
					return err
				}
				var match []tokenInfo
				for _, t := range l.Data {
					if t.ID == id {
						match = []tokenInfo{t}
						break
					}
					if t.Name == id {
						match = append(match, t)
					}
				}
				switch len(match) {
				case 0:
					return fail(exitcode.NotFound, "not_found", "no token %q among the tokens this token made ('xverctl token list' shows them)", output.Clean(id))
				case 1:
				default:
					ids := make([]string, len(match))
					for i, t := range match {
						ids[i] = t.ID
					}
					return fail(exitcode.Usage, "ambiguous_name", "%d tokens are named %q; give the ID: %s", len(match), output.Clean(id), strings.Join(ids, ", "))
				}
				t := match[0]
				id = t.ID
				if !yes {
					a.note("You are about to REVOKE token %s (%s, %s...): it, its S3 key and the tokens it made stop working at once.", output.Clean(t.Name), t.ID, output.Clean(t.DisplayPrefix))
					if err := a.askTyped(t.Name); err != nil {
						return err
					}
				}
			}
			if _, err := c.Do(ctx, api.Request{Method: http.MethodDelete, Path: "/tokens/" + seg(id)}); err != nil {
				return err
			}
			if a.format() == output.Table {
				a.note("Revoked token %s.", id)
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}
