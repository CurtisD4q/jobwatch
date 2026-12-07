package jw

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	jobhealth "github.com/CurtisD4q/min-jobhealth"
	"github.com/CurtisD4q/min-tools/action"
)

// toolExec answers each program from saved output: by its name, or by its
// whole command line when that is given.
type toolExec map[string]action.Result

func (e toolExec) Run(_ context.Context, p action.Pipeline) action.Result {
	argv := p[0].Argv
	if r, ok := e[strings.Join(argv, " ")]; ok {
		return r
	}
	if r, ok := e[filepath.Base(argv[0])]; ok {
		return r
	}
	return action.Result{Exit: 127, Stderr: []byte(argv[0] + ": not found")}
}

func out(s string) action.Result { return action.Result{Stdout: []byte(s)} }

var watchNow = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

func watchOpts(t *testing.T, e action.Executor) Options {
	if e == nil {
		e = toolExec{}
	}
	old := diskSpace
	diskSpace = func(string) (uint64, uint64, bool) { return 1000e9, 500e9, true }
	t.Cleanup(func() { diskSpace = old })
	return Options{Dir: t.TempDir(), Exec: e, Now: func() time.Time { return watchNow }}
}

func kinds(r WatchResult) string {
	var k []string
	for _, f := range r.Findings {
		k = append(k, f.Kind+":"+f.Level.String())
	}
	return strings.Join(k, " ")
}

// unix is the time ago before the test's now, as Unix seconds.
func unix(ago time.Duration) string { return strconv.FormatInt(watchNow.Add(-ago).Unix(), 10) }

func facts(r WatchResult) string { return strings.Join(r.Facts, "\n") }

func TestPathWatch(t *testing.T) {
	o := watchOpts(t, nil)
	dir := t.TempDir()
	// Not there, and there but empty (a mount point with no drive).
	if r := Look(o, Watch{Name: "b", Kind: "path", Target: filepath.Join(dir, "gone", "x")}); kinds(r) != "unreachable:problem" || !strings.Contains(r.Findings[0].Evidence[0], dir) {
		t.Errorf("missing: %+v", r)
	}
	if r := Look(o, Watch{Name: "b", Kind: "path", Target: dir, MaxAge: "1d"}); kinds(r) != "unreachable:problem" {
		t.Errorf("empty: %+v", r)
	}
	// Fresh, then stale, then long stale.
	file := filepath.Join(dir, "a", "b", "backup.tar")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	set := func(age time.Duration) {
		at := watchNow.Add(-age)
		for _, p := range []string{file, filepath.Dir(file), filepath.Dir(filepath.Dir(file))} {
			if err := os.Chtimes(p, at, at); err != nil {
				t.Fatal(err)
			}
		}
	}
	w := Watch{Name: "b", Kind: "path", Target: dir, MaxAge: "1d"}
	set(3 * time.Hour)
	r := Look(o, w)
	if kinds(r) != "" || !strings.Contains(facts(r), "3 hours ago") || !strings.Contains(facts(r), "% full") {
		t.Errorf("fresh: %s / %s", kinds(r), facts(r))
	}
	set(30 * time.Hour)
	if r := Look(o, w); kinds(r) != "stale:warning" {
		t.Errorf("stale: %s", kinds(r))
	}
	set(72 * time.Hour)
	if r := Look(o, w); kinds(r) != "stale:problem" || !strings.Contains(r.Findings[0].Says, "3 days") {
		t.Errorf("long stale: %+v", r.Findings)
	}
}

func TestCommandAndPluginWatches(t *testing.T) {
	o := watchOpts(t, toolExec{
		"last-backup": out(unix(80*time.Minute) + "\n"),
		"words":       out("yesterday\n"),
		"ok":          out("OK: all monitored datasets have fresh snapshots|age=3\n"),
		"warn":        {Exit: 1, Stdout: []byte("WARN: tank/home newest snapshot is 3h old\n")},
		"crit":        {Exit: 2, Stdout: []byte("CRIT: tank is DEGRADED\n")},
		"odd":         {Exit: 3, Stdout: []byte("UNKNOWN\n")},
	})
	if r := Look(o, Watch{Kind: "command", Target: "last-backup --json", MaxAge: "1h"}); kinds(r) != "stale:warning" || r.Newest != watchNow.Add(-80*time.Minute) {
		t.Errorf("command: %+v", r)
	}
	if r := Look(o, Watch{Kind: "command", Target: "words"}); kinds(r) != "unchecked:warning" {
		t.Errorf("not a time: %+v", r)
	}
	for target, want := range map[string]string{"ok": "", "warn": "unhealthy:warning", "crit": "unhealthy:problem", "odd": "unchecked:warning", "absent": "unchecked:warning"} {
		r := Look(o, Watch{Kind: "plugin", Target: target})
		if kinds(r) != want {
			t.Errorf("plugin %s: %s, want %s", target, kinds(r), want)
		}
		if target == "ok" && facts(r) != "ok says: OK: all monitored datasets have fresh snapshots" {
			t.Errorf("the plugin's line: %q", facts(r))
		}
	}
}

