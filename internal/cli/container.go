package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/xver-cloud/xverctl/internal/api"
	"github.com/xver-cloud/xverctl/internal/exitcode"
	"github.com/xver-cloud/xverctl/internal/output"
)

var (
	containerCols       = output.Cols("ID=id", "NAME=name", "STATUS=status", "URL=endpoint.url", "IMAGE=source.image", "TAG=source.image_tag", "MIN=scaling.min", "MAX=scaling.max", "CREATED=created_at")
	containerBuildCols  = output.Cols("ID=id", "STATUS=status", "BRANCH=branch", "COMMIT=commit_sha", "TAG=image_tag", "CREATED=created_at")
	containerDomainCols = output.Cols("ID=id", "DOMAIN=domain", "VERIFIED=verified", "TXT_NAME=txt_name", "TXT_VALUE=txt_value", "RECORD=dns_record_type", "TARGET=dns_target")
	containerIDRe       = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Za-hjkmnp-tv-z]{26}$`)
	envNameRe           = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

func (a *app) containerCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "container",
		Aliases: []string{"containers"},
		Short:   "Container Apps: run an image or a GitHub repository at a public URL, scaled by its requests",
		Long: `A container app runs an image (nginx, ghcr.io/org/app:1.2) or a repository of the account's connected
GitHub, built from its Dockerfile, as a service with a public https URL. It scales with its requests,
down to zero when idle unless --min-scale says otherwise, and is billed by the vCPU-seconds, GiB-seconds
and requests it uses; every account has a free allowance each month ('xverctl container features'
shows the prices and whether the project's owner enabled Container Apps).

deploy, update, env set and restart answer at once while the app deploys in the background; --wait polls
until it runs (or fails). Environment variable values are write-only: the API never shows them, so
'env set' replaces the whole set. Logs come from 'xverctl container logs'.

The token needs containers:read to look, containers:manage to deploy, change and restart apps and add a
domain, and containers:delete to delete an app.`,
		Example: `  xverctl container features
  xverctl container deploy web --image nginx --port 80 --wait
  xverctl container get web -o json | jq -r .endpoint.url
  xverctl container update web --max-scale 5 --memory 1024 --wait
  xverctl container env set web --env-file .env --wait
  xverctl container redeploy web --tag 1.27 --wait
  xverctl container logs web --tail 100
  xverctl container delete web --yes`,
	}
	cmd.AddCommand(a.containerFeaturesCmd(), a.containerEnableCmd(), a.containerListCmd(), a.containerGetCmd(), a.containerDeployCmd(), a.containerUpdateCmd(),
		a.containerEnvCmd(), a.containerRedeployCmd(), a.containerRestartCmd(), a.containerLogsCmd(), a.containerSSHCmd(), a.containerBuildsCmd(), a.containerUsageCmd(),
		a.containerDeleteCmd(), a.containerDomainCmd())
	return cmd
}

// resolveContainer turns a container app ID or name into an ID.
func (a *app) resolveContainer(ctx context.Context, c *api.Client, ref string) (string, error) {
	if containerIDRe.MatchString(ref) {
		return strings.ToUpper(ref), nil
	}
	q, err := a.projectQuery(ctx, c)
	if err != nil {
		return "", err
	}
	return resolveByName(ctx, c, "container app", "/containers", q, "name", ref)
}

func (a *app) containerFeaturesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "features",
		Short: "Show whether Container Apps are enabled for the project's owner, and their prices",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			q, err := a.projectQuery(cmd.Context(), c)
			if err != nil {
				return err
			}
			res, err := c.Do(cmd.Context(), api.Request{Method: http.MethodGet, Path: "/containers/features", Query: q})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
}

func (a *app) containerEnableCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "enable",
		Short: "Enable Container Apps for your account (once; the owner of a project enables them for it)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			res, err := c.Do(cmd.Context(), api.Request{Method: http.MethodPost, Path: "/containers/enable"})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
}

func (a *app) containerListCmd() *cobra.Command {
	var (
		o      listOpts
		status string
	)
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List the container apps of a project",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			q, err := a.projectQuery(cmd.Context(), c)
			if err != nil {
				return err
			}
			if status != "" {
				q.Set("status", status)
			}
			return a.list(cmd.Context(), c, "/containers", q, &o, containerCols)
		},
	}
	cmd.Flags().StringVar(&status, "status", "", "only pending, building, deploying, running, failed or stopped")
	o.bind(cmd)
	return cmd
}

// containerArg resolves the app of a command's first argument.
func (a *app) containerArg(ctx context.Context, ref string) (*api.Client, string, error) {
	c, err := a.api()
	if err != nil {
		return nil, "", err
	}
	id, err := a.resolveContainer(ctx, c, ref)
	if err != nil {
		return nil, "", err
	}
	return c, id, nil
}

func (a *app) containerGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <app>",
		Short: "Show a container app: status, URL, scaling, size, image and health (environment names only)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.containerArg(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.get(cmd.Context(), c, "/containers/"+seg(id))
		},
	}
}

// envFlags are the ways a command takes environment variables.
type envFlags struct {
	env  []string
	file string
}

func (e *envFlags) bind(cmd *cobra.Command) {
	cmd.Flags().StringArrayVarP(&e.env, "env", "e", nil, "NAME=value (repeatable); NAME alone takes the value of NAME in this shell")
	cmd.Flags().StringVar(&e.file, "env-file", "", "a file of NAME=value lines ('#' starts a comment)")
}

// vars reads the variables of the flags, the file first.
func (e *envFlags) vars() ([]map[string]string, error) {
	var lines []string
	if e.file != "" {
		f, err := os.Open(e.file)
		if err != nil {
			return nil, fail(exitcode.Usage, "usage_error", "--env-file: %v", err)
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			lines = append(lines, strings.TrimPrefix(line, "export "))
		}
		if err := sc.Err(); err != nil {
			return nil, fail(exitcode.Usage, "usage_error", "--env-file: %v", err)
		}
	}
	lines = append(lines, e.env...)
	out := []map[string]string{}
	at := map[string]int{}
	for _, line := range lines {
		name, value, ok := strings.Cut(line, "=")
		name = strings.TrimSpace(name)
		if !ok {
			value, ok = os.LookupEnv(name)
			if !ok {
				return nil, fail(exitcode.Usage, "usage_error", "%s has no value: write NAME=value, or set %s in this shell", output.Clean(name), output.Clean(name))
			}
		} else if len(value) >= 2 && (value[0] == '"' && value[len(value)-1] == '"' || value[0] == '\'' && value[len(value)-1] == '\'') {
			value = value[1 : len(value)-1]
		}
		if !envNameRe.MatchString(name) {
			return nil, fail(exitcode.Usage, "usage_error", "%q is not a variable name (letters, digits and _, not starting with a digit)", output.Clean(name))
		}
		if i, seen := at[name]; seen { // the last one wins, as in a shell
			out[i]["value"] = value
			continue
		}
		at[name] = len(out)
		out = append(out, map[string]string{"name": name, "value": value})
	}
	return out, nil
}

// containerState is the part of a container app that waiting reads.
type containerState struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Status        string  `json:"status"`
	StatusMessage *string `json:"status_message"`
	Endpoint      *struct {
		URL string `json:"url"`
	} `json:"endpoint"`
	Health *struct {
		Status string  `json:"status"`
		Reason *string `json:"reason"`
	} `json:"health"`
}

// waitContainer polls an app until it runs and is ready, or fails, then prints it.
func (a *app) waitContainer(ctx context.Context, c *api.Client, id string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 15 * time.Minute
	}
	deadline := time.Now().Add(timeout)
	last := ""
	// A change answers before kufer shows the app deploying: give it a moment.
	if err := c.Sleep(ctx, 3*time.Second); err != nil {
		return err
	}
	for {
		res, err := c.Do(ctx, api.Request{Method: http.MethodGet, Path: "/containers/" + seg(id)})
		if err != nil {
			return err
		}
		var s containerState
		if err := json.Unmarshal(res.Body, &s); err != nil {
			return fmt.Errorf("the API answered with something that is not a container app: %w", err)
		}
		state := s.Status
		if s.Health != nil {
			state += " (" + s.Health.Status + ")"
		}
		if state != last {
			a.note("Container app %s: %s", output.Clean(s.Name), state)
			last = state
		}
		switch {
		case s.Status == "running" && s.Endpoint != nil && (s.Health == nil || s.Health.Status == "ready"):
			if a.format() == output.Table {
				a.note("Running at %s", s.Endpoint.URL)
			}
			return a.printer().Raw(res.Body, nil)
		case s.Status == "failed" || s.Status == "stopped":
			_ = a.printer().Raw(res.Body, nil)
			why := ""
			if s.StatusMessage != nil {
				why = ": " + output.Clean(*s.StatusMessage)
			}
			return &exitError{code: exitcode.General, err: fmt.Errorf("container app %s is %s%s. See: xverctl container logs %s", output.Clean(s.Name), s.Status, why, id)}
		}
		if time.Now().Add(3 * time.Second).After(deadline) {
			_ = a.printer().Raw(res.Body, nil)
			return &exitError{code: exitcode.Timeout, err: fmt.Errorf("stopped waiting after %s; the app is still %s. Look again with: xverctl container get %s", timeout, s.Status, id)}
		}
		if err := c.Sleep(ctx, 3*time.Second); err != nil {
			return err
		}
	}
}

// finish prints the answer of a change, or waits for the app when asked.
func (a *app) finishContainer(ctx context.Context, c *api.Client, id string, body []byte, o *writeOpts) error {
	if !o.wait {
		if a.format() == output.Table {
			a.note("Deploying. Follow it with: xverctl container get %s (or add --wait)", id)
		}
		return a.printer().Raw(body, nil)
	}
	return a.waitContainer(ctx, c, id, o.timeout)
}

func bindContainerWait(cmd *cobra.Command, o *writeOpts) {
	cmd.Flags().BoolVar(&o.wait, "wait", false, "wait until the app runs (or fails)")
	cmd.Flags().DurationVar(&o.timeout, "timeout", 15*time.Minute, "how long --wait waits")
}

// sizeFlags are what deploy and update share.
type sizeFlags struct {
	port, cpu, memory, minScale, maxScale, timeout, concurrency int
	command, args                                               []string
}

func (s *sizeFlags) bind(cmd *cobra.Command) {
	cmd.Flags().IntVar(&s.port, "port", 0, "the port the app listens on (8080 when deployed without it)")
	cmd.Flags().IntVar(&s.cpu, "cpu", 0, "millicores: 1000 is one vCPU (1000 when deployed without it)")
	cmd.Flags().IntVar(&s.memory, "memory", 0, "MB of memory (512 when deployed without it)")
	cmd.Flags().IntVar(&s.minScale, "min-scale", -1, "instances that always run; 0 scales to zero when idle")
	cmd.Flags().IntVar(&s.maxScale, "max-scale", 0, "most instances (3 when deployed without it)")
	cmd.Flags().IntVar(&s.timeout, "request-timeout", 0, "seconds a request may take (300 when deployed without it)")
	cmd.Flags().IntVar(&s.concurrency, "concurrency", 0, "requests one instance takes at a time (50 when deployed without it)")
	cmd.Flags().StringArrayVar(&s.command, "command", nil, "the command instead of the image's entrypoint (repeat for each word)")
	cmd.Flags().StringArrayVar(&s.args, "arg", nil, "an argument of the command (repeatable)")
}

func (s *sizeFlags) into(cmd *cobra.Command, body map[string]any) {
	for flag, key := range map[string]string{"port": "port", "cpu": "cpu_millicores", "memory": "memory_mb", "max-scale": "max_scale",
		"request-timeout": "request_timeout_seconds", "concurrency": "concurrency"} {
		if cmd.Flags().Changed(flag) {
			v, _ := cmd.Flags().GetInt(flag)
			body[key] = v
		}
	}
	if cmd.Flags().Changed("min-scale") {
		body["min_scale"] = s.minScale
	}
	if cmd.Flags().Changed("command") {
		body["command"] = s.command
	}
	if cmd.Flags().Changed("arg") {
		body["args"] = s.args
	}
}

func (a *app) containerDeployCmd() *cobra.Command {
	var (
		o                               writeOpts
		size                            sizeFlags
		env                             envFlags
		image, tag, credential, pricing string
		ghRepo, ghBranch, ghDockerfile  string
	)
	cmd := &cobra.Command{
		Use:     "deploy <name> (--image <image> | --github <owner>/<repo> --branch <branch>)",
		Aliases: []string{"create"},
		Short:   "Deploy a new container app from an image or a GitHub repository",
		Long: `Deploy a new container app in the project. --image takes an image of any registry (nginx,
ghcr.io/org/app; --tag or image:tag, latest by default); a private registry needs --registry-credential.
--github builds a repository of the account's connected GitHub (connect it in the console) from its
Dockerfile.

It is billed by what it uses (see 'xverctl container features'). The request sends an Idempotency-Key:
when the outcome is unknown, run it again with the key xverctl printed, never with a new one. --wait
polls until the app runs, then prints it with its URL.`,
		Example: `  xverctl container deploy web --image nginx --port 80 --wait
  xverctl container deploy echo --image hashicorp/http-echo --tag 1.0 --port 5678 --arg=-text=hello --wait
  xverctl container deploy api --github acme/api --branch main --port 3000 -e NODE_ENV=production --wait`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			project, err := a.projectID(ctx, c)
			if err != nil {
				return err
			}
			if project == "" {
				return fail(exitcode.Usage, "project_required", "choose a project with --project, XVER_PROJECT or 'xverctl project use'")
			}
			body := map[string]any{"project_id": project, "name": args[0]}
			switch {
			case image != "" && ghRepo != "":
				return fail(exitcode.Usage, "usage_error", "use --image or --github, not both")
			case image != "":
				if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") && tag == "" {
					image, tag = image[:i], image[i+1:]
				}
				body["image"] = image
				if tag != "" {
					body["image_tag"] = tag
				}
				if credential != "" {
					body["registry_credential_id"] = credential
				}
			case ghRepo != "":
				owner, repo, ok := strings.Cut(ghRepo, "/")
				if !ok || owner == "" || repo == "" || ghBranch == "" {
					return fail(exitcode.Usage, "usage_error", "--github takes owner/repository, with --branch")
				}
				gh := map[string]any{"owner": owner, "repository": repo, "branch": ghBranch}
				if ghDockerfile != "" {
					gh["dockerfile_path"] = ghDockerfile
				}
				body["github"] = gh
			default:
				return fail(exitcode.Usage, "usage_error", "say what to run: --image <image> or --github <owner>/<repo> --branch <branch>")
			}
			if pricing != "" {
				body["pricing_type"] = pricing
			}
			size.into(cmd, body)
			vars, err := env.vars()
			if err != nil {
				return err
			}
			if len(vars) > 0 {
				body["env"] = vars
			}
			key, err := o.key()
			if err != nil {
				return err
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodPost, Path: "/containers", Body: body, IdempotencyKey: key})
			if err != nil {
				return err
			}
			var made containerState
			if err := json.Unmarshal(res.Body, &made); err != nil || made.ID == "" {
				return a.printer().Raw(res.Body, nil)
			}
			return a.finishContainer(ctx, c, made.ID, res.Body, &o)
		},
	}
	cmd.Flags().StringVar(&image, "image", "", "image to run, such as nginx or ghcr.io/org/app[:tag]")
	cmd.Flags().StringVar(&tag, "tag", "", "tag of the image (latest when left out)")
	cmd.Flags().StringVar(&credential, "registry-credential", "", "ID of the pull credential of a private registry")
	cmd.Flags().StringVar(&ghRepo, "github", "", "owner/repository of the connected GitHub to build")
	cmd.Flags().StringVar(&ghBranch, "branch", "", "branch to build (with --github)")
	cmd.Flags().StringVar(&ghDockerfile, "dockerfile", "", "path of the Dockerfile in the repository (Dockerfile)")
	cmd.Flags().StringVar(&pricing, "pricing", "", "request_based (default: billed by what requests use) or instance_based")
	size.bind(cmd)
	env.bind(cmd)
	o.bind(cmd, false)
	bindContainerWait(cmd, &o)
	return cmd
}

func (a *app) containerUpdateCmd() *cobra.Command {
	var (
		o    writeOpts
		size sizeFlags
	)
	cmd := &cobra.Command{
		Use:   "update <app>",
		Short: "Change the scaling, size, port, timeout, concurrency or command of a container app",
		Long: `Change a container app; it is deployed again with the change. Not while it builds or deploys (conflict,
exit code 8). --min-scale 0 lets the app sleep when idle; 1 or more keeps that many instances on.`,
		Example: `  xverctl container update web --max-scale 10 --memory 1024 --wait
  xverctl container update web --min-scale 0`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			body := map[string]any{}
			size.into(cmd, body)
			if len(body) == 0 {
				return fail(exitcode.Usage, "usage_error", "say what to change: --port, --cpu, --memory, --min-scale, --max-scale, --request-timeout, --concurrency, --command or --arg")
			}
			c, id, err := a.containerArg(ctx, args[0])
			if err != nil {
				return err
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodPatch, Path: "/containers/" + seg(id), Body: body})
			if err != nil {
				return err
			}
			return a.finishContainer(ctx, c, id, res.Body, &o)
		},
	}
	size.bind(cmd)
	bindContainerWait(cmd, &o)
	return cmd
}

func (a *app) containerEnvCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "env",
		Short: "Set the environment variables of a container app (their values are never shown)",
	}
	var (
		o   writeOpts
		env envFlags
	)
	set := &cobra.Command{
		Use:   "set <app> (--env NAME=value ... | --env-file <file>)",
		Short: "Replace every environment variable of a container app",
		Long: `Replace the environment variables of a container app with the ones given: the API never shows their
values, so variables left out are removed. 'xverctl container get' lists the names it has now. The app is
deployed again.`,
		Example: `  xverctl container env set web --env-file .env --wait
  xverctl container env set web -e DATABASE_URL -e LOG_LEVEL=info`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			vars, err := env.vars()
			if err != nil {
				return err
			}
			if len(vars) == 0 {
				return fail(exitcode.Usage, "usage_error", "give the variables with --env or --env-file; 'xverctl container env clear' removes them all")
			}
			return a.setContainerEnv(ctx, args[0], vars, &o)
		},
	}
	env.bind(set)
	bindContainerWait(set, &o)
	var co writeOpts
	clear := &cobra.Command{
		Use:   "clear <app>",
		Short: "Remove every environment variable of a container app",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.setContainerEnv(cmd.Context(), args[0], []map[string]string{}, &co)
		},
	}
	bindContainerWait(clear, &co)
	cmd.AddCommand(set, clear)
	return cmd
}

func (a *app) setContainerEnv(ctx context.Context, ref string, vars []map[string]string, o *writeOpts) error {
	c, id, err := a.containerArg(ctx, ref)
	if err != nil {
		return err
	}
	res, err := c.Do(ctx, api.Request{Method: http.MethodPut, Path: "/containers/" + seg(id) + "/env", Body: map[string]any{"env": vars}})
	if err != nil {
		return err
	}
	return a.finishContainer(ctx, c, id, res.Body, o)
}

func (a *app) containerRedeployCmd() *cobra.Command {
	var (
		o           writeOpts
		tag, branch string
	)
	cmd := &cobra.Command{
		Use:   "redeploy <app>",
		Short: "Deploy a container app again: another image tag, the newest image of its tag, or a new build",
		Long: `Deploy a container app again. An app from an image pulls its tag again (a mutable tag such as latest
gets its newest image), or --tag. An app from GitHub is built again, or from --branch. Not while a build
runs (conflict, exit code 8).`,
		Example: `  xverctl container redeploy web --tag 1.27 --wait`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, id, err := a.containerArg(ctx, args[0])
			if err != nil {
				return err
			}
			body := map[string]any{}
			if tag != "" {
				body["image_tag"] = tag
			}
			if branch != "" {
				body["github_branch"] = branch
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodPost, Path: "/containers/" + seg(id) + "/deploy", Body: body})
			if err != nil {
				return err
			}
			return a.finishContainer(ctx, c, id, res.Body, &o)
		},
	}
	cmd.Flags().StringVar(&tag, "tag", "", "image tag to deploy")
	cmd.Flags().StringVar(&branch, "branch", "", "branch to build (an app from GitHub)")
	bindContainerWait(cmd, &o)
	return cmd
}

func (a *app) containerRestartCmd() *cobra.Command {
	var o writeOpts
	cmd := &cobra.Command{
		Use:   "restart <app>",
		Short: "Restart the instances of a container app",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, id, err := a.containerArg(ctx, args[0])
			if err != nil {
				return err
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodPost, Path: "/containers/" + seg(id) + "/restart"})
			if err != nil {
				return err
			}
			return a.finishContainer(ctx, c, id, res.Body, &o)
		},
	}
	bindContainerWait(cmd, &o)
	return cmd
}

func (a *app) containerLogsCmd() *cobra.Command {
	var tail int
	cmd := &cobra.Command{
		Use:   "logs <app>",
		Short: "Print the latest logs of a container app",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, id, err := a.containerArg(ctx, args[0])
			if err != nil {
				return err
			}
			res, err := c.Do(ctx, api.Request{Method: http.MethodGet, Path: "/containers/" + seg(id) + "/logs", Query: url.Values{"tail": {strconv.Itoa(tail)}}})
			if err != nil {
				return err
			}
			if a.format() != output.Table {
				return a.printer().Raw(res.Body, nil)
			}
			var l struct {
				Logs string `json:"logs"`
			}
			if err := json.Unmarshal(res.Body, &l); err != nil {
				return err
			}
			fmt.Fprint(a.Out, cleanLogs(l.Logs))
			if l.Logs != "" && !strings.HasSuffix(l.Logs, "\n") {
				fmt.Fprintln(a.Out)
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&tail, "tail", 200, "lines from the end (at most 5000)")
	return cmd
}

func (a *app) containerBuildsCmd() *cobra.Command {
	var o listOpts
	cmd := &cobra.Command{
		Use:   "builds <app>",
		Short: "List the builds of a container app made from GitHub, newest first",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, id, err := a.containerArg(ctx, args[0])
			if err != nil {
				return err
			}
			return a.list(ctx, c, "/containers/"+seg(id)+"/builds", nil, &o, containerBuildCols)
		},
	}
	o.bind(cmd)
	return cmd
}

func (a *app) containerUsageCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "usage <app>",
		Short: "Show what a container app cost this month and the account's free allowance",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.containerArg(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.get(cmd.Context(), c, "/containers/"+seg(id)+"/usage")
		},
	}
}

func (a *app) containerDeleteCmd() *cobra.Command {
	var g guardOpts
	cmd := &cobra.Command{
		Use:     "delete <app>",
		Aliases: []string{"rm"},
		Short:   "Delete a container app with its domain and volumes, for good",
		Long: `Delete a container app. Its URL stops answering at once and its custom domain and volumes go with it.
There is no --dry-run: tell the person what is lost first. The token needs containers:delete.`,
		Example: `  xverctl container delete web
  xverctl container delete web --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.precheck(&g); err != nil {
				return err
			}
			c, id, err := a.containerArg(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			path := "/containers/" + seg(id)
			if err := a.runGuarded(cmd.Context(), c, guarded{kind: "container app", resource: path, method: http.MethodDelete, path: path, typed: true, action: "DELETE"}, &g); err != nil {
				return err
			}
			if a.format() == output.Table {
				a.note("Deleted container app %s.", id)
			}
			return nil
		},
	}
	g.bind(cmd, false, false)
	return cmd
}

