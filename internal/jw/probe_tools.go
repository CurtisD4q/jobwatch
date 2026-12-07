package jw

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	jobhealth "github.com/CurtisD4q/min-jobhealth"
)

// Asking a backup tool what it holds.
//
// Where a tool can list its own backups, its answer is better than the
// files': it knows a backup from a prune, and it reaches a repository on
// another machine. jobwatch keeps no password. The tool is run as it is
// set up for the account the check runs as (its environment and its own
// configuration), so a watch that needs a password jobwatch was not given
// says so and judges nothing. Each is asked in a way that does not write
// to the repository.

func init() {
	watchKinds["restic"] = watchKind{Target: "the repository, as restic's -r takes it (empty uses RESTIC_REPOSITORY)", What: "restic's own list of snapshots, for a repository anywhere; uses restic's environment for the password", probe: probeRestic}
	watchKinds["borg"] = watchKind{Target: "the repository, as borg takes it (empty uses BORG_REPO)", What: "Borg's own list of archives, for a repository anywhere; uses Borg's environment for the passphrase", probe: probeBorg}
	watchKinds["kopia"] = watchKind{Target: "", What: "Kopia's own list of snapshots, for the repository this account is connected to", probe: probeKopia}
	watchKinds["snapper"] = watchKind{Target: "optional: a Snapper configuration (none is root)", What: "Snapper's snapshots, and whether its cleanup is on", probe: probeSnapper}
	watchKinds["timeshift"] = watchKind{Target: "optional: where its snapshots are, when not in the usual place", What: "Timeshift's snapshots and whether a schedule is on", probe: probeTimeshift}
	watchKinds["dejadup"] = watchKind{Target: "", What: "Déjà Dup (GNOME Backups): when it last finished, and whether its last attempt did", probe: probeDejaDup}
}

func itoa(n int) string { return strconv.Itoa(n) }

// whyNot turns a tool's refusal into the thing to do about it.
func whyNot(tool string, err error) []string {
	msg := err.Error()
	low := strings.ToLower(msg)
	out := []string{msg}
	switch {
	case strings.Contains(low, "could not be run"):
		out = append(out, tool+" is not installed for the account the check runs as")
	case strings.Contains(low, "password") || strings.Contains(low, "passphrase") || strings.Contains(low, "wrong key") || strings.Contains(low, "stdin") || strings.Contains(low, "getpass") || strings.Contains(low, "terminal"):
		out = append(out, "jobwatch keeps no password: give "+tool+" its own way to get it (a password file or command in its environment) where the check runs")
	}
	return out
}

func probeRestic(o Options, w Watch, r *WatchResult) {
	argv := []string{"restic"}
	if w.Target != "" {
		argv = append(argv, "-r", expandHome(w.Target))
	}
	// --no-lock: restic otherwise writes a lock file to list snapshots.
	out, err := runProbe(o, append(argv, "snapshots", "--json", "--no-lock")...)
	if err != nil {
		r.find(Unchecked, jobhealth.Warn, "restic could not list the snapshots", whyNot("restic", err)...)
		return
	}
	var snaps []struct {
		Time  time.Time `json:"time"`
		Host  string    `json:"hostname"`
		Paths []string  `json:"paths"`
	}
	if err := json.Unmarshal([]byte(out), &snaps); err != nil {
		r.find(Unchecked, jobhealth.Warn, "What restic said could not be read", err.Error())
		return
	}
	if len(snaps) == 0 {
		r.fact("No snapshots")
		return
	}
	last := snaps[0]
	for _, s := range snaps {
		if s.Time.After(last.Time) {
			last = s
		}
	}
	r.saw(last.Time)
	r.fact("%d snapshot%s, the newest %s", len(snaps), plural(len(snaps)), agoText(o.now().Sub(last.Time)))
	if len(last.Paths) > 0 {
		r.fact("It holds %s from %s", strings.Join(last.Paths, ", "), last.Host)
	}
	upkeep(o, "restic", r)
}

