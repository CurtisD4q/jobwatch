package jw

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	jobhealth "github.com/CurtisD4q/min-jobhealth"
)

func init() {
	watchKinds["path"] = watchKind{Target: "a folder or file, such as /mnt/backup/photos", What: "the newest thing in a folder, whether it is there, and how full its drive is", probe: probePath}
	watchKinds["command"] = watchKind{Target: "a program and its arguments that print when the newest backup was made", What: "a time a command of yours prints (Unix seconds or a date)", probe: probeCommand}
	watchKinds["plugin"] = watchKind{Target: "a monitoring plugin and its arguments, such as sanoid --monitor-snapshots", What: "a Nagios-style check: exit 0 fine, 1 warning, 2 problem, and a line of text", probe: probePlugin}
}

// How far a folder is searched for its newest file: deep enough for a
// repository's own layout, bounded so a mirror of a whole disk is not
// walked on every check.
const (
	walkDepth   = 4
	walkEntries = 50000
)

// placeReaders recognise what a folder holds (a repository, a set of
// images) and read it in its own terms. The first to say yes has read it;
// a folder none knows is read as plain files.
var placeReaders []func(o Options, path string, r *WatchResult) bool

func probePath(o Options, w Watch, r *WatchResult) {
	path := expandHome(w.Target)
	info, err := os.Stat(path)
	if err != nil {
		parent := path
		for parent != "/" && parent != "." {
			parent = filepath.Dir(parent)
			if _, err := os.Stat(parent); err == nil {
				break
			}
		}
		why := "It is not there"
		if os.IsPermission(err) {
			why = "This account may not look there"
		}
		r.find(Unreachable, jobhealth.Problem, why+": "+path,
			"The nearest folder that is there: "+parent,
			"If it is on another drive, the drive is not plugged in, not mounted, or still locked")
		return
	}
	if info.IsDir() {
		entries, err := os.ReadDir(path)
		if err != nil {
			r.find(Unchecked, jobhealth.Warn, "This account may not read "+path, err.Error())
			return
		}
		if len(entries) == 0 {
			r.find(Unreachable, jobhealth.Problem, path+" is empty",
				"A folder a drive is mounted on is empty while the drive is not mounted, or still locked")
			return
		}
	}
	spaceOf(path, r)
	if !info.IsDir() {
		r.saw(info.ModTime())
		r.fact("Changed %s", agoText(o.now().Sub(info.ModTime())))
		if info.Size() == 0 {
			r.find(Unhealthy, jobhealth.Warn, "It is empty", "A backup written as one file that came out empty did not work")
		} else if info.Size() < 1<<20 {
			readRescueMap(path, r)
		}
		return
	}
	for _, read := range placeReaders {
		if read(o, path, r) {
			return
		}
	}
	newest, at, n, cut := newestUnder(path)
	switch {
	case newest == "":
		r.fact("No files in it")
	default:
		r.saw(at)
		r.fact("Newest: %s, %s", newest, agoText(o.now().Sub(at)))
		// A dump or an image that came out empty is a backup that failed
		// without anything saying so.
		if info, err := os.Stat(filepath.Join(path, newest)); err == nil && !info.IsDir() && info.Size() == 0 {
			r.find(Unhealthy, jobhealth.Warn, "The newest file is empty: "+newest, "Whatever wrote it did not finish, or had nothing to write")
		}
	}
	if cut {
		r.fact("Looked at the first %d entries, %d folders deep", n, walkDepth)
	}
}

// newestUnder finds the most recently changed file or folder under root,
// within the bounds.
func newestUnder(root string) (rel string, at time.Time, n int, cut bool) {
	return newestOf(root, false)
}

// newestFileUnder is newestUnder counting files alone: in a repository a
// folder's own time moves when anything in it is tidied.
func newestFileUnder(root string) (rel string, at time.Time, n int, cut bool) {
	return newestOf(root, true)
}

