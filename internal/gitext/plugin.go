// Package gitext provides an opt-in SFM plugin that adds git-powered log,
// diff, show and full commands. log, diff and show scope git to the current
// directory; full shows a whole commit. The core SFM package remains
// git-independent; this package is the only place that shells out to git via
// os/exec, and it never mutates the vault.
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
		{Name: "log", MinArgs: 0, MaxArgs: 1, Run: p.log},
		{Name: "diff", MinArgs: 0, MaxArgs: 2, Run: p.diff},
		{Name: "show", MinArgs: 1, MaxArgs: 1, Run: p.show},
		{Name: "full", MinArgs: 1, MaxArgs: 1, Run: p.full},
	}
}

// log lists recent commits that touch any file inside the current
// directory. An optional argument limits the number of commits shown.
func (p *gitPlugin) log(ctx sfm.PluginContext) (int, error) {
	repoRoot, gitPath, e := resolveScope(ctx)
	if e != nil {
		return 2, e
	}
	limit := 20
	if len(ctx.Args) > 0 {
		n, e := strconv.Atoi(ctx.Args[0])
		if e != nil {
			return 2, fmt.Errorf("invalid log limit: %s", ctx.Args[0])
		}
		if n < 0 {
			return 2, fmt.Errorf("log limit must be non-negative")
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

// show displays a single commit narrowed to the current directory: the commit
// header plus the diff of files inside the folder. The ref accepts a commit
// SHA, a ref name, or a token (1 is HEAD, 2 is HEAD~1, N is HEAD~(N-1)); the
// working-tree token 0 is rejected because a commit diff needs a commit. When
// the commit does not change the folder, a note says so instead of staying
// silent.
func (p *gitPlugin) show(ctx sfm.PluginContext) (int, error) {
	repoRoot, gitPath, e := resolveScope(ctx)
	if e != nil {
		return 2, e
	}
	ref, e := resolveCommitRef(ctx.Args[0])
	if e != nil {
		return 2, e
	}
	var buf bytes.Buffer
	if e := runGit(&buf, repoRoot, "show", ref, "--", gitPath); e != nil {
		return 2, fmt.Errorf("git show failed: %w", e)
	}
	if buf.Len() == 0 {
		fmt.Fprintf(ctx.Out, "no changes in this folder for %s\n", ctx.Args[0])
		return 0, nil
	}
	_, e = ctx.Out.Write(buf.Bytes())
	return 0, e
}

// full displays a single commit in full, without narrowing to the current
// directory. Only the vault must be inside a git repository; the current
// folder does not need to be tracked.
func (p *gitPlugin) full(ctx sfm.PluginContext) (int, error) {
	repoRoot, e := gitRepoRoot(ctx.Config.Vault)
	if e != nil {
		return 2, e
	}
	ref, e := resolveCommitRef(ctx.Args[0])
	if e != nil {
		return 2, e
	}
	if e := runGit(ctx.Out, repoRoot, "show", ref); e != nil {
		return 2, fmt.Errorf("git show failed: %w", e)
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

// resolveCommitRef resolves a ref token for commands that display a single
// commit. The working-tree token 0 is rejected because those commands need
// an actual commit.
func resolveCommitRef(s string) (string, error) {
	ref, working := resolveRef(s)
	if working {
		return "", fmt.Errorf("ref %q is the working tree; show and full need a commit", s)
	}
	return ref, nil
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
