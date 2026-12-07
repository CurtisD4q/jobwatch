package jw

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	jobhealth "github.com/CurtisD4q/min-jobhealth"
)

// Backup repositories on disk, read without their passwords.
//
// A deduplicating backup tool keeps its repository in a layout of its
// own, and what it holds is encrypted. When it last wrote, how many
// backups it holds and whether a lock was left behind can still be told
// from the files: their names, their times and where they are. A path
// watch on such a folder is read this way, so it serves whatever runs
// the tool (borgmatic, Vorta, Pika Backup, resticprofile, autorestic,
// Backrest, Déjà Dup, a script). Nothing is opened for writing, and no
// lock is taken or removed.

func init() {
	placeReaders = append(placeReaders, readRestic, readBorg, readKopia, readDuplicity, readRdiff, readTimeshiftDir, readRotating)
}

const Locked = "locked" // a lock was left on the repository

func isDir(p string) bool  { i, err := os.Stat(p); return err == nil && i.IsDir() }
func isFile(p string) bool { i, err := os.Stat(p); return err == nil && !i.IsDir() }

// newestIn is the newest file directly in dir, and how many there are.
func newestIn(dir string) (at time.Time, n int) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || e.IsDir() {
			continue
		}
		n++
		if info.ModTime().After(at) {
			at = info.ModTime()
		}
	}
	return at, n
}

// readRestic reads a restic repository: each file in snapshots/ is one
// snapshot, written when it was made.
func readRestic(o Options, path string, r *WatchResult) bool {
	if !isFile(filepath.Join(path, "config")) || !isDir(filepath.Join(path, "snapshots")) || !isDir(filepath.Join(path, "keys")) || !isDir(filepath.Join(path, "locks")) {
		return false
	}
	at, n := newestIn(filepath.Join(path, "snapshots"))
	if n == 0 {
		r.fact("A restic repository with no snapshots yet")
	} else {
		r.saw(at)
		r.fact("A restic repository: %d snapshot%s, the newest %s", n, plural(n), agoText(o.now().Sub(at)))
	}
	// restic renews its lock every few minutes while it works, so one an
	// hour old belongs to nothing that is still running.
	if lock, locks := newestIn(filepath.Join(path, "locks")); locks > 0 && o.now().Sub(lock) > time.Hour {
		r.find(Locked, jobhealth.Warn, "A lock was left on the repository "+agoText(o.now().Sub(lock)),
			"Some restic commands wait or refuse while it is there", "restic unlock removes a lock nothing holds. jobwatch never does")
	}
	if n > 0 {
		upkeep(o, "restic", r)
	}
	return true
}

// readBorg reads a Borg repository (version 1): its segments are in
// data/, the newest written by the last backup, prune or compact.
func readBorg(o Options, path string, r *WatchResult) bool {
	b, err := os.ReadFile(filepath.Join(path, "README"))
	if err != nil || !strings.Contains(string(b), "Borg Backup repository") {
		return false
	}
	_, at, n, _ := newestFileUnder(filepath.Join(path, "data"))
	if n == 0 {
		r.fact("A Borg repository with nothing in it yet")
	} else {
		r.saw(at)
		r.fact("A Borg repository, last written %s", agoText(o.now().Sub(at)))
		r.fact("That is its last backup, prune or compact: without its key jobwatch cannot tell which")
	}
	// Borg holds its lock for as long as it works, which can be hours.
	if info, err := os.Stat(filepath.Join(path, "lock.exclusive")); err == nil && o.now().Sub(info.ModTime()) > 12*time.Hour {
		r.find(Locked, jobhealth.Warn, "A lock was left on the repository "+agoText(o.now().Sub(info.ModTime())),
			"Borg refuses to run while it is there", "borg break-lock removes a lock nothing holds. jobwatch never does")
	}
	if n > 0 {
		upkeep(o, "borg", r)
	}
	return true
}

// readKopia reads a Kopia repository kept in a folder.
func readKopia(o Options, path string, r *WatchResult) bool {
	if !isFile(filepath.Join(path, "kopia.repository.f")) {
		return false
	}
	_, at, n, _ := newestFileUnder(path)
	if n > 0 {
		r.saw(at)
		r.fact("A Kopia repository, last written %s", agoText(o.now().Sub(at)))
		r.fact("That is its last snapshot or maintenance: a kopia watch asks Kopia which")
	}
	return true
}

var duplicityName = regexp.MustCompile(`^duplicity-(full|inc|new)[-.].*?(\d{8}T\d{6}Z)\.(manifest|vol\d+\.difftar|sigtar)`)

