package worktree

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var nonSlugRe = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

// DetectKind checks whether rootPath is a Git repository ("git") or plain folder ("folder").
func DetectKind(ctx context.Context, rootPath string) string {
	cmd := exec.CommandContext(ctx, "git", "-C", rootPath, "rev-parse", "--is-inside-work-tree")
	out, err := cmd.Output()
	if err == nil && strings.TrimSpace(string(out)) == "true" {
		return "git"
	}
	return "folder"
}

// CreateIsolated creates a new Git worktree + branch under <repoRoot>/.cathulhu/worktrees/<slug>.
// For non-git folder workspaces, callers should share the workspace root instead.
func CreateIsolated(ctx context.Context, repoRoot, name string) (workDir string, branch string, err error) {
	slug := sanitizeSlug(name)
	if slug == "" {
		slug = "worker"
	}
	baseDir := filepath.Join(repoRoot, ".cathulhu", "worktrees")
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return "", "", err
	}
	workDir = filepath.Join(baseDir, slug)
	branch = "cathulhu/" + slug

	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "git", "-C", repoRoot, "worktree", "add", "-b", branch, workDir)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", "", fmt.Errorf("git worktree add failed: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return workDir, branch, nil
}

// Remove deletes an isolated worktree cleanly.
func Remove(ctx context.Context, repoRoot, workDir string) error {
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "git", "-C", repoRoot, "worktree", "remove", "--force", workDir)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git worktree remove failed: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// StatusShort returns `git status --short` for quick workspace inspection.
func StatusShort(ctx context.Context, dir string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "status", "--short")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// DiffStat returns `git diff --stat` for concise task summaries.
func DiffStat(ctx context.Context, dir string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "diff", "--stat")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func sanitizeSlug(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	s = nonSlugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-.")
	if len(s) > 40 {
		s = s[:40]
	}
	return s
}
