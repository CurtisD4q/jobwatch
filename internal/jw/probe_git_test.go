package jw

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/CurtisD4q/min-tools/run"
)

// These run the real git, on repositories made for the test.
func TestGitWatch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	base := t.TempDir()
	git := func(dir string, at time.Duration, args ...string) {
		t.Helper()
		when := watchNow.Add(-at).Format(time.RFC3339)
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "init.defaultBranch=main", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+when, "GIT_COMMITTER_DATE="+when, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	remote, dots := filepath.Join(base, "remote.git"), filepath.Join(base, "dots")
	for _, d := range []string{remote, dots} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	git(remote, 0, "init", "-q", "--bare")
	git(dots, 0, "init", "-q")
	write := func(name, body string, age time.Duration) {
		p := filepath.Join(dots, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		at := watchNow.Add(-age)
		_ = os.Chtimes(p, at, at)
	}
	d := 24 * time.Hour
	write(".bashrc", "one\n", 10*d)
	git(dots, 10*d, "add", ".")
	git(dots, 10*d, "commit", "-q", "-m", "one")
	o := watchOpts(t, run.Local{})
	w := Watch{Kind: "git", Target: dots}

	r := Look(o, w)
	if kinds(r) != "" || !strings.Contains(facts(r), "Last commit 10 days ago") || !strings.Contains(facts(r), "on this machine only") {
		t.Fatalf("no remote: %s / %s", facts(r), kinds(r))
	}
	git(dots, 0, "remote", "add", "origin", remote)
	git(dots, 0, "push", "-q", "-u", "origin", "HEAD")
	if r := Look(o, w); kinds(r) != "" || !strings.Contains(facts(r), "Everything committed is pushed to origin/") {
		t.Fatalf("pushed: %s / %s", facts(r), kinds(r))
	}
	// A commit made five days ago and never pushed; an edit left three days.
	write(".bashrc", "two\n", 5*d)
	git(dots, 5*d, "commit", "-q", "-am", "two")
	write(".bashrc", "three\n", 3*d)
	write("untracked", "x", 3*d)
	r = Look(o, w)
	if kinds(r) != "uncommitted:warning unpushed:warning" {
		t.Fatalf("sat: %s\n%s", kinds(r), facts(r))
	}
	if !strings.Contains(r.Findings[0].Says, "1 change has been left uncommitted for 3 days") || !strings.Contains(r.Findings[1].Says, "1 commit not pushed to origin/") || !strings.Contains(r.Findings[1].Says, "for 5 days") {
		t.Errorf("says: %+v", r.Findings)
	}
	// Today's work in progress is not a finding.
	write(".bashrc", "four\n", time.Hour)
	if r := Look(o, w); kinds(r) != "unpushed:warning" || !strings.Contains(facts(r), "1 change not committed yet") {
		t.Errorf("fresh edit: %s / %s", kinds(r), facts(r))
	}
	if r := Look(o, Watch{Kind: "git", Target: remote}); !strings.Contains(facts(r), "A bare repository") {
		t.Errorf("bare: %s", facts(r))
	}
	if r := Look(o, Watch{Kind: "git", Target: filepath.Join(base, "nope")}); kinds(r) != "unreachable:problem" {
		t.Errorf("missing: %s", kinds(r))
	}

	// etckeeper is the same history in /etc, and something to commit it.
	o.Etc = dots
	if r := Look(o, Watch{Kind: "etckeeper"}); !strings.Contains(kinds(r), "unhealthy:warning") || !strings.Contains(facts(r), "Last commit 5 days ago") {
		t.Errorf("etckeeper, nothing daily: %s / %s", kinds(r), facts(r))
	}
	if err := os.MkdirAll(filepath.Join(dots, "cron.daily"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dots, "cron.daily", "etckeeper"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r := Look(o, Watch{Kind: "etckeeper"}); strings.Contains(kinds(r), "unhealthy") {
		t.Errorf("etckeeper with its cron job: %s", kinds(r))
	}
	o.Etc = base
	if r := Look(o, Watch{Kind: "etckeeper"}); kinds(r) != "unreachable:problem" {
		t.Errorf("no history: %s", kinds(r))
	}
}

func TestChezmoiAndYadmAskTheirTools(t *testing.T) {
	now := strings.TrimSpace(unix(2 * time.Hour))
	o := watchOpts(t, toolExec{
		"chezmoi source-path":                 out("/home/me/.local/share/chezmoi\n"),
		"chezmoi status":                      out(" M .bashrc\nMM .config/git/config\n"),
		"git":                                 out(now + "\n"),
		"yadm log -1 --format=%ct":            out(now + "\n"),
		"yadm status --porcelain=v2 --branch": out("# branch.oid abc\n# branch.head main\n# branch.upstream origin/main\n# branch.ab +0 -0\n"),
	})
	if r := Look(o, Watch{Kind: "chezmoi"}); !strings.Contains(facts(r), "Last commit 2 hours ago") || !strings.Contains(facts(r), "2 files differ from what chezmoi would write") {
		t.Errorf("chezmoi: %s", facts(r))
	}
	if r := Look(o, Watch{Kind: "yadm"}); kinds(r) != "" || !strings.Contains(facts(r), "Everything committed is pushed to origin/main") {
		t.Errorf("yadm: %s / %s", facts(r), kinds(r))
	}
}