// readDuplicity reads a duplicity target (Déjà Dup's older backups, duply):
// every file's name carries the time of the backup it belongs to.
func readDuplicity(o Options, path string, r *WatchResult) bool {
	entries, _ := os.ReadDir(path)
	full, inc := map[string]bool{}, map[string]bool{}
	var lastFull time.Time
	for _, e := range entries {
		m := duplicityName.FindStringSubmatch(e.Name())
		if m == nil || !strings.Contains(e.Name(), ".manifest") {
			continue
		}
		at, err := time.Parse("20060102T150405Z", m[2])
		if err != nil {
			continue
		}
		r.saw(at)
		if m[1] == "full" {
			full[m[2]] = true
			if at.After(lastFull) {
				lastFull = at
			}
		} else {
			inc[m[2]] = true
		}
	}
	if len(full)+len(inc) == 0 {
		return false
	}
	r.fact("A duplicity backup: %d full and %d incremental, the newest %s", len(full), len(inc), agoText(o.now().Sub(r.Newest)))
	if !lastFull.IsZero() {
		r.fact("The last full backup was %s", agoText(o.now().Sub(lastFull)))
	} else {
		r.find(Unhealthy, jobhealth.Problem, "There are increments but no full backup to build them on")
	}
	return true
}

// readRdiff reads an rdiff-backup target: a mirror with its history in
// rdiff-backup-data, where current_mirror marks the last finished run.
func readRdiff(o Options, path string, r *WatchResult) bool {
	data := filepath.Join(path, "rdiff-backup-data")
	if !isDir(data) {
		return false
	}
	entries, _ := os.ReadDir(data)
	marks, sessions := 0, 0
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		switch {
		case strings.HasPrefix(e.Name(), "current_mirror."):
			marks++
			r.saw(info.ModTime())
		case strings.HasPrefix(e.Name(), "session_statistics."):
			sessions++
		}
	}
	if marks == 0 {
		r.fact("An rdiff-backup target with no finished backup")
		return true
	}
	r.fact("An rdiff-backup target: %d backup%s kept, the newest %s", sessions, plural(sessions), agoText(o.now().Sub(r.Newest)))
	if marks > 1 {
		r.find(Unhealthy, jobhealth.Warn, "The last rdiff-backup run did not finish", "There are two current_mirror markers: the next run will first undo the unfinished one")
	}
	return true
}

var timeshiftName = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}_\d{2}-\d{2}-\d{2}$`)

// readTimeshiftDir reads Timeshift's snapshots where they are kept
// (…/timeshift/snapshots, or the folder above it): one folder each, named
// for when it was made.
func readTimeshiftDir(o Options, path string, r *WatchResult) bool {
	dir := path
	if isDir(filepath.Join(path, "snapshots")) && (isDir(filepath.Join(path, "snapshots-daily")) || filepath.Base(path) == "timeshift" || filepath.Base(path) == "timeshift-btrfs") {
		dir = filepath.Join(path, "snapshots")
	}
	entries, _ := os.ReadDir(dir)
	n := 0
	for _, e := range entries {
		if !e.IsDir() || !timeshiftName.MatchString(e.Name()) {
			continue
		}
		if at, err := time.ParseInLocation("2006-01-02_15-04-05", e.Name(), time.Local); err == nil {
			n++
			r.saw(at)
		}
	}
	if n == 0 {
		return false
	}
	r.fact("Timeshift: %d snapshot%s, the newest %s", n, plural(n), agoText(o.now().Sub(r.Newest)))
	return true
}

var rotatingName = regexp.MustCompile(`^([a-z]+)\.(\d+)$`)

// readRotating reads snapshots kept as numbered folders, newest at .0
// (rsnapshot: hourly.0, daily.0, alpha.0). Each folder's time is when
// that backup finished.
func readRotating(o Options, path string, r *WatchResult) bool {
	entries, _ := os.ReadDir(path)
	levels := map[string]int{}
	for _, e := range entries {
		m := rotatingName.FindStringSubmatch(e.Name())
		if m == nil || !e.IsDir() {
			continue
		}
		levels[m[1]]++
		if m[2] == "0" {
			if info, err := e.Info(); err == nil {
				r.saw(info.ModTime())
			}
		}
	}
	if len(levels) == 0 || r.Newest.IsZero() {
		return false
	}
	var parts []string
	for name, n := range levels {
		parts = append(parts, name+" "+itoa(n))
	}
	sort.Strings(parts)
	r.fact("Rotating snapshots (%s), the newest %s", strings.Join(parts, ", "), agoText(o.now().Sub(r.Newest)))
	return true
}
