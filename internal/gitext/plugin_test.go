package gitext

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d1ys3nk0/sfm/internal/sfm"
)

func TestResolveRef(t *testing.T) {
	cases := []struct {
		in      string
		ref     string
		working bool
	}{
		{"0", "", true},
		{"1", "HEAD", false},
		{"2", "HEAD~1", false},
		{"3", "HEAD~2", false},
		{"abc123", "abc123", false},
		{"main", "main", false},
	}
	for _, tc := range cases {
		ref, working := resolveRef(tc.in)
		if ref != tc.ref || working != tc.working {
			t.Errorf("resolveRef(%q) = (%q, %v), want (%q, %v)", tc.in, ref, working, tc.ref, tc.working)
		}
	}
}

func TestGitScopedPath(t *testing.T) {
	cases := []struct {
		repoRoot, vault, vaultRel, want string
	}{
		{"/repo", "/repo/vault", ".agents", "vault/.agents"},
		{"/repo", "/repo", ".agents", ".agents"},
		{"/repo", "/repo/vault", ".", "vault"},
		{"/repo", "/repo/vault", "", "vault"},
		{"/repo", "/repo", "_/etc/app", "_/etc/app"},
	}
	for _, tc := range cases {
		got, e := gitScopedPath(tc.repoRoot, tc.vault, tc.vaultRel)
		if e != nil {
			t.Fatalf("gitScopedPath(%q, %q, %q): %v", tc.repoRoot, tc.vault, tc.vaultRel, e)
		}
		if got != tc.want {
			t.Errorf("gitScopedPath(%q, %q, %q) = %q, want %q", tc.repoRoot, tc.vault, tc.vaultRel, got, tc.want)
		}
	}
}

type gitFixture struct {
	home, vault, repo, config string
	t                         *testing.T
}

