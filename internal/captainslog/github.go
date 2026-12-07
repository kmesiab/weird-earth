package captainslog

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// GitHub commits entries to a repo owned by the token's user via the Git Data API
// (blob -> tree -> commit -> ref), so the markdown and its image land in one commit.
type GitHub struct {
	Token         string
	RequiredLogin string // refuse unless GET /user resolves to this login
	Repo          string
	HTTP          *http.Client
	owner         string
	branch        string
}

func NewGitHub(token, requiredLogin, repo string) *GitHub {
	return &GitHub{Token: token, RequiredLogin: requiredLogin, Repo: repo, HTTP: &http.Client{Timeout: 30 * time.Second}}
}

func (g *GitHub) Where() string { return fmt.Sprintf("https://github.com/%s/%s", g.owner, g.Repo) }

type apiError struct {
	Status int
	Body   string
}

func (e *apiError) Error() string { return fmt.Sprintf("github HTTP %d: %.300s", e.Status, e.Body) }

func (g *GitHub) call(ctx context.Context, method, p string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://api.github.com"+p, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+g.Token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := g.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return &apiError{resp.StatusCode, string(b)}
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

type repoInfo struct {
	Private       bool   `json:"private"`
	DefaultBranch string `json:"default_branch"`
	HTMLURL       string `json:"html_url"`
	Owner         struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"owner"`
}

// Ensure verifies the token identity, then finds or creates the repo under that user.
// It never creates under an organization. Visibility is left as-is if the repo already
// exists (public or private); a newly created repo is public.
func (g *GitHub) Ensure(ctx context.Context) (*repoInfo, error) {
	var me struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	}
	if err := g.call(ctx, "GET", "/user", nil, &me); err != nil {
		return nil, fmt.Errorf("verify token identity: %w", err)
	}
	if me.Login != g.RequiredLogin || me.Type != "User" {
		return nil, fmt.Errorf("REFUSING: token belongs to %q (%s), not personal account %q", me.Login, me.Type, g.RequiredLogin)
	}
	g.owner = me.Login
	var r repoInfo
	err := g.call(ctx, "GET", "/repos/"+g.owner+"/"+g.Repo, nil, &r)
	var ae *apiError
	switch {
	case err == nil:
	case errors.As(err, &ae) && ae.Status == http.StatusNotFound:
		// POST /user/repos creates under the authenticated user only (never an org).
		if err := g.call(ctx, "POST", "/user/repos", map[string]any{
			"name": g.Repo, "private": false, "auto_init": true,
			"description": "Captain's log of an AI wandering Street View looking for strange things.",
		}, &r); err != nil {
			return nil, fmt.Errorf("create repo: %w", err)
		}
	default:
		return nil, err
	}
	if r.Owner.Login != g.RequiredLogin || r.Owner.Type != "User" {
		return nil, fmt.Errorf("REFUSING: %s is owned by %s (%s)", g.Repo, r.Owner.Login, r.Owner.Type)
	}
	if r.DefaultBranch != "main" {
		if err := g.renameDefault(ctx, r.DefaultBranch); err != nil {
			return nil, err
		}
		r.DefaultBranch = "main"
	}
	g.branch = r.DefaultBranch
	return &r, nil
}

func (g *GitHub) renameDefault(ctx context.Context, from string) error {
	return g.call(ctx, "POST", fmt.Sprintf("/repos/%s/%s/branches/%s/rename", g.owner, g.Repo, from), map[string]string{"new_name": "main"}, nil)
}

// CommitFiles writes files on top of the branch head in a single commit.
func (g *GitHub) CommitFiles(ctx context.Context, msg string, files []File) (Result, error) {
	if g.branch == "" {
		if _, err := g.Ensure(ctx); err != nil {
			return Result{}, err
		}
	}
	base := fmt.Sprintf("/repos/%s/%s", g.owner, g.Repo)
	var ref struct {
		Object struct{ SHA string } `json:"object"`
	}
	if err := g.call(ctx, "GET", base+"/git/ref/heads/"+g.branch, nil, &ref); err != nil {
		return Result{}, fmt.Errorf("read ref: %w", err)
	}
	var head struct {
		Tree struct{ SHA string } `json:"tree"`
	}
	if err := g.call(ctx, "GET", base+"/git/commits/"+ref.Object.SHA, nil, &head); err != nil {
		return Result{}, err
	}
	type treeEntry struct {
		Path string `json:"path"`
		Mode string `json:"mode"`
		Type string `json:"type"`
		SHA  string `json:"sha"`
	}
	var tree []treeEntry
	for _, f := range files {
		var blob struct {
			SHA string `json:"sha"`
		}
		if err := g.call(ctx, "POST", base+"/git/blobs", map[string]string{"content": base64.StdEncoding.EncodeToString(f.Content), "encoding": "base64"}, &blob); err != nil {
			return Result{}, fmt.Errorf("blob %s: %w", f.Path, err)
		}
		tree = append(tree, treeEntry{f.Path, "100644", "blob", blob.SHA})
	}
	var nt struct {
		SHA string `json:"sha"`
	}
	if err := g.call(ctx, "POST", base+"/git/trees", map[string]any{"base_tree": head.Tree.SHA, "tree": tree}, &nt); err != nil {
		return Result{}, err
	}
	var nc struct {
		SHA     string `json:"sha"`
		HTMLURL string `json:"html_url"`
	}
	if err := g.call(ctx, "POST", base+"/git/commits", map[string]any{"message": msg, "tree": nt.SHA, "parents": []string{ref.Object.SHA}}, &nc); err != nil {
		return Result{}, err
	}
	if err := g.call(ctx, "PATCH", base+"/git/refs/heads/"+g.branch, map[string]any{"sha": nc.SHA}, nil); err != nil {
		return Result{}, err
	}
	return Result{SHA: nc.SHA, URL: nc.HTMLURL}, nil
}

// PutFile creates/updates one file via the contents API (one commit per call).
func (g *GitHub) PutFile(ctx context.Context, p, msg string, content []byte) (Result, error) {
	if g.branch == "" {
		if _, err := g.Ensure(ctx); err != nil {
			return Result{}, err
		}
	}
	api := fmt.Sprintf("/repos/%s/%s/contents/%s", g.owner, g.Repo, p)
	body := map[string]any{"message": msg, "content": base64.StdEncoding.EncodeToString(content), "branch": g.branch}
	var existing struct {
		SHA string `json:"sha"`
	}
	if err := g.call(ctx, "GET", api+"?ref="+g.branch, nil, &existing); err == nil && existing.SHA != "" {
		body["sha"] = existing.SHA
	}
	var out struct {
		Commit struct {
			SHA     string `json:"sha"`
			HTMLURL string `json:"html_url"`
		} `json:"commit"`
	}
	if err := g.call(ctx, "PUT", api, body, &out); err != nil {
		return Result{}, err
	}
	return Result{SHA: out.Commit.SHA, URL: out.Commit.HTMLURL}, nil
}

// Commit writes the screenshot then the markdown post (PUT .../contents/...), returning the post's commit.
func (g *GitHub) Commit(ctx context.Context, e Entry) (Result, error) {
	var res Result
	for _, f := range Files(e) {
		r, err := g.PutFile(ctx, f.Path, "log: "+e.Title+" ("+base(f.Path)+")", f.Content)
		if err != nil {
			return Result{}, fmt.Errorf("%s: %w", f.Path, err)
		}
		res = r
	}
	return res, nil
}