func (a *app) containerDomainCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "domain",
		Short: "The custom domain of a container app",
	}
	list := &cobra.Command{
		Use:   "list <app>",
		Short: "Show the custom domain of a container app and the DNS records it needs",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.containerArg(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			res, err := c.Do(cmd.Context(), api.Request{Method: http.MethodGet, Path: "/containers/" + seg(id) + "/domains"})
			if err != nil {
				return err
			}
			return a.printer().Raw(res.Body, containerDomainCols)
		},
	}
	add := &cobra.Command{
		Use:   "add <app> <domain>",
		Short: "Add a custom domain (one per app); then add its TXT record and point it at dns_target",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.containerArg(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			res, err := c.Do(cmd.Context(), api.Request{Method: http.MethodPost, Path: "/containers/" + seg(id) + "/domains", Body: map[string]any{"domain": args[1]}})
			if err != nil {
				return err
			}
			if a.format() == output.Table {
				var d struct {
					TXTName, TXTValue string
					Type, Target      *string
				}
				var raw map[string]any
				if json.Unmarshal(res.Body, &raw) == nil {
					d.TXTName, _ = raw["txt_name"].(string)
					d.TXTValue, _ = raw["txt_value"].(string)
					if t, ok := raw["dns_record_type"].(string); ok {
						d.Type = &t
					}
					if t, ok := raw["dns_target"].(string); ok {
						d.Target = &t
					}
					a.note("Add a TXT record %s with the value %s.", output.Clean(d.TXTName), output.Clean(d.TXTValue))
					if d.Type != nil && d.Target != nil {
						a.note("Point %s at %s with a %s record. It is verified by itself; check with: xverctl container domain list %s", output.Clean(args[1]), output.Clean(*d.Target), *d.Type, args[0])
					}
				}
			}
			return a.printer().Raw(res.Body, nil)
		},
	}
	var g guardOpts
	remove := &cobra.Command{
		Use:     "remove <app> <domain-id>",
		Aliases: []string{"delete", "rm"},
		Short:   "Remove the custom domain of a container app",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.precheck(&g); err != nil {
				return err
			}
			c, id, err := a.containerArg(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if !g.yes {
				if err := a.askYesNo(fmt.Sprintf("Remove the domain %s from the app?", output.Clean(args[1]))); err != nil {
					return err
				}
			}
			_, err = c.Do(cmd.Context(), api.Request{Method: http.MethodDelete, Path: "/containers/" + seg(id) + "/domains/" + seg(args[1])})
			return err
		},
	}
	g.bind(remove, false, false)
	cmd.AddCommand(list, add, remove)
	return cmd
}

// cleanLogs keeps the lines of logs and drops the control characters that could move a terminal.
func cleanLogs(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || (r >= 0x20 && r != 0x7f && !(r >= 0x80 && r < 0xa0)) {
			return r
		}
		return -1
	}, s)
}