func newestOf(root string, filesOnly bool) (rel string, at time.Time, n int, cut bool) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if p == root {
			return nil
		}
		n++
		if n > walkEntries {
			cut = true
			return fs.SkipAll
		}
		depth := strings.Count(strings.TrimPrefix(p, root), string(filepath.Separator))
		// A file wins a tie with the folder it is in: it is what was made.
		if info, err := d.Info(); err == nil && !(filesOnly && d.IsDir()) && (info.ModTime().After(at) || !d.IsDir() && info.ModTime().Equal(at)) {
			at, rel = info.ModTime(), strings.TrimPrefix(strings.TrimPrefix(p, root), string(filepath.Separator))
		}
		if d.IsDir() && depth >= walkDepth {
			cut = true
			return fs.SkipDir
		}
		return nil
	})
	return rel, at, n, cut
}

// diskSpace reads a drive's size and free space. Tests replace it.
var diskSpace = statSpace

// spaceOf says how full the drive under path is: a warning from 90%, a
// problem from 97%, when the next backup may not fit.
func spaceOf(path string, r *WatchResult) {
	total, free, ok := diskSpace(path)
	if !ok {
		return
	}
	used := 100 - int(float64(free)/float64(total)*100)
	r.fact("Its drive is %d%% full, %s free", used, sizeText(free))
	switch {
	case used >= 97:
		r.find(Full, jobhealth.Problem, fmt.Sprintf("Its drive is %d%% full", used), sizeText(free)+" free of "+sizeText(total))
	case used >= 90:
		r.find(Full, jobhealth.Warn, fmt.Sprintf("Its drive is %d%% full", used), sizeText(free)+" free of "+sizeText(total))
	}
}

func sizeText(b uint64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	v, i := float64(b), 0
	for v >= 1000 && i < len(units)-1 {
		v, i = v/1000, i+1
	}
	if i == 0 || v >= 100 {
		return fmt.Sprintf("%.0f %s", v, units[i])
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

func agoText(d time.Duration) string {
	if d < time.Minute {
		return "just now"
	}
	return ageText(d) + " ago"
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// probeCommand runs a command of the person's own and reads the time it
// prints: for a backup jobwatch cannot see itself (one kept in a cloud,
// or on another machine), from whatever does know.
func probeCommand(o Options, w Watch, r *WatchResult) {
	argv := strings.Fields(w.Target)
	if len(argv) == 0 {
		r.find(Unchecked, jobhealth.Warn, "The watch has no command")
		return
	}
	argv[0] = expandHome(argv[0])
	out, err := runProbe(o, argv...)
	if err != nil {
		r.find(Unchecked, jobhealth.Warn, "The command did not give a time", err.Error())
		return
	}
	at, ok := readTime(firstLine(out))
	if !ok {
		r.find(Unchecked, jobhealth.Warn, "The command did not print a time", "It printed: "+shortText(firstLine(out), 80), "Print Unix seconds, or a date such as 2026-12-07T02:00:00Z")
		return
	}
	r.saw(at)
	r.fact("The command says: %s", agoText(o.now().Sub(at)))
}

// readTime reads Unix seconds or a date in the usual machine layouts.
func readTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 1e8 {
		if n > 1e12 { // milliseconds
			n /= 1000
		}
		return time.Unix(n, 0).UTC(), true
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05 -0700", "2006-01-02 15:04:05", "2006-01-02T15:04:05.999999", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func shortText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// probePlugin runs a monitoring plugin, the form the tools that already
// check backups share (sanoid --monitor-snapshots, check_zfs, check_borg):
// exit 0 is fine, 1 a warning, 2 a problem, and the first line says why.
func probePlugin(o Options, w Watch, r *WatchResult) {
	argv := strings.Fields(w.Target)
	if len(argv) == 0 {
		r.find(Unchecked, jobhealth.Warn, "The watch has no plugin")
		return
	}
	argv[0] = expandHome(argv[0])
	res := runPlugin(o, argv)
	says := res.says
	if says == "" {
		says = "It said nothing"
	}
	switch {
	case res.err != nil:
		r.find(Unchecked, jobhealth.Warn, "The plugin could not be run", res.err.Error())
	case res.exit == 0:
		r.fact("%s says: %s", filepath.Base(argv[0]), says)
	case res.exit == 1:
		r.find(Unhealthy, jobhealth.Warn, says, "From "+w.Target)
	case res.exit == 2:
		r.find(Unhealthy, jobhealth.Problem, says, "From "+w.Target)
	default:
		r.find(Unchecked, jobhealth.Warn, "The plugin could not tell", says, "Exit "+strconv.Itoa(res.exit)+" from "+w.Target)
	}
}