func TestSnapshotWatches(t *testing.T) {
	gib := "1073741824"
	o := watchOpts(t, toolExec{
		"zpool": out("tank\t" + gib + "0\t" + gib + "\t85\tDEGRADED\n"),
		"zfs":   out("tank/home@autosnap_1\t" + unix(5*time.Hour) + "\ntank/home@autosnap_2\t" + unix(140*time.Minute) + "\n"),
		"btrfs": out("ID 260 gen 41 cgen 40 top level 5 otime 2026-12-06 23:00:01 path .snapshots/7/snapshot\nID 261 gen 44 cgen 43 top level 5 otime 2026-12-07 00:00:01 path .snapshots/8/snapshot\n"),
		"lvs":   out(`{"report":[{"lv":[{"lv_name":"root","vg_name":"vg","origin":"","snap_percent":"","lv_time":"2026-01-01 00:00:00 +0000"},{"lv_name":"snap","vg_name":"vg","origin":"root","snap_percent":"96.20","lv_time":"2026-12-07 02:00:00 +0000"}]}]}`),
	})
	z := Look(o, Watch{Kind: "zfs", Target: "tank/home", MaxAge: "1h"})
	if kinds(z) != "unhealthy:problem stale:problem full:warning" || !strings.Contains(facts(z), "2 snapshots") || !strings.Contains(facts(z), "autosnap_2") {
		t.Errorf("zfs: %s\n%s", kinds(z), facts(z))
	}
	b := Look(o, Watch{Kind: "btrfs", Target: "/"})
	if !strings.Contains(facts(b), "2 snapshots") || b.Newest.IsZero() {
		t.Errorf("btrfs: %s", facts(b))
	}
	l := Look(o, Watch{Kind: "lvm"})
	if kinds(l) != "full:problem" || !strings.Contains(facts(l), "vg/snap of root: 96% full") {
		t.Errorf("lvm: %s\n%s", kinds(l), facts(l))
	}
	// Without root, it says so instead of saying all is well.
	o.Exec = toolExec{"btrfs": {Exit: 1, Stderr: []byte("ERROR: can't perform the search: Operation not permitted\n")}}
	if r := Look(o, Watch{Kind: "btrfs", Target: "/"}); !strings.Contains(kinds(r), "unchecked:warning") || !strings.Contains(strings.Join(r.Findings[len(r.Findings)-1].Evidence, " "), "needs root") {
		t.Errorf("no root: %+v", r.Findings)
	}
}

func TestWatchesJoinTheReportAndTheCheck(t *testing.T) {
	o := watchOpts(t, toolExec{"crit": {Exit: 2, Stdout: []byte("CRIT: pool is DEGRADED\n")}, "fine": out("OK\n")})
	var buf strings.Builder
	o.Stdout, o.Stderr = &buf, &buf
	if code := Main([]string{"watch"}, o); code != 0 || !strings.Contains(buf.String(), "path") || !strings.Contains(buf.String(), "zfs") {
		t.Fatalf("the kinds are not listed: %s", buf.String())
	}
	if code := Main([]string{"watch", "plugin", "crit", "--name", "pool"}, o); code != 0 {
		t.Fatal(buf.String())
	}
	if code := Main([]string{"watch", "plugin", "fine", "--name", "fine"}, o); code != 0 {
		t.Fatal(buf.String())
	}
	if code := Main([]string{"watch", "nonsense", "x"}, o); code != 1 {
		t.Error("an unknown kind was taken")
	}
	rep := WithWatches(o, jobhealth.Report{Statuses: []jobhealth.Status{{Job: "pool", State: "fine"}}})
	if len(rep.Statuses) != 2 || rep.Statuses[0].Job != "pool" || rep.Statuses[0].State != Unhealthy || rep.Statuses[0].Level != jobhealth.Problem {
		t.Fatalf("statuses: %+v", rep.Statuses)
	}
	if rep.Statuses[1].Job != "fine" || rep.Statuses[1].State != "fine" || len(rep.Findings) != 1 {
		t.Fatalf("the fine watch: %+v %+v", rep.Statuses[1], rep.Findings)
	}
	// The check looks again, and a problem is its exit code and an alert.
	buf.Reset()
	if code := Main([]string{"check"}, o); code != 1 || !strings.Contains(buf.String(), "DEGRADED") {
		t.Fatalf("check: %d %s", code, buf.String())
	}
	if code := Main([]string{"unwatch", "pool"}, o); code != 0 {
		t.Fatal(buf.String())
	}
	if _, ok := WatchResultOf(o, "pool"); ok {
		t.Error("the result outlived the watch")
	}
}

func TestParseAge(t *testing.T) {
	for in, want := range map[string]time.Duration{"90m": 90 * time.Minute, "26h": 26 * time.Hour, "8d": 8 * 24 * time.Hour, "2w": 14 * 24 * time.Hour} {
		if got, err := ParseAge(in); err != nil || got != want {
			t.Errorf("%s: %v %v", in, got, err)
		}
	}
	for _, in := range []string{"", "d", "5", "5y", "-1d"} {
		if _, err := ParseAge(in); err == nil {
			t.Errorf("%q read as an age", in)
		}
	}
}
