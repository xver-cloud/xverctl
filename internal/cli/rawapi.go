package cli

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/xver-cloud/xverctl/internal/api"
	"github.com/xver-cloud/xverctl/internal/exitcode"
)

func (a *app) apiCmd() *cobra.Command {
	var (
		fields, typed []string
		input         string
		yes           bool
		w             writeOpts
	)
	cmd := &cobra.Command{
		Use:   "api <METHOD> <path>",
		Short: "Call any endpoint of the API",
		Long: `Call an endpoint of XVer API /v2 with the token of the profile and print the answer.

The path is under the API address, such as /servers; a full URL is refused. -f adds a string field,
-F a typed one (number, true, false, null or JSON). For GET and DELETE fields go into the query; for
other methods they make the JSON body. DELETE and .../restore ask for confirmation like the other
commands that delete data. POST and DELETE get an Idempotency-Key.`,
		Example: `  xverctl api GET /servers -f limit=5
  xverctl api POST /servers --input server.json -f dry_run=true
  xverctl api DELETE /servers/9a3b2c1d-4e5f-4a6b-8c7d-9e0f1a2b3c4d --yes`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			method := strings.ToUpper(args[0])
			switch method {
			case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			default:
				return fail(exitcode.Usage, "usage_error", "unknown method %q (use GET, POST, PUT, PATCH or DELETE)", args[0])
			}
			path := args[1]
			if err := api.CheckPath(path); err != nil {
				return &exitError{code: exitcode.Usage, problemCode: "usage_error", err: err}
			}
			values := map[string]any{}
			order := []string{}
			for _, f := range fields {
				k, v, ok := strings.Cut(f, "=")
				if !ok || k == "" {
					return fail(exitcode.Usage, "usage_error", "-f takes key=value, not %q", f)
				}
				values[k], order = v, append(order, k)
			}
			for _, f := range typed {
				k, v, ok := strings.Cut(f, "=")
				if !ok || k == "" {
					return fail(exitcode.Usage, "usage_error", "-F takes key=value, not %q", f)
				}
				values[k], order = typedValue(v), append(order, k)
			}
			req := api.Request{Method: method, Path: path}
			inQuery := method == http.MethodGet || method == http.MethodDelete
			if inQuery {
				q := url.Values{}
				for _, k := range order {
					q.Add(k, queryValue(values[k]))
				}
				req.Query = q
			} else if len(values) > 0 && input == "" {
				req.Body = values
			}
			if input != "" {
				if inQuery {
					return fail(exitcode.Usage, "usage_error", "--input is for methods that take a body")
				}
				data, err := a.readFileArg(input)
				if err != nil {
					return err
				}
				if !json.Valid(data) {
					return fail(exitcode.Usage, "usage_error", "%s is not valid JSON", input)
				}
				req.RawBody, req.ContentType = data, "application/json"
				// Fields given with --input go into the query, such as dry_run=true.
				q := url.Values{}
				for _, k := range order {
					q.Add(k, queryValue(values[k]))
				}
				req.Query = q
			}
			isDryRun := req.Query.Get("dry_run") == "true"
			destructive := method == http.MethodDelete || (method == http.MethodPost && strings.HasSuffix(strings.TrimRight(path, "/"), "/restore"))
			if destructive && !isDryRun {
				if err := a.requireConfirmable(yes); err != nil {
					return err
				}
			}
			c, err := a.api()
			if err != nil {
				return err
			}
			if destructive && !isDryRun && !yes {
				a.note("You are about to send %s %s, which deletes or overwrites data.", method, path)
				if err := a.askYesNo("Continue?"); err != nil {
					return err
				}
			}
			if method == http.MethodPost || method == http.MethodDelete {
				key, err := w.key()
				if err != nil {
					return err
				}
				if isDryRun && w.idempotencyKey == "" {
					key = api.NewIdempotencyKey()
				}
				req.IdempotencyKey = key
			}
			res, err := c.Do(cmd.Context(), req)
			if err != nil {
				return err
			}
			if len(res.Body) == 0 {
				return nil
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
	f := cmd.Flags()
	f.StringArrayVarP(&fields, "field", "f", nil, "string field key=value (repeatable)")
	f.StringArrayVarP(&typed, "typed-field", "F", nil, "typed field key=value: number, true, false, null or JSON (repeatable)")
	f.StringVar(&input, "input", "", "JSON file to send as the body ('-' reads standard input)")
	f.BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	w.bind(cmd, false)
	return cmd
}

func typedValue(v string) any {
	switch v {
	case "true":
		return true
	case "false":
		return false
	case "null":
		return nil
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		return n
	}
	if n, err := strconv.ParseFloat(v, 64); err == nil {
		return n
	}
	var raw json.RawMessage
	if json.Unmarshal([]byte(v), &raw) == nil {
		return raw
	}
	return v
}

func queryValue(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return ""
	case json.RawMessage:
		return string(t)
	}
	b, _ := json.Marshal(v)
	return string(b)
}
