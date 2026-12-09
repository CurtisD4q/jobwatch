package jw

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	jobhealth "github.com/CurtisD4q/min-jobhealth"
)

// tree makes files under root, each as old as given. A folder made on the
// way and not named is made old, so the real clock never decides what is
// newest: the tests' now is fixed, and the machine's clock moves on.
func tree(t *testing.T, root string, files map[string]time.Duration) {
	t.Helper()
	defer func() {
		old := watchNow.Add(-10000 * time.Hour)
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil || !d.IsDir() || p == root {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			if _, named := files[filepath.ToSlash(rel)+"/"]; !named {
				_ = os.Chtimes(p, old, old)
			}
			return nil
		})
	}()
	// Folders last, so making a file in one does not move its time.
	var rels []string
	for rel := range files {
		rels = append(rels, rel)
	}
	sort.Slice(rels, func(i, j int) bool {
		di, dj := strings.HasSuffix(rels[i], "/"), strings.HasSuffix(rels[j], "/")
		if di != dj {
			return dj
		}
		return rels[i] > rels[j]
	})
	for _, rel := range rels {
		age := files[rel]
		p := filepath.Join(root, rel)
		if strings.HasSuffix(rel, "/") {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
		} else {
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		at := watchNow.Add(-age)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
}

// Each repository is laid out as its tool lays it out (restic 0.16, Borg
// 1.2 and duplicity 2 made the ones these were copied from).
func TestRepositoriesAreReadFromTheirFiles(t *testing.T) {
	o := watchOpts(t, nil)
	look := func(files map[string]time.Duration) WatchResult {
		dir := t.TempDir()
		tree(t, dir, files)
		return Look(o, Watch{Name: "r", Kind: "path", Target: dir, MaxAge: "1d"})
	}
	h := time.Hour

	restic := look(map[string]time.Duration{"config": 900 * h, "keys/k": 900 * h, "data/ab/abcd": 2 * h, "index/i": 2 * h,
		"snapshots/b7d8": 26 * h, "snapshots/0f1e": 2 * h, "locks/old": 5 * h})
	if !strings.Contains(facts(restic), "A restic repository: 2 snapshots, the newest 2 hours ago") || kinds(restic) != "locked:warning" {
		t.Errorf("restic: %s / %s", facts(restic), kinds(restic))
	}

	borg := look(map[string]time.Duration{"README": 900 * h, "config": 900 * h, "data/0/1": 80 * h, "data/0/9": 30 * h, "hints.9": 30 * h, "lock.exclusive/": 20 * h})
	if strings.Contains(facts(borg), "Borg") { // README has to say so
		t.Errorf("a folder with a README was taken for Borg: %s", facts(borg))
	}
	dir := t.TempDir()
	tree(t, dir, map[string]time.Duration{"config": 900 * h, "data/0/1": 80 * h, "data/0/9": 30 * h, "lock.exclusive/": 20 * h})
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte("This is a Borg Backup repository.\nSee https://borgbackup.readthedocs.io/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	at := watchNow.Add(-20 * h)
	if err := os.Chtimes(filepath.Join(dir, "lock.exclusive"), at, at); err != nil {
		t.Fatal(err)
	}
	borg = Look(o, Watch{Name: "b", Kind: "path", Target: dir, MaxAge: "1d"})
	if !strings.Contains(facts(borg), "A Borg repository, last written 30 hours ago") || kinds(borg) != "locked:warning stale:warning" {
		t.Errorf("borg: %s / %s", facts(borg), kinds(borg))
	}

	dup := look(map[string]time.Duration{
		"duplicity-full.20261201T020000Z.manifest": h, "duplicity-full.20261201T020000Z.vol1.difftar.gz": h, "duplicity-full-signatures.20261201T020000Z.sigtar.gz": h,
		"duplicity-inc.20261201T020000Z.to.20261207T020000Z.manifest": h, "duplicity-inc.20261201T020000Z.to.20261207T020000Z.vol1.difftar.gz": h})
	if !strings.Contains(facts(dup), "1 full and 1 incremental, the newest 10 hours ago") || !strings.Contains(facts(dup), "last full backup was 6 days ago") || kinds(dup) != "" {
		t.Errorf("duplicity: %s / %s", facts(dup), kinds(dup))
	}

	rdiff := look(map[string]time.Duration{"file": 50 * h, "rdiff-backup-data/current_mirror.2026-12-05T02:00:00Z.data": 58 * h,
		"rdiff-backup-data/session_statistics.2026-12-05T02:00:00Z.data": 58 * h, "rdiff-backup-data/session_statistics.2026-12-04T02:00:00Z.data": 82 * h})
	if !strings.Contains(facts(rdiff), "An rdiff-backup target: 2 backups kept") || kinds(rdiff) != "stale:problem" {
		t.Errorf("rdiff-backup: %s / %s", facts(rdiff), kinds(rdiff))
	}

	rsnap := look(map[string]time.Duration{"daily.0/": 3 * h, "daily.1/": 27 * h, "weekly.0/": 100 * h, "daily.0/host/etc/hosts": 4000 * h})
	if !strings.Contains(facts(rsnap), "Rotating snapshots (daily 2, weekly 1), the newest 3 hours ago") {
		t.Errorf("rsnapshot: %s", facts(rsnap))
	}

	kopia := look(map[string]time.Duration{"kopia.repository.f": 900 * h, "p12/3/abc.f": 5 * h, "xn0_abc.f": 6 * h})
	if !strings.Contains(facts(kopia), "A Kopia repository, last written 5 hours ago") {
		t.Errorf("kopia: %s", facts(kopia))
	}

	stamp := func(age time.Duration) string {
		return watchNow.Add(-age).Local().Format("2006-01-02_15-04-05") + "/info.json"
	}
	ts := look(map[string]time.Duration{"snapshots/" + stamp(4*h): 4 * h, "snapshots/" + stamp(28*h): 28 * h, "snapshots-daily/": h})
	if !strings.Contains(facts(ts), "Timeshift: 2 snapshots, the newest 4 hours ago") {
		t.Errorf("timeshift: %s", facts(ts))
	}

	plain := look(map[string]time.Duration{"photos/a.jpg": 5 * h})
	if !strings.Contains(facts(plain), "Newest: photos/a.jpg, 5 hours ago") {
		t.Errorf("a plain folder: %s", facts(plain))
	}
}

func TestToolsAreAsked(t *testing.T) {
	ago := func(d time.Duration) string { return watchNow.Add(-d).Format(time.RFC3339Nano) }
	e := toolExec{
		// As restic 0.16 and Borg 1.2 print them.
		"restic": out(`[{"time":"` + ago(30*time.Hour) + `","tree":"dab7","paths":["/home"],"hostname":"vm","username":"root","id":"b7d8","short_id":"b7d8"},{"time":"` + ago(6*time.Hour) + `","parent":"b7d8","tree":"dab7","paths":["/home"],"hostname":"vm","id":"0f1e","short_id":"0f1e"}]`),
		"borg":   out(`{"archives":[{"archive":"one","name":"one","start":"` + watchNow.Add(-50*time.Hour).Local().Format("2006-01-02T15:04:05.000000") + `","time":"` + watchNow.Add(-50*time.Hour).Local().Format("2006-01-02T15:04:05.000000") + `"}],"encryption":{"mode":"repokey"},"repository":{"id":"e6","location":"/b"}}`),
		"kopia":  out(`[{"id":"a","source":{"host":"vm","userName":"me","path":"/home/me"},"startTime":"` + ago(3*time.Hour) + `","endTime":"` + ago(2*time.Hour) + `"},{"id":"b","source":{"host":"vm","userName":"me","path":"/home/me"},"startTime":"` + ago(time.Hour) + `","incomplete":"checkpoint"}]`),
	}
	o := watchOpts(t, e)
	if r := Look(o, Watch{Kind: "restic", Target: "sftp:host:/srv/repo", MaxAge: "1d"}); kinds(r) != "" || !strings.Contains(facts(r), "2 snapshots, the newest 6 hours ago") || !strings.Contains(facts(r), "/home from vm") {
		t.Errorf("restic: %s / %s", facts(r), kinds(r))
	}
	if r := Look(o, Watch{Kind: "borg", MaxAge: "1d"}); kinds(r) != "stale:problem" || !strings.Contains(facts(r), "1 archive, the newest 50 hours ago (one)") {
		t.Errorf("borg: %s / %s", facts(r), kinds(r))
	}
	if r := Look(o, Watch{Kind: "kopia"}); !strings.Contains(facts(r), "1 snapshot, the newest 2 hours ago (/home/me)") || !strings.Contains(facts(r), "1 more did not finish") {
		t.Errorf("kopia: %s", facts(r))
	}
	// Without its password the tool says so, and nothing is judged.
	o.Exec = toolExec{"restic": {Exit: 1, Stderr: []byte("Fatal: an empty password is not a password\n")}}
	r := Look(o, Watch{Kind: "restic", MaxAge: "1d"})
	if kinds(r) != "unchecked:warning" || !strings.Contains(strings.Join(r.Findings[0].Evidence, " "), "jobwatch keeps no password") {
		t.Errorf("no password: %+v", r.Findings)
	}
}

func TestSnapperTimeshiftDejaDup(t *testing.T) {
	stamp := func(d time.Duration) string { return watchNow.Add(-d).Format("2006-01-02 15:04:05") }
	snapper := `{"root":[{"subvolume":"/","number":0,"default":false,"active":false,"type":"single","pre-number":null,"date":"","user":"root","used-space":null,"cleanup":"","description":"current","userdata":null},` +
		`{"subvolume":"/","number":41,"type":"single","date":"` + stamp(3*time.Hour) + `","user":"root","cleanup":"timeline","description":"timeline"},` +
		`{"subvolume":"/","number":42,"type":"pre","date":"` + stamp(2*time.Hour) + `","user":"root","cleanup":"number","description":"zypp(zypper)"},` +
		`{"subvolume":"/","number":7,"type":"single","date":"` + stamp(900*time.Hour) + `","user":"root","cleanup":"","description":"before upgrade"}]}`
	e := toolExec{
		"snapper": out(snapper),
		"systemctl is-enabled snapper-timeline.timer":     out("enabled\n"),
		"systemctl is-enabled snapper-cleanup.timer":      {Exit: 1, Stdout: []byte("disabled\n")},
		"gsettings get org.gnome.DejaDup last-backup":     out("'" + watchNow.Add(-9*24*time.Hour).Format(time.RFC3339Nano) + "'\n"),
		"gsettings get org.gnome.DejaDup last-run":        out("'" + watchNow.Add(-2*time.Hour).Format(time.RFC3339Nano) + "'\n"),
		"gsettings get org.gnome.DejaDup periodic":        out("true\n"),
		"gsettings get org.gnome.DejaDup periodic-period": out("7\n"),
	}
	o := watchOpts(t, e)
	o.Etc = t.TempDir()
	s := Look(o, Watch{Kind: "snapper", MaxAge: "1d"})
	if !strings.Contains(facts(s), "3 snapshots in root, the newest 2 hours ago") || !strings.Contains(facts(s), "1 of them no cleanup will ever remove") || kinds(s) != "unhealthy:warning" {
		t.Errorf("snapper: %s / %s", facts(s), kinds(s))
	}
	// A cron setup cleans up without the timer.
	tree(t, o.Etc, map[string]time.Duration{"cron.daily/snapper": time.Hour})
	if s := Look(o, Watch{Kind: "snapper"}); kinds(s) != "" {
		t.Errorf("snapper with cron cleanup: %s", kinds(s))
	}

	d := Look(o, Watch{Kind: "dejadup"})
	if kinds(d) != "unhealthy:warning stale:warning" || !strings.Contains(facts(d), "every 7 days") {
		t.Errorf("deja dup: %s / %s", facts(d), kinds(d))
	}

	dir := t.TempDir()
	tree(t, dir, map[string]time.Duration{watchNow.Add(-5*time.Hour).Local().Format("2006-01-02_15-04-05") + "/info.json": 5 * time.Hour})
	tree(t, o.Etc, map[string]time.Duration{"timeshift/timeshift.json": time.Hour})
	if err := os.WriteFile(filepath.Join(o.Etc, "timeshift", "timeshift.json"), []byte(`{"backup_device_uuid":"x","schedule_monthly":"false","schedule_daily":"true","schedule_boot":"true","count_daily":"5"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	ts := Look(o, Watch{Kind: "timeshift", Target: dir, MaxAge: "1d"})
	if !strings.Contains(facts(ts), "Scheduled: boot, daily") || !strings.Contains(facts(ts), "Timeshift: 1 snapshot, the newest 5 hours ago") || kinds(ts) != "" {
		t.Errorf("timeshift: %s / %s", facts(ts), kinds(ts))
	}
	if gone := Look(o, Watch{Kind: "timeshift", Target: filepath.Join(dir, "nope")}); kinds(gone) != "unreachable:problem" {
		t.Errorf("timeshift, drive gone: %s", kinds(gone))
	}
}

func TestExitMeanings(t *testing.T) {
	for _, c := range []struct {
		cmd  string
		code int
		want string
	}{
		{"restic backup /data", 3, "restic exit 3: the snapshot was made"},
		{"/usr/bin/nice -n 19 /usr/bin/rsync -a /a /b", 24, "rsync exit 24: some files vanished"},
		{"borgmatic --verbosity 1", 1, "borg exit 1: it finished with warnings"},
		{"borg create ::x /", 107, "borg exit 107: a warning"},
		{"rclone sync a b", 9, "rclone exit 9: it ran, and had nothing to copy"},
		{"restic backup /", 137, "restic was stopped by signal 9"},
		{"my-script.sh", 1, ""},
		{"restic backup /", 77, ""},
	} {
		if got := ExitMeaning(c.cmd, c.code); !strings.HasPrefix(got, c.want) || (c.want == "") != (got == "") {
			t.Errorf("%s exit %d: %q, want %q", c.cmd, c.code, got, c.want)
		}
	}
	rep := ExplainExits(jobhealth.Report{Findings: []jobhealth.Finding{{Job: "b", Kind: jobhealth.Failing, Evidence: []string{`Stopped at "Run" (exit 24)`, "Command: rsync -a /a /b"}}}})
	if ev := rep.Findings[0].Evidence; len(ev) != 3 || !strings.HasPrefix(ev[2], "Rsync exit 24") {
		t.Errorf("evidence: %v", ev)
	}
}