func probeBorg(o Options, w Watch, r *WatchResult) {
	// --bypass-lock: listing otherwise takes the repository's lock, which
	// is a write to it.
	argv := []string{"borg", "list", "--json", "--bypass-lock"}
	if w.Target != "" {
		argv = append(argv, expandHome(w.Target))
	}
	out, err := runProbe(o, argv...)
	if err != nil {
		r.find(Unchecked, jobhealth.Warn, "Borg could not list the archives", whyNot("borg", err)...)
		return
	}
	var list struct {
		Archives []struct {
			Name string `json:"name"`
			Time string `json:"time"`
		} `json:"archives"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		r.find(Unchecked, jobhealth.Warn, "What Borg said could not be read", err.Error())
		return
	}
	name := ""
	for _, a := range list.Archives {
		if at, ok := readTime(a.Time); ok && !at.Before(r.Newest) {
			r.saw(at)
			name = a.Name
		}
	}
	if len(list.Archives) == 0 || r.Newest.IsZero() {
		r.fact("No archives")
		return
	}
	r.fact("%d archive%s, the newest %s (%s)", len(list.Archives), plural(len(list.Archives)), agoText(o.now().Sub(r.Newest)), name)
	upkeep(o, "borg", r)
}

func probeKopia(o Options, w Watch, r *WatchResult) {
	out, err := runProbe(o, "kopia", "snapshot", "list", "--all", "--json")
	if err != nil {
		r.find(Unchecked, jobhealth.Warn, "Kopia could not list the snapshots", whyNot("kopia", err)...)
		return
	}
	var snaps []struct {
		Start      time.Time `json:"startTime"`
		End        time.Time `json:"endTime"`
		Incomplete string    `json:"incomplete"`
		Source     struct {
			Host string `json:"host"`
			Path string `json:"path"`
		} `json:"source"`
	}
	if err := json.Unmarshal([]byte(out), &snaps); err != nil {
		r.find(Unchecked, jobhealth.Warn, "What Kopia said could not be read", err.Error())
		return
	}
	defer kopiaMaintenance(o, r)
	done, last := 0, -1
	for i, s := range snaps {
		if s.Incomplete != "" {
			continue
		}
		done++
		at := s.End
		if at.IsZero() {
			at = s.Start
		}
		if !at.Before(r.Newest) {
			r.saw(at)
			last = i
		}
	}
	if last < 0 {
		r.fact("No finished snapshots")
		if len(snaps) > 0 {
			r.find(Unhealthy, jobhealth.Warn, "Kopia has only unfinished snapshots", itoa(len(snaps))+" were started and none finished")
		}
		return
	}
	r.fact("%d snapshot%s, the newest %s (%s)", done, plural(done), agoText(o.now().Sub(r.Newest)), snaps[last].Source.Path)
	if n := len(snaps) - done; n > 0 {
		r.fact("%d more did not finish", n)
	}
}

// probeSnapper asks Snapper for its snapshots, and checks the one thing
// that fills a disk without any run failing: snapshots made on a timer
// with the cleanup that should thin them switched off.
func probeSnapper(o Options, w Watch, r *WatchResult) {
	config := w.Target
	if config == "" {
		config = "root"
	}
	// Times in UTC where Snapper can say them so; older ones cannot.
	out, err := runProbe(o, "snapper", "--utc", "--jsonout", "-c", config, "list", "--disable-used-space")
	loc := time.UTC
	if err != nil {
		var err2 error
		if out, err2 = runProbe(o, "snapper", "--jsonout", "-c", config, "list"); err2 != nil {
			r.find(Unchecked, jobhealth.Warn, "Snapper could not list the snapshots", err.Error(), "Snapper answers root, and the accounts named in the configuration's ALLOW_USERS")
			return
		}
		loc = time.Local
	}
	var lists map[string][]struct {
		Number  int    `json:"number"`
		Type    string `json:"type"`
		Date    string `json:"date"`
		Cleanup string `json:"cleanup"`
	}
	if err := json.Unmarshal([]byte(out), &lists); err != nil {
		r.find(Unchecked, jobhealth.Warn, "What Snapper said could not be read", err.Error())
		return
	}
	n, timeline, kept := 0, 0, 0
	for _, list := range lists {
		for _, s := range list {
			if s.Number == 0 { // the running system, not a snapshot
				continue
			}
			n++
			switch s.Cleanup {
			case "timeline":
				timeline++
			case "":
				kept++
			}
			for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339, "2006-01-02T15:04:05"} {
				if at, err := time.ParseInLocation(layout, s.Date, loc); err == nil {
					r.saw(at)
					break
				}
			}
		}
	}
	if n == 0 {
		r.fact("No snapshots in %s", config)
	} else {
		r.fact("%d snapshot%s in %s, the newest %s", n, plural(n), config, agoText(o.now().Sub(r.Newest)))
		if kept > 0 {
			r.fact("%d of them no cleanup will ever remove", kept)
		}
	}
	making := unitEnabled(o, "snapper-timeline.timer") || isFile(filepath.Join(o.etc(), "cron.hourly", "snapper"))
	cleaning := unitEnabled(o, "snapper-cleanup.timer") || isFile(filepath.Join(o.etc(), "cron.daily", "snapper"))
	if making && !cleaning {
		r.find(Unhealthy, jobhealth.Warn, "Snapper makes snapshots on a timer, and its cleanup is off",
			"Nothing thins them out, so they will fill the disk", "snapper-cleanup.timer is not enabled, and there is no /etc/cron.daily/snapper")
	}
}

// unitEnabled reports whether a system unit is enabled.
func unitEnabled(o Options, unit string) bool {
	out, _ := runProbe(o, "systemctl", "is-enabled", unit)
	return strings.TrimSpace(out) == "enabled"
}

// probeTimeshift reads Timeshift's settings and its snapshots.
func probeTimeshift(o Options, w Watch, r *WatchResult) {
	for _, conf := range []string{filepath.Join(o.etc(), "timeshift", "timeshift.json"), filepath.Join(o.etc(), "timeshift.json")} {
		b, err := os.ReadFile(conf)
		if err != nil {
			continue
		}
		var c map[string]any
		if json.Unmarshal(b, &c) != nil {
			break
		}
		var on []string
		for _, level := range []string{"boot", "hourly", "daily", "weekly", "monthly"} {
			if v, _ := c["schedule_"+level].(string); v == "true" {
				on = append(on, level)
			}
		}
		if len(on) == 0 {
			r.fact("No schedule is on: Timeshift makes a snapshot only when asked")
		} else {
			r.fact("Scheduled: %s", strings.Join(on, ", "))
		}
		break
	}
	dirs := []string{"/timeshift/snapshots", "/run/timeshift/backup/timeshift/snapshots", "/timeshift-btrfs/snapshots", "/run/timeshift/backup/timeshift-btrfs/snapshots"}
	if w.Target != "" {
		dirs = []string{expandHome(w.Target)}
	}
	for _, dir := range dirs {
		if _, err := os.ReadDir(dir); err != nil {
			if os.IsPermission(err) {
				r.find(Unchecked, jobhealth.Warn, "This account may not read "+dir, "Timeshift's snapshots belong to root: run the check as root to look here")
				return
			}
			continue
		}
		if readTimeshiftDir(o, dir, r) {
			spaceOf(dir, r)
			return
		}
		if w.Target != "" || len(dirs) == 1 {
			break
		}
	}
	if w.Target != "" {
		r.find(Unreachable, jobhealth.Problem, "There are no Timeshift snapshots in "+w.Target, "If they are on another drive, it is not mounted")
		return
	}
	r.find(Unreachable, jobhealth.Warn, "Timeshift's snapshots were not found", "Looked in /timeshift/snapshots and where Timeshift mounts its drive, /run/timeshift/backup",
		"Timeshift mounts its drive only while it works: give the watch the folder where the drive is mounted")
}

// probeDejaDup reads what Déjà Dup remembers of itself: when a backup
// last finished and when it last tried. It schedules itself inside the
// desktop session, so there is no run to record and no timer to follow.
func probeDejaDup(o Options, w Watch, r *WatchResult) {
	get := func(key string) string {
		if out, err := runProbe(o, "gsettings", "get", "org.gnome.DejaDup", key); err == nil {
			return strings.Trim(strings.TrimSpace(out), "'\"")
		}
		return ""
	}
	last, tried, periodic, period := get("last-backup"), get("last-run"), get("periodic"), get("periodic-period")
	if last == "" && tried == "" {
		// The Flatpak keeps its settings in a file of its own.
		if home, err := os.UserHomeDir(); err == nil {
			if b, err := os.ReadFile(filepath.Join(home, ".var/app/org.gnome.DejaDup/config/glib-2.0/settings/keyfile")); err == nil {
				kv := map[string]string{}
				for _, line := range strings.Split(string(b), "\n") {
					if k, v, ok := strings.Cut(line, "="); ok {
						kv[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), "'\"")
					}
				}
				last, tried, periodic, period = kv["last-backup"], kv["last-run"], kv["periodic"], kv["periodic-period"]
			}
		}
	}
	lastAt, ok := readTime(last)
	triedAt, okTried := readTime(tried)
	if !ok && !okTried {
		r.find(Unchecked, jobhealth.Warn, "Déjà Dup has no record of a backup for this account", "It keeps its record per account, in that account's desktop settings: run the check as the account that uses it")
		return
	}
	if ok {
		r.saw(lastAt)
		r.fact("The last backup finished %s", agoText(o.now().Sub(lastAt)))
	} else {
		r.fact("No backup has finished yet")
	}
	if okTried && triedAt.Sub(lastAt) > time.Minute {
		r.find(Unhealthy, jobhealth.Warn, "Déjà Dup's last attempt did not finish", "It last tried "+agoText(o.now().Sub(triedAt)), "Open Backups to see what it said")
	}
	days, _ := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(period, "uint32")))
	switch {
	case periodic != "true":
		r.fact("Automatic backups are off")
	case days > 0:
		r.fact("It backs up every %d day%s, while you are logged in", days, plural(days))
		if w.MaxAge == "" { // its own schedule says how old is too old
			r.wantAge = time.Duration(days)*24*time.Hour + 12*time.Hour
		}
	}
}