func setupGit(t *testing.T, withGit bool) gitFixture {
	t.Helper()
	root := t.TempDir()
	root, e := filepath.EvalSymlinks(root)
	mustT(t, e)
	f := gitFixture{home: filepath.Join(root, "home"), repo: filepath.Join(root, "repo"), config: filepath.Join(root, "config.toml"), t: t}
	f.vault = filepath.Join(f.repo, "vault")
	if !withGit {
		f.vault = filepath.Join(root, "vault")
	}
	mustT(t, os.MkdirAll(f.home, 0700))
	mustT(t, os.MkdirAll(f.vault, 0700))
	if withGit {
		gitRun(t, f.repo, "init", "-q")
		gitRun(t, f.repo, "config", "user.email", "test@example.com")
		gitRun(t, f.repo, "config", "user.name", "Test")
		gitRun(t, f.repo, "config", "commit.gpgsign", "false")
	} else {
		t.Setenv("GIT_CEILING_DIRECTORIES", root)
	}
	t.Setenv("HOME", f.home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	f.write(f.config, "vault = "+jsonQuote(f.vault)+"\n\n[targets]\npatterns = [\"~/.agents/skills/\"]\n\n[plugins]\ngit = true\n")
	return f
}

func (f gitFixture) write(path, value string) {
	f.t.Helper()
	mustT(f.t, os.MkdirAll(filepath.Dir(path), 0700))
	mustT(f.t, os.WriteFile(path, []byte(value), 0600))
}

func (f gitFixture) commit(path, msg string) {
	f.t.Helper()
	gitRun(f.t, f.repo, "add", path)
	gitRun(f.t, f.repo, "commit", "-q", "-m", msg)
}

func (f gitFixture) commitAll(msg string) {
	f.t.Helper()
	gitRun(f.t, f.repo, "add", "-A")
	gitRun(f.t, f.repo, "commit", "-q", "-m", msg)
}

func (f gitFixture) headSHA() string {
	f.t.Helper()
	cmd := exec.Command("git", "-C", f.repo, "rev-parse", "HEAD")
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, e := cmd.Output()
	mustT(f.t, e)
	return strings.TrimSpace(string(out))
}

func (f gitFixture) run(args ...string) (int, string, string) {
	f.t.Helper()
	var out, errOut strings.Builder
	code := sfm.Run(append([]string{"--config", f.config}, args...), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestLogListsScopedCommits(t *testing.T) {
	f := setupGit(t, true)
	f.write(filepath.Join(f.vault, ".agents", "skills", "alpha"), "one\n")
	f.write(filepath.Join(f.vault, ".agents", "skills", "beta"), "two\n")
	f.commit("vault/.agents/skills/alpha", "alpha: add")
	f.commit("vault/.agents/skills/beta", "beta: add")
	agents := filepath.Join(f.home, ".agents")
	mustT(t, os.MkdirAll(agents, 0700))
	chdir(t, agents)
	code, out, errOut := f.run("log")
	requireCodeT(t, 0, code, out, errOut)
	if !strings.Contains(out, "alpha: add") || !strings.Contains(out, "beta: add") {
		t.Fatalf("log output missing commits: %q", out)
	}
}

func TestLogLimit(t *testing.T) {
	f := setupGit(t, true)
	f.write(filepath.Join(f.vault, ".agents", "skills", "alpha"), "one\n")
	f.commit("vault/.agents/skills/alpha", "first")
	f.write(filepath.Join(f.vault, ".agents", "skills", "alpha"), "two\n")
	f.commit("vault/.agents/skills/alpha", "second")
	agents := filepath.Join(f.home, ".agents")
	mustT(t, os.MkdirAll(agents, 0700))
	chdir(t, agents)
	code, out, errOut := f.run("log", "1")
	requireCodeT(t, 0, code, out, errOut)
	if strings.Contains(out, "first") {
		t.Fatalf("limit did not apply: %q", out)
	}
	if !strings.Contains(out, "second") {
		t.Fatalf("missing latest commit: %q", out)
	}
}

func TestDiffWorkingTreeByDefault(t *testing.T) {
	f := setupGit(t, true)
	f.write(filepath.Join(f.vault, ".agents", "skills", "alpha"), "one\n")
	f.commit("vault/.agents/skills/alpha", "alpha: add")
	f.write(filepath.Join(f.vault, ".agents", "skills", "alpha"), "two\n")
	agents := filepath.Join(f.home, ".agents")
	mustT(t, os.MkdirAll(agents, 0700))
	chdir(t, agents)
	code, out, errOut := f.run("diff")
	requireCodeT(t, 0, code, out, errOut)
	if !strings.Contains(out, "-one") || !strings.Contains(out, "+two") {
		t.Fatalf("diff output missing changes: %q", out)
	}
}

func TestDiffTwoRefs(t *testing.T) {
	f := setupGit(t, true)
	f.write(filepath.Join(f.vault, ".agents", "skills", "alpha"), "one\n")
	f.commit("vault/.agents/skills/alpha", "alpha: one")
	f.write(filepath.Join(f.vault, ".agents", "skills", "alpha"), "two\n")
	f.commit("vault/.agents/skills/alpha", "alpha: two")
	agents := filepath.Join(f.home, ".agents")
	mustT(t, os.MkdirAll(agents, 0700))
	chdir(t, agents)
	code, out, errOut := f.run("diff", "2", "1")
	requireCodeT(t, 0, code, out, errOut)
	if !strings.Contains(out, "-one") || !strings.Contains(out, "+two") {
		t.Fatalf("diff output missing changes: %q", out)
	}
}

func TestDiffScopedToFolder(t *testing.T) {
	f := setupGit(t, true)
	f.write(filepath.Join(f.vault, ".agents", "skills", "alpha"), "one\n")
	f.write(filepath.Join(f.vault, ".config", "app", "settings"), "x\n")
	f.commit("vault/.agents/skills/alpha", "alpha: add")
	f.commit("vault/.config/app/settings", "settings: add")
	f.write(filepath.Join(f.vault, ".agents", "skills", "alpha"), "two\n")
	f.write(filepath.Join(f.vault, ".config", "app", "settings"), "y\n")
	agents := filepath.Join(f.home, ".agents")
	mustT(t, os.MkdirAll(agents, 0700))
	chdir(t, agents)
	code, out, errOut := f.run("diff")
	requireCodeT(t, 0, code, out, errOut)
	if !strings.Contains(out, "skills/alpha") {
		t.Fatalf("diff missing scoped file: %q", out)
	}
	if strings.Contains(out, "settings") {
		t.Fatalf("diff leaked unscoped file: %q", out)
	}
}

func TestShowScopesToFolder(t *testing.T) {
	f := setupGit(t, true)
	f.write(filepath.Join(f.vault, ".agents", "skills", "alpha"), "one\n")
	f.write(filepath.Join(f.vault, ".config", "app", "settings"), "x\n")
	f.commitAll("alpha and settings: add")
	f.write(filepath.Join(f.vault, ".agents", "skills", "alpha"), "two\n")
	f.write(filepath.Join(f.vault, ".config", "app", "settings"), "y\n")
	f.commitAll("show: touch both folders")
	sha := f.headSHA()
	agents := filepath.Join(f.home, ".agents")
	mustT(t, os.MkdirAll(agents, 0700))
	chdir(t, agents)
	code, out, errOut := f.run("show", sha)
	requireCodeT(t, 0, code, out, errOut)
	if !strings.Contains(out, "show: touch both folders") {
		t.Fatalf("show output missing commit header: %q", out)
	}
	if !strings.Contains(out, "-one") || !strings.Contains(out, "+two") {
		t.Fatalf("show output missing scoped changes: %q", out)
	}
	if strings.Contains(out, "settings") {
		t.Fatalf("show leaked unscoped file: %q", out)
	}
}

func TestShowAcceptsHeadToken(t *testing.T) {
	f := setupGit(t, true)
	f.write(filepath.Join(f.vault, ".agents", "skills", "alpha"), "one\n")
	f.commit("vault/.agents/skills/alpha", "alpha: add")
	agents := filepath.Join(f.home, ".agents")
	mustT(t, os.MkdirAll(agents, 0700))
	chdir(t, agents)
	code, out, errOut := f.run("show", "1")
	requireCodeT(t, 0, code, out, errOut)
	if !strings.Contains(out, "alpha: add") || !strings.Contains(out, "+one") {
		t.Fatalf("show 1 output missing HEAD commit: %q", out)
	}
}

func TestShowRejectsWorkingTreeRef(t *testing.T) {
	f := setupGit(t, true)
	agents := filepath.Join(f.home, ".agents")
	mustT(t, os.MkdirAll(agents, 0700))
	chdir(t, agents)
	code, out, errOut := f.run("show", "0")
	requireCodeT(t, 2, code, out, errOut)
	if !strings.Contains(errOut, "working tree") {
		t.Fatalf("expected working-tree error, got: %q", errOut)
	}
}

func TestShowWithoutFolderChanges(t *testing.T) {
	f := setupGit(t, true)
	f.write(filepath.Join(f.vault, ".agents", "skills", "alpha"), "one\n")
	f.commit("vault/.agents/skills/alpha", "alpha: add")
	f.write(filepath.Join(f.vault, ".config", "app", "settings"), "x\n")
	f.commit("vault/.config/app/settings", "settings: add")
	sha := f.headSHA()
	agents := filepath.Join(f.home, ".agents")
	mustT(t, os.MkdirAll(agents, 0700))
	chdir(t, agents)
	code, out, errOut := f.run("show", sha)
	requireCodeT(t, 0, code, out, errOut)
	if !strings.Contains(out, "no changes in this folder") {
		t.Fatalf("expected no-changes note, got: %q", out)
	}
	if strings.Contains(out, "settings") {
		t.Fatalf("show leaked unscoped file: %q", out)
	}
}

func TestFullShowsWholeCommit(t *testing.T) {
	f := setupGit(t, true)
	f.write(filepath.Join(f.vault, ".agents", "skills", "alpha"), "one\n")
	f.write(filepath.Join(f.vault, ".config", "app", "settings"), "x\n")
	f.commitAll("full: touch both folders")
	sha := f.headSHA()
	agents := filepath.Join(f.home, ".agents")
	mustT(t, os.MkdirAll(agents, 0700))
	chdir(t, agents)
	code, out, errOut := f.run("full", sha)
	requireCodeT(t, 0, code, out, errOut)
	if !strings.Contains(out, "full: touch both folders") {
		t.Fatalf("full output missing commit header: %q", out)
	}
	if !strings.Contains(out, "skills/alpha") || !strings.Contains(out, "app/settings") {
		t.Fatalf("full output missing whole-commit files: %q", out)
	}
}

func TestFullDoesNotRequireTrackedFolder(t *testing.T) {
	f := setupGit(t, true)
	f.write(filepath.Join(f.vault, ".agents", "skills", "alpha"), "one\n")
	f.commit("vault/.agents/skills/alpha", "alpha: add")
	sha := f.headSHA()
	other := filepath.Join(f.home, "other")
	mustT(t, os.MkdirAll(other, 0700))
	chdir(t, other)
	code, out, errOut := f.run("full", sha)
	requireCodeT(t, 0, code, out, errOut)
	if !strings.Contains(out, "alpha: add") {
		t.Fatalf("full output missing commit: %q", out)
	}
}

func TestUntrackedFolderErrors(t *testing.T) {
	f := setupGit(t, true)
	other := filepath.Join(f.home, "other")
	mustT(t, os.MkdirAll(other, 0700))
	chdir(t, other)
	code, out, errOut := f.run("log")
	requireCodeT(t, 2, code, out, errOut)
	if !strings.Contains(errOut, "not tracked") {
		t.Fatalf("expected untracked error, got: %q", errOut)
	}
}

func TestNonGitVaultErrors(t *testing.T) {
	f := setupGit(t, false)
	agents := filepath.Join(f.home, ".agents")
	mustT(t, os.MkdirAll(agents, 0700))
	chdir(t, agents)
	code, out, errOut := f.run("log")
	requireCodeT(t, 2, code, out, errOut)
	if !strings.Contains(errOut, "not inside a git repository") {
		t.Fatalf("expected non-git error, got: %q", errOut)
	}
}

func TestPluginDisabledHints(t *testing.T) {
	f := setupGit(t, true)
	t.Setenv("SFM_PLUGIN_GIT", "0")
	f.write(f.config, "vault = "+jsonQuote(f.vault)+"\n\n[targets]\npatterns = [\"~/.agents/skills/\"]\n")
	agents := filepath.Join(f.home, ".agents")
	mustT(t, os.MkdirAll(agents, 0700))
	chdir(t, agents)
	code, out, errOut := f.run("log")
	requireCodeT(t, 2, code, out, errOut)
	if !strings.Contains(errOut, "requires the") {
		t.Fatalf("expected activation hint, got: %q", errOut)
	}
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("git %v: %v\n%s", args, e, out)
	}
}

func chdir(t *testing.T, dir string) {
	t.Helper()
	old, e := os.Getwd()
	mustT(t, e)
	mustT(t, os.Chdir(dir))
	t.Cleanup(func() { _ = os.Chdir(old) })
}

func mustT(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func requireCodeT(t *testing.T, want int, code int, out, errOut string) {
	t.Helper()
	if code != want {
		t.Fatalf("code=%d want=%d out=%s err=%s", code, want, out, errOut)
	}
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
