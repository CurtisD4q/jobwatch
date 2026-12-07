package jw

import (
	"strings"
	"testing"
	"time"

	loom "github.com/CurtisD4q/min-loom"
)

// job adds a followed cron job with runs ending ok at the given ages.
func job(t *testing.T, o Options, name, command string, ok bool, ages ...time.Duration) {
	t.Helper()
	fs, _ := LoadFollowed(o)
	if err := saveFollowed(o, append(fs, Followed{Name: name, Kind: "cron", As: "root", Command: command})); err != nil {
		t.Fatal(err)
	}
	var runs []loom.Run
	for _, a := range ages {
		start := watchNow.Add(-a)
		runs = append(runs, loom.Run{Start: start, End: start.Add(time.Minute), OK: ok})
	}
	if err := o.book().ReplaceImport(name, runs); err != nil {
		t.Fatal(err)
	}
}

func TestClassify(t *testing.T) {
	for _, c := range []struct {
		tool, cmd string
		want      string
	}{
		{"restic", "restic backup /home", "backup"},
		{"restic", "/usr/bin/restic -r /srv/r check --read-data-subset 5%", "check"},
		{"restic", "restic forget --keep-daily 7 --prune", "forget prune"},
		{"restic", "restic forget --keep-daily 7", "forget"},
		{"restic", "resticprofile home.check", "check"},
		{"restic", "restic-check.service", "check"},
		{"borg", "borgmatic --verbosity 1", "backup check prune compact"},
		{"borg", "borgmatic.service", "backup check prune compact"},
		{"borg", "borgmatic create --stats", "backup"},
		{"borg", "borg prune --keep-daily 7 ::", "prune"},
		{"borg", "borg compact /srv/b", "compact"},
		{"borg", "restic backup", ""},
	} {
		j, ok := classify(c.tool, c.cmd)
		var got []string
		for _, x := range []struct {
			on   bool
			name string
		}{{j.backup, "backup"}, {j.check, "check"}, {j.forget, "forget"}, {j.prune, "prune"}, {j.compact, "compact"}} {
			if x.on {
				got = append(got, x.name)
			}
		}
		if !ok {
			got = nil
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s %q: %v, want %q", c.tool, c.cmd, got, c.want)
		}
	}
}

func TestUpkeepOfResticAndBorg(t *testing.T) {
	d := 24 * time.Hour
	o := watchOpts(t, nil)
	r := WatchResult{}
	upkeep(o, "restic", &r)
	if kinds(r) != "" || !strings.Contains(facts(r), "sees no job that runs restic") {
		t.Errorf("no jobs: %s / %s", kinds(r), facts(r))
	}
	// Backups, and snapshots forgotten but never pruned or checked.
	job(t, o, "home", "restic backup /home", true, d, 2*d)
	job(t, o, "thin", "restic forget --keep-daily 7", true, d)
	r = WatchResult{}
	upkeep(o, "restic", &r)
	if kinds(r) != "unverified:warning unpruned:warning" {
		t.Fatalf("restic: %s", kinds(r))
	}
	if !strings.Contains(r.Findings[1].Says, "forgotten and never pruned") || !strings.Contains(strings.Join(r.Findings[0].Evidence, " "), "home, thin") {
		t.Errorf("restic says: %+v", r.Findings)
	}
	// A monthly check that last worked 60 days ago, and a prune.
	job(t, o, "verify", "restic check --read-data-subset 5%", true, 60*d)
	job(t, o, "prune", "restic prune", true, 3*d)
	r = WatchResult{}
	upkeep(o, "restic", &r)
	if kinds(r) != "unverified:warning" || !strings.Contains(r.Findings[0].Says, "last check was 60 days ago") || !strings.Contains(facts(r), "Last prune 3 days ago") {
		t.Errorf("restic later: %s / %+v / %s", kinds(r), r.Findings, facts(r))
	}

	// borgmatic runs it all; Borg by hand that prunes and never compacts.
	b := watchOpts(t, nil)
	job(t, b, "borgmatic", "borgmatic --verbosity 1", true, d)
	r = WatchResult{}
	upkeep(b, "borg", &r)
	if kinds(r) != "" || !strings.Contains(facts(r), "Last check 24 hours ago") {
		t.Errorf("borgmatic: %s / %s", kinds(r), facts(r))
	}
	c := watchOpts(t, nil)
	job(t, c, "nightly", "borg create ::{now} /home", true, d)
	job(t, c, "thin", "borg prune --keep-daily 7", true, d)
	job(t, c, "verify", "borg check", false, 3*d, 2*d)
	r = WatchResult{}
	upkeep(c, "borg", &r)
	if kinds(r) != "unverified:warning uncompacted:warning" || r.Findings[0].Says != "Its check has not once succeeded" {
		t.Errorf("borg by hand: %s / %+v", kinds(r), r.Findings)
	}
}

// As `kopia maintenance info --json` prints it (Kopia's MaintenanceInfo).
func TestKopiaMaintenance(t *testing.T) {
	at := func(d time.Duration) string { return watchNow.Add(-d).Format(time.RFC3339Nano) }
	info := func(enabled string, gcAge time.Duration, failed bool) string {
		runs := `"cleanup-logs":[{"start":"` + at(time.Hour) + `","end":"` + at(time.Hour) + `","success":true}]`
		if gcAge > 0 {
			runs += `,"snapshot-gc":[{"start":"` + at(gcAge+time.Minute) + `","end":"` + at(gcAge) + `","success":true}]`
		}
		if failed {
			runs += `,"full-delete-blobs":[{"start":"` + at(2*time.Hour) + `","end":"` + at(2*time.Hour) + `","error":"unable to delete blob: permission denied"}]`
		}
		return `{"owner":"me@backup-host","quick":{"enabled":true,"interval":3600000000000},"full":{"enabled":` + enabled + `,"interval":86400000000000},` +
			`"logRetention":{"maxCount":10000,"maxAge":2592000000000000,"maxTotalSize":1073741824},"extendObjectLocks":false,"listParallelism":0,` +
			`"schedule":{"nextFullMaintenance":"` + at(-time.Hour) + `","nextQuickMaintenance":"` + at(-time.Hour) + `","runs":{` + runs + `}}}`
	}
	look := func(js string) WatchResult {
		o := watchOpts(t, toolExec{"kopia maintenance info --json": out(js), "kopia": out("[]")})
		return Look(o, Watch{Kind: "kopia"})
	}
	if r := look(info("true", 5*time.Hour, false)); kinds(r) != "" || !strings.Contains(facts(r), "Full maintenance last ran 5 hours ago") || !strings.Contains(facts(r), "run by me@backup-host") {
		t.Errorf("fine: %s / %s", kinds(r), facts(r))
	}
	if r := look(info("true", 9*24*time.Hour, true)); kinds(r) != "unpruned:warning unhealthy:warning" || !strings.Contains(r.Findings[1].Evidence[0], "permission denied") {
		t.Errorf("old and failing: %s / %+v", kinds(r), r.Findings)
	}
	if r := look(info("true", 0, false)); kinds(r) != "unpruned:warning" || !strings.Contains(r.Findings[0].Says, "has not once run") {
		t.Errorf("never: %+v", r.Findings)
	}
	if r := look(info("false", 0, false)); kinds(r) != "unpruned:warning" || !strings.Contains(r.Findings[0].Says, "switched off") {
		t.Errorf("off: %+v", r.Findings)
	}
}
