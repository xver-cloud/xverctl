package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/xver-cloud/xverctl/internal/api"
	"github.com/xver-cloud/xverctl/internal/exitcode"
	"github.com/xver-cloud/xverctl/internal/output"
)

// projectRef is --project, XVER_PROJECT, or the project of the profile; it may be empty.
func (a *app) projectRef() string {
	switch {
	case a.projectFlag != "":
		return a.projectFlag
	case a.Getenv("XVER_PROJECT") != "":
		return a.Getenv("XVER_PROJECT")
	}
	return a.profile().ProjectID
}

// projectID turns the project reference into an ID. Empty means none was chosen: the API then picks
// the one project of a token that has one, or answers project_required.
func (a *app) projectID(ctx context.Context, c *api.Client) (string, error) {
	ref := a.projectRef()
	if ref == "" || isUUID(ref) {
		return strings.ToLower(ref), nil
	}
	return a.resolveProject(ctx, c, ref)
}

func (a *app) resolveProject(ctx context.Context, c *api.Client, ref string) (string, error) {
	if isUUID(ref) {
		return strings.ToLower(ref), nil
	}
	return resolveByName(ctx, c, "project", "/projects", nil, "name", ref)
}

// named is an item of a list with an ID and a name.
type named struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Hostname    string `json:"hostname"`
	ProjectID   string `json:"project_id"`
	Address     string `json:"address"`       // a Reserved IP, named by its address
	AccessKeyID string `json:"access_key_id"` // an Object Storage access key
}

// resolveByName finds the one item whose field equals name. None is exit code 3; more than one is
// exit code 2 with their IDs, since a command must never guess which one was meant.
func resolveByName(ctx context.Context, c *api.Client, kind, path string, q url.Values, field, name string) (string, error) {
	doc, err := c.ListAll(ctx, api.Request{Method: http.MethodGet, Path: path, Query: q})
	if err != nil {
		return "", err
	}
	var l struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(doc, &l); err != nil {
		return "", err
	}
	var ids []string
	for _, item := range l.Data {
		if v, _ := item[field].(string); v == name {
			id, _ := item["id"].(string)
			ids = append(ids, id)
		}
	}
	switch len(ids) {
	case 0:
		where := ""
		if p := q.Get("project_id"); p != "" {
			where = " in project " + p
		}
		return "", fail(exitcode.NotFound, "not_found", "no %s named %q%s", kind, output.Clean(name), where)
	case 1:
		return ids[0], nil
	}
	return "", fail(exitcode.Usage, "ambiguous_name", "%d %ss are named %q; use one of these IDs: %s", len(ids), kind, output.Clean(name), strings.Join(ids, ", "))
}

// resolveServer turns a server ID or hostname into an ID.
func (a *app) resolveServer(ctx context.Context, c *api.Client, ref string) (string, error) {
	if isUUID(ref) {
		return strings.ToLower(ref), nil
	}
	q, err := a.projectQuery(ctx, c)
	if err != nil {
		return "", err
	}
	return resolveByName(ctx, c, "server", "/servers", q, "hostname", ref)
}

// resolveVolume turns a volume ID or name into an ID.
func (a *app) resolveVolume(ctx context.Context, c *api.Client, ref string) (string, error) {
	if isUUID(ref) {
		return strings.ToLower(ref), nil
	}
	q, err := a.projectQuery(ctx, c)
	if err != nil {
		return "", err
	}
	return resolveByName(ctx, c, "volume", "/volumes", q, "name", ref)
}

// resolveSSHKey turns an SSH key ID or name into an ID. SSH keys belong to the user, not a project.
func (a *app) resolveSSHKey(ctx context.Context, c *api.Client, ref string) (string, error) {
	if isUUID(ref) {
		return strings.ToLower(ref), nil
	}
	return resolveByName(ctx, c, "SSH key", "/ssh-keys", nil, "name", ref)
}

func (a *app) projectQuery(ctx context.Context, c *api.Client) (url.Values, error) {
	q := url.Values{}
	id, err := a.projectID(ctx, c)
	if err != nil {
		return nil, err
	}
	if id != "" {
		q.Set("project_id", id)
	}
	return q, nil
}

// subject is what a confirmation shows about the thing a command acts on.
type subject struct {
	Kind, ID, Name, ProjectID string
}

func (s subject) String() string {
	out := fmt.Sprintf("%s %s (ID %s", s.Kind, output.Clean(s.Name), s.ID)
	if s.ProjectID != "" {
		out += ", project " + s.ProjectID
	}
	return out + ")"
}

// describe fetches what a confirmation shows about path.
func describe(ctx context.Context, c *api.Client, kind, path string) (subject, error) {
	var n named
	if err := getJSON(ctx, c, path, nil, &n); err != nil {
		return subject{}, err
	}
	name := n.Name
	if name == "" {
		name = n.Hostname
	}
	if name == "" {
		name = n.Address
	}
	id := n.ID
	switch {
	case id == "" && n.AccessKeyID != "":
		id = n.AccessKeyID
	case id == "" && n.Address != "":
		id = n.Address
	case id == "":
		id = name // a bucket is named by its name
	}
	return subject{Kind: kind, ID: id, Name: name, ProjectID: n.ProjectID}, nil
}
