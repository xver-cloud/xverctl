package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/xver-cloud/xverctl/internal/output"
	"github.com/xver-cloud/xverctl/internal/version"
)

// ReleasesURL is where version --check looks for the latest release.
var ReleasesURL = "https://api.github.com/repos/xver-cloud/xverctl/releases/latest"

func (a *app) versionCmd() *cobra.Command {
	var check bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Show the version of xverctl",
		Long:  "Show the version of xverctl. With --check, also say whether a newer release exists; xverctl never updates itself.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			info := map[string]any{
				"version": version.Version, "commit": version.Commit, "date": version.Date,
				"go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH,
			}
			if check {
				latest, url, err := a.latestRelease(cmd.Context())
				if err != nil {
					return fmt.Errorf("cannot check for a newer release: %w", err)
				}
				info["latest"] = latest
				info["update_available"] = newer(latest, version.Version)
				info["release_url"] = url
			}
			if a.format() != output.Table {
				doc, _ := json.Marshal(info)
				return a.printer().Raw(doc, nil)
			}
			fmt.Fprintf(a.Out, "xverctl %s (commit %s, built %s, %s %s/%s)\n", version.Version, version.Commit, version.Date, runtime.Version(), runtime.GOOS, runtime.GOARCH)
			if check {
				if info["update_available"] == true {
					fmt.Fprintf(a.Out, "A newer release is available: %s\n%s\n", info["latest"], info["release_url"])
				} else {
					fmt.Fprintln(a.Out, "This is the latest release.")
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "check whether a newer release exists (does not update)")
	return cmd
}

func (a *app) latestRelease(ctx context.Context) (string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ReleasesURL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", version.UserAgent())
	client := &http.Client{Transport: a.Transport}
	res, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("the release page answered %s", res.Status)
	}
	var r struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&r); err != nil {
		return "", "", err
	}
	return strings.TrimPrefix(r.TagName, "v"), r.HTMLURL, nil
}

// newer reports whether semantic version a is newer than b. Pre-release suffixes count as older.
func newer(a, b string) bool {
	pa, pb := semver(a), semver(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return !strings.Contains(a, "-") && strings.Contains(b, "-")
}

func semver(v string) [3]int {
	var out [3]int
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	for i, p := range strings.SplitN(v, ".", 3) {
		out[i], _ = strconv.Atoi(p)
	}
	return out
}
