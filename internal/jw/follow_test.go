package jw

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/CurtisD4q/min-tools/action"
)

// sysExec answers journalctl and systemctl from saved output.
type sysExec struct {
	journal map[string]string // by unit, or "cron"
	show    string
	hidden  bool
	calls   []string
}

func (e *sysExec) Run(_ context.Context, p action.Pipeline) action.Result {
	argv := p[0].Argv
	e.calls = append(e.calls, strings.Join(argv, " "))
	switch argv[0] {
	case "journalctl":
		key := "cron"
		for i, a := range argv {
			if a == "-u" {
				key = argv[i+1]
			}
		}
		if e.hidden {
			return action.Result{Stderr: []byte("Hint: You are currently not seeing messages from other users and the system.")}
		}
		return action.Result{Stdout: []byte(e.journal[key])}
	case "systemctl":
		if e.show == "" {
			return action.Result{Exit: 1}
		}
		return action.Result{Stdout: []byte(e.show)}
	}
	return action.Result{}
}

func entry(usec int64, kv ...string) string {
	var b strings.Builder
	b.WriteString(`{"__REALTIME_TIMESTAMP":"` + itoa(usec) + `"`)
	for i := 0; i+1 < len(kv); i += 2 {
		b.WriteString(`,"` + kv[i] + `":"` + kv[i+1] + `"`)
	}
	b.WriteString("}\n")
	return b.String()
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

const t0 = int64(1765065600) * 1e6 // 2025-12-07 00:00:00 UTC

// A oneshot service is "Starting" until it is done, then "Deactivated"
// and "Finished": one run, with its length. The old reader saw none.
func TestJournalJSONReadsOneshot(t *testing.T) {
	text := entry(t0, "UNIT", "sanoid.service", "INVOCATION_ID", "a", "MESSAGE_ID", msgStarting, "MESSAGE", "Starting Snapshot ZFS filesystems...") +
		entry(t0+1e6, "_SYSTEMD_UNIT", "sanoid.service", "MESSAGE", "INFO: taking snapshots...") +
		entry(t0+4e6, "UNIT", "sanoid.service", "INVOCATION_ID", "a", "MESSAGE_ID", msgSuccess, "MESSAGE", "sanoid.service: Deactivated successfully.") +
		entry(t0+4e6, "UNIT", "sanoid.service", "INVOCATION_ID", "a", "MESSAGE_ID", msgStarted, "MESSAGE", "Finished Snapshot ZFS filesystems.") +
		entry(t0+900e6, "UNIT", "sanoid.service", "INVOCATION_ID", "b", "MESSAGE_ID", msgStarting, "MESSAGE", "Starting Snapshot ZFS filesystems...") +
		entry(t0+902e6, "UNIT", "sanoid.service", "INVOCATION_ID", "b", "MESSAGE_ID", msgExit, "EXIT_STATUS", "2", "MESSAGE", "sanoid.service: Main process exited, code=exited, status=2/INVALIDARGUMENT") +
		entry(t0+902e6, "UNIT", "sanoid.service", "INVOCATION_ID", "b", "MESSAGE_ID", msgFailure, "MESSAGE", "sanoid.service: Failed with result 'exit-code'.") +
		entry(t0+902e6, "UNIT", "sanoid.service", "INVOCATION_ID", "b", "MESSAGE_ID", msgFailStart, "MESSAGE", "Failed to start Snapshot ZFS filesystems.")
	runs := ParseJournalJSON(text, "sanoid")
	if len(runs) != 2 {
		t.Fatalf("%d runs, want 2: %+v", len(runs), runs)
	}
	if !runs[0].OK || runs[0].Elapsed != 4 || runs[0].Confidence != "low" {
		t.Errorf("first run: %+v", runs[0])
	}
	if runs[1].OK || runs[1].Elapsed != 2 {
		t.Errorf("the failed run: %+v", runs[1])
	}
}

// A simple service is "Started" at once and runs on; words alone (no
// message ids, as older systemd) read the same. A skipped start is a
// skipped run.
func TestJournalJSONReadsSimpleByWordsAndSkips(t *testing.T) {
	text := entry(t0, "UNIT", "b.service", "MESSAGE", "Started Backup.") +
		entry(t0+5e6, "_SYSTEMD_UNIT", "b.service", "MESSAGE", "Transferred: 1.5 GiB") +
		entry(t0+60e6, "UNIT", "b.service", "MESSAGE", "b.service: Succeeded.") +
		entry(t0+3600e6, "UNIT", "b.service", "MESSAGE_ID", msgSkipped, "MESSAGE", "Backup was skipped because of an unmet condition check (ConditionACPower=true).") +
		entry(t0+7200e6, "UNIT", "b.service", "MESSAGE", "Started Backup.")
	runs := ParseJournalJSON(text, "b")
	if len(runs) != 3 {
		t.Fatalf("%d runs, want 3: %+v", len(runs), runs)
	}
	if !runs[0].OK || runs[0].Elapsed != 60 || runs[0].Bytes != 3<<29 {
		t.Errorf("first: %+v", runs[0])
	}
	if runs[1].Skip == "" {
		t.Errorf("the skipped start is not a skipped run: %+v", runs[1])
	}
	if !runs[2].End.IsZero() {
		t.Errorf("the run still going has an end: %+v", runs[2])
	}
}

func followOpts(t *testing.T, e action.Executor) (Options, *bytes.Buffer) {
	var out bytes.Buffer
	return Options{Dir: t.TempDir(), Exec: e, Stdout: &out, Stderr: &out}, &out
}

// Following reads the unit again on each check, and keeps earlier runs the
// journal no longer has.
func TestFollowTimerKeepsUp(t *testing.T) {
	run := func(at int64) string {
		return entry(at, "UNIT", "snap.service", "MESSAGE", "Starting Snap...") +
			entry(at+2e6, "UNIT", "snap.service", "MESSAGE", "snap.service: Deactivated successfully.")
	}
	e := &sysExec{journal: map[string]string{"snap.service": run(t0)}}
	o, out := followOpts(t, e)
	if code := Main([]string{"follow", "--unit", "snap"}, o); code != 0 || !strings.Contains(out.String(), "1 run so far") {
		t.Fatalf("follow: %d %s", code, out)
	}
	// The journal moves on: the first run has gone, a new one is there.
	e.journal["snap.service"] = run(t0 + 3600e6)
	if p := Refresh(o); len(p) != 0 {
		t.Fatal(p)
	}
	h, _ := o.book().History("snap", 0)
	if len(h) != 2 {
		t.Fatalf("%d runs after the refresh, want 2", len(h))
	}
	out.Reset()
	if Main([]string{"follow"}, o); !strings.Contains(out.String(), "snap  snap.service") {
		t.Errorf("not listed: %s", out)
	}
	if code := Main([]string{"unfollow", "snap"}, o); code != 0 {
		t.Fatal(out)
	}
	if fs, _ := LoadFollowed(o); len(fs) != 0 {
		t.Error("still followed")
	}
	if h, _ := o.book().History("snap", 0); len(h) != 2 {
		t.Error("unfollowing dropped the history")
	}
}

// Where the journal is closed to this account, systemd still says how the
// last run went, and a job nothing can be read of says what is needed.
func TestFollowWithoutTheJournal(t *testing.T) {
	e := &sysExec{hidden: true, show: "Result=exit-code\nExecMainStatus=1\nExecMainStartTimestamp=@1765065600\nExecMainExitTimestamp=@1765065630\n"}
	o, _ := followOpts(t, e)
	n, err := Follow(o, Followed{Kind: "timer", Unit: "borgmatic.service"})
	if err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	h, _ := o.book().History("borgmatic", 0)
	if len(h) != 1 || h[0].OK || h[0].Elapsed != 30 {
		t.Fatalf("%+v", h)
	}
	e.show = ""
	if _, err := Follow(o, Followed{Kind: "timer", Unit: "other.service"}); err == nil || !strings.Contains(err.Error(), "systemd-journal") {
		t.Fatalf("no word on what is needed: %v", err)
	}
	if fs, _ := LoadFollowed(o); len(fs) != 2 {
		t.Error("a job that could not be read yet is not followed")
	}
}

func TestSystemTime(t *testing.T) {
	if when, ok := systemdTime("@1765065600"); !ok || when.Unix() != 1765065600 {
		t.Error(when, ok)
	}
	for _, s := range []string{"", "n/a", "0", "@x"} {
		if _, ok := systemdTime(s); ok {
			t.Errorf("%q read as a time", s)
		}
	}
}

func TestSystemCronAndItsStarts(t *testing.T) {
	etc := t.TempDir()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(etc, "cron.d"), 0o755))
	must(os.MkdirAll(filepath.Join(etc, "cron.hourly"), 0o755))
	must(os.WriteFile(filepath.Join(etc, "crontab"), []byte("SHELL=/bin/sh\n# m h dom mon dow user command\n17 *\t* * *\troot\tcd / && run-parts --report /etc/cron.hourly\n25 6 * * * root test -x /usr/sbin/anacron || { cd / && run-parts --report /etc/cron.daily; }\n"), 0o644))
	must(os.WriteFile(filepath.Join(etc, "cron.d", "timeshift-hourly"), []byte("SHELL=/bin/bash\nMAILTO=\"\"\n\n0 * * * * root timeshift --check --scripted\n"), 0o644))
	must(os.WriteFile(filepath.Join(etc, "cron.d", "old.dpkg-dist"), []byte("0 0 * * * root old\n"), 0o644))
	must(os.WriteFile(filepath.Join(etc, "cron.d", "boot"), []byte("@reboot root sleep 10m && timeshift --create --scripted --tags B\n"), 0o644))
	must(os.WriteFile(filepath.Join(etc, "cron.hourly", "snapper"), []byte("#!/bin/sh\n"), 0o755))
	must(os.WriteFile(filepath.Join(etc, "cron.hourly", "notes.txt"), []byte("x"), 0o755))
	lines := SystemCron(Options{Etc: etc})
	if len(lines) != 4 {
		t.Fatalf("%d lines, want 4: %+v", len(lines), lines)
	}
	by := map[string]SystemCronLine{}
	for _, l := range lines {
		by[l.Command] = l
	}
	ts := by["timeshift --check --scripted"]
	if ts.File != "/etc/cron.d/timeshift-hourly" || ts.As != "root" || ts.Schedule != "0 * * * *" {
		t.Errorf("timeshift: %+v", ts)
	}
	if b := by["sleep 10m && timeshift --create --scripted --tags B"]; b.Schedule != "@reboot" {
		t.Errorf("the @reboot line: %+v", b)
	}
	if h := by["cd / && run-parts --report /etc/cron.hourly"]; len(h.Scripts) != 1 || h.Scripts[0] != "snapper" || h.Anacron {
		t.Errorf("cron.hourly: %+v", h)
	}
	if d := by["test -x /usr/sbin/anacron || { cd / && run-parts --report /etc/cron.daily; }"]; !d.Anacron {
		t.Errorf("the anacron line is not marked: %+v", d)
	}

	f := Followed{Name: "timeshift", Kind: "cron", As: "root", Command: ts.Command}
	journal := entry(t0, "SYSLOG_IDENTIFIER", "CRON", "MESSAGE", "(root) CMD (timeshift --check --scripted)") +
		entry(t0+1e6, "SYSLOG_IDENTIFIER", "CRON", "MESSAGE", "(root) CMD (cd / && run-parts --report /etc/cron.hourly)") +
		entry(t0+2e6, "SYSLOG_IDENTIFIER", "CRON", "MESSAGE", "(me) CMD (timeshift --check --scripted)") +
		entry(t0+3600e6, "SYSLOG_IDENTIFIER", "CRON", "MESSAGE", "(root) CMD (timeshift --check --scripted)") +
		entry(t0+3601e6, "SYSLOG_IDENTIFIER", "CRON", "MESSAGE", "pam_unix(cron:session): session opened for user root")
	e := &sysExec{journal: map[string]string{"cron": journal}}
	o, _ := followOpts(t, e)
	if n, err := Follow(o, f); err != nil || n != 2 {
		t.Fatalf("%d %v", n, err)
	}
	e.hidden = true
	if p := Refresh(o); len(p) != 1 || !strings.Contains(p[0], "timeshift: ") {
		t.Errorf("a closed journal is not said: %v", p)
	}
}
