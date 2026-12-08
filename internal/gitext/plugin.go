// Package gitext provides an opt-in SFM plugin that adds git-powered history
// and diff commands scoped to the current directory. The core SFM package
// remains git-independent; this package is the only place that shells out to
// git via os/exec, and it never mutates the vault.
package gitext

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/d1ys3nk0/sfm/internal/sfm"
)

func init() {
	sfm.RegisterPlugin(&gitPlugin{})
}

type gitPlugin struct{}

func (p *gitPlugin) Name() string { return "git" }

func (p *gitPlugin) Enabled(c *sfm.Config) bool {
	if c.Plugins.Git {
		return true
	}
	return os.Getenv("SFM_PLUGIN_GIT") == "1"
}

func (p *gitPlugin) Commands() []sfm.Command {
	return []sfm.Command{
		{Name: "history", MinArgs: 0, MaxArgs: 1, Run: p.history},
		{Name: "diff", MinArgs: 0, MaxArgs: 2, Run: p.diff},
	}
}

// history lists recent commits that touch any file inside the current
// directory. An optional argument limits the number of commits shown.
func (p *gitPlugin) history(ctx sfm.PluginContext) (int, error) {
	repoRoot, gitPath, e := resolveScope(ctx)
	if e != nil {
		return 2, e
	}
	limit := 20
	if len(ctx.Args) > 0 {
		n, e := strconv.Atoi(ctx.Args[0])
		if e != nil {
			return 2, fmt.Errorf("invalid history limit: %s", ctx.Args[0])
		}
		if n < 0 {
			return 2, fmt.Errorf("history limit must be non-negative")
		}
		limit = n
	}
	gitArgs := []string{"log", "--oneline"}
	if limit > 0 {
		gitArgs = append(gitArgs, "-"+strconv.Itoa(limit))
	}
	gitArgs = append(gitArgs, "--", gitPath)
	if e := runGit(ctx.Out, repoRoot, gitArgs...); e != nil {
		return 2, fmt.Errorf("git log failed: %w", e)
	}
	return 0, nil
}

// diff compares the current directory between two refs. Refs: 0 is the working
// tree, 1 is HEAD, 2 is HEAD~1, N is HEAD~(N-1), or any commit SHA or ref name.
// The second argument defaults to 0; with no arguments A defaults to 1, so a
// bare diff shows the latest commit against the working tree.
func (p *gitPlugin) diff(ctx sfm.PluginContext) (int, error) {
	repoRoot, gitPath, e := resolveScope(ctx)
	if e != nil {
		return 2, e
	}
	refA, workingA := "HEAD", false
	refB, workingB := "", true
	if len(ctx.Args) >= 1 {
		refA, workingA = resolveRef(ctx.Args[0])
	}
	if len(ctx.Args) >= 2 {
		refB, workingB = resolveRef(ctx.Args[1])
	}
	gitArgs := []string{"diff"}
	switch {
	case !workingA && !workingB:
		gitArgs = append(gitArgs, refA, refB)
	case !workingA && workingB:
		gitArgs = append(gitArgs, refA)
	case workingA && !workingB:
		gitArgs = append(gitArgs, refB)
	}
	gitArgs = append(gitArgs, "--", gitPath)
	if e := runGit(ctx.Out, repoRoot, gitArgs...); e != nil {
		return 2, fmt.Errorf("git diff failed: %w", e)
	}
	return 0, nil
}

// resolveScope maps the current working directory to a git-repo-relative path
// scoped to the SFM vault, verifying the folder is tracked.
func resolveScope(ctx sfm.PluginContext) (repoRoot, gitPath string, e error) {
	cwd, e := os.Getwd()
	if e != nil {
		return "", "", e
	}
	if resolved, e := filepath.EvalSymlinks(cwd); e == nil {
		cwd = resolved
	}
	tracked, e := ctx.Config.HasTrackedContent(cwd)
	if e != nil {
		return "", "", e
	}
	if !tracked {
		return "", "", fmt.Errorf("folder is not tracked by SFM: %s", cwd)
	}
	vaultRel, e := ctx.Config.MapToVault(cwd)
	if e != nil {
		return "", "", e
	}
	repoRoot, e = gitRepoRoot(ctx.Config.Vault)
	if e != nil {
		return "", "", e
	}
	gitPath, e = gitScopedPath(repoRoot, ctx.Config.Vault, vaultRel)
	if e != nil {
		return "", "", e
	}
	return repoRoot, gitPath, nil
}

// resolveRef maps a ref token to a git ref string and an "is working tree"
// flag. 0 is the working tree, 1 is HEAD, 2 is HEAD~1, N is HEAD~(N-1), and
// anything else is passed through as a commit SHA or ref name.
func resolveRef(s string) (string, bool) {
	if s == "0" {
		return "", true
	}
	if n, e := strconv.Atoi(s); e == nil && n > 0 {
		if n == 1 {
			return "HEAD", false
		}
		return fmt.Sprintf("HEAD~%d", n-1), false
	}
	return s, false
}

func runGit(out io.Writer, repoRoot string, args ...string) error {
	cmd := exec.Command("git", append([]string{"-C", repoRoot}, args...)...)
	var stderr bytes.Buffer
	cmd.Stdout = out
	cmd.Stderr = &stderr
	if e := cmd.Run(); e != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return errors.New(msg)
		}
		return e
	}
	return nil
}

func gitRepoRoot(vault string) (string, error) {
	cmd := exec.Command("git", "-C", vault, "rev-parse", "--show-toplevel")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = io.Discard
	if e := cmd.Run(); e != nil {
		return "", errors.New("vault is not inside a git repository")
	}
	return strings.TrimSpace(stdout.String()), nil
}

func gitScopedPath(repoRoot, vault, vaultRel string) (string, error) {
	prefix, e := filepath.Rel(repoRoot, vault)
	if e != nil {
		return "", e
	}
	if prefix == "." {
		return filepath.ToSlash(vaultRel), nil
	}
	if vaultRel == "" || vaultRel == "." {
		return filepath.ToSlash(prefix), nil
	}
	return filepath.ToSlash(filepath.Join(prefix, vaultRel)), nil
}
