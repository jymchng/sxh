package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// --from-pr [value] (Claude Code's): resume the session linked to a pull
// request. sxh-daemon links a session to the pull request one of its
// shell commands created (`gh pr create`; session metadata pr_url,
// pr_number, pr_repository). The value is a pull request number or URL;
// without one, or with a search term, the linked sessions of the
// workspace are listed to pick from.

var prRefRe = regexp.MustCompile(`^(?:#?([0-9]+)|https://[A-Za-z0-9.-]+/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/pull/([0-9]+)\S*)$`)

type prSession struct {
	id, name, url, number, repo string
}

// linkedSessions lists the sessions of the workspace linked to a pull
// request, most recent first.
func linkedSessions(ctx context.Context, link daemonlink.Link, workspace string) ([]prSession, error) {
	var out struct {
		Sessions []struct {
			ID       string            `json:"id"`
			Name     string            `json:"name"`
			Status   string            `json:"status"`
			Metadata map[string]string `json:"metadata"`
		} `json:"sessions"`
	}
	if err := link.Call(ctx, "session.list", map[string]any{"workspace_path": workspace, "kind": "primary", "limit": 500}, &out); err != nil {
		return nil, err
	}
	var list []prSession
	for _, s := range out.Sessions {
		if s.Metadata["pr_url"] == "" || s.Status == "ARCHIVED" {
			continue
		}
		list = append(list, prSession{id: s.ID, name: s.Name, url: s.Metadata["pr_url"], number: s.Metadata["pr_number"], repo: s.Metadata["pr_repository"]})
	}
	return list, nil
}

// currentRepo is the GitHub repository (owner/name) of the workspace,
// from gh ("" when gh is missing or the folder is no GitHub clone).
func currentRepo(ctx context.Context, workspace string) string {
	cmd := exec.CommandContext(ctx, "gh", "repo", "view", "--json", "nameWithOwner", "-q", ".nameWithOwner")
	cmd.Dir = workspace
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// fromPR resolves --from-pr to a session id.
func fromPR(ctx context.Context, link daemonlink.Link, workspace, value string, interactive bool, in io.Reader, out io.Writer) (string, error) {
	list, err := linkedSessions(ctx, link, workspace)
	if err != nil {
		return "", err
	}
	value = strings.TrimSpace(value)
	if m := prRefRe.FindStringSubmatch(value); m != nil {
		number, repo := m[1], m[2]
		if number == "" {
			number = m[3]
		}
		if repo == "" {
			repo = currentRepo(ctx, workspace)
		}
		for _, s := range list {
			if s.number == number && (repo == "" || s.repo == "" || strings.EqualFold(s.repo, repo)) {
				return s.id, nil
			}
		}
		return "", fmt.Errorf("No conversations found linked to PR #%s", number)
	}
	if value != "" {
		q := strings.ToLower(value)
		var hit []prSession
		for _, s := range list {
			if strings.Contains(strings.ToLower(s.name+" "+s.url), q) {
				hit = append(hit, s)
			}
		}
		list = hit
	}
	if len(list) == 0 {
		if value != "" {
			return "", fmt.Errorf("No conversations linked to a PR match %q", value)
		}
		return "", fmt.Errorf("No conversations linked to a PR found in this folder")
	}
	if len(list) == 1 {
		return list[0].id, nil
	}
	if !interactive {
		return "", fmt.Errorf("--from-pr: %d conversations match; give a PR number or URL", len(list))
	}
	for i, s := range list {
		fmt.Fprintf(out, "%2d. PR #%s  %s  %s\n", i+1, term.Sanitize(s.number, term.Inline), term.Sanitize(s.name, term.Inline), term.Sanitize(s.url, term.Inline))
	}
	fmt.Fprint(out, "Resume which conversation? ")
	line, _ := bufio.NewReader(in).ReadString('\n')
	n, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || n < 1 || n > len(list) {
		return "", fmt.Errorf("no conversation picked")
	}
	return list[n-1].id, nil
}
