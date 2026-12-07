package jw

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	jobhealth "github.com/CurtisD4q/min-jobhealth"
)

// Configuration kept in Git.
//
// Dotfiles and /etc are backed up by committing them and pushing the
// commits somewhere else: a bare repository, yadm, chezmoi, etckeeper, or
// a folder of files laid out by Stow, dotbot or rcm. They fail quietly in
// two ways: changes that sit uncommitted, and commits that are never
// pushed off the machine. Both can be asked of Git, which only reads.

func init() {
	watchKinds["git"] = watchKind{Target: "a Git working folder, such as ~/dotfiles", What: "a Git repository: the last commit, changes left uncommitted, and commits not pushed", probe: probeGit}
	watchKinds["yadm"] = watchKind{Target: "", What: "yadm's dotfiles: the last commit, changes left uncommitted, and commits not pushed", probe: probeYadm}
	watchKinds["chezmoi"] = watchKind{Target: "", What: "chezmoi's source: the same, and files that differ from what chezmoi would write", probe: probeChezmoi}
	watchKinds["etckeeper"] = watchKind{Target: "", What: "etckeeper's history of /etc, and whether anything commits it daily", probe: probeEtckeeper}
}

// What a configuration watch's findings are about.
const (
	Uncommitted = "uncommitted" // changes have sat without being committed
	Unpushed    = "unpushed"    // commits have sat without being pushed
)

// sat is how long a change may sit before it is worth a word: a day's
// work in progress is not a failure.
const sat = 24 * time.Hour

// gitState asks Git, through git (with the arguments that pick the
// repository) or a program that passes its arguments to Git (yadm).
func gitState(o Options, r *WatchResult, root string, git ...string) {
	run := func(args ...string) (string, error) {
		return runProbe(o, append(append([]string{}, git...), args...)...)
	}
	out, err := run("log", "-1", "--format=%ct")
	if err != nil {
		low := strings.ToLower(err.Error())
		switch {
		case strings.Contains(low, "does not have any commits"):
			r.fact("Nothing has been committed yet")
		case strings.Contains(low, "dubious ownership"):
			r.find(Unchecked, jobhealth.Warn, "Git will not read a repository another account owns", err.Error(), "Run the check as the account that owns it")
			return
		default:
			r.find(Unchecked, jobhealth.Warn, "Git could not read it", err.Error())
			return
		}
	} else if sec, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64); err == nil {
		r.saw(time.Unix(sec, 0))
		r.fact("Last commit %s", agoText(o.now().Sub(time.Unix(sec, 0))))
	}
	out, err = run("status", "--porcelain=v2", "--branch")
	if err != nil {
		if strings.Contains(err.Error(), "work tree") {
			r.fact("A bare repository: commits reach it by being pushed to it")
		} else {
			r.fact("Its changes could not be listed: %s", firstLine(err.Error()))
		}
		return
	}
	upstream, ahead := "", 0
	var changed []string
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		switch {
		case len(f) >= 3 && f[0] == "#" && f[1] == "branch.upstream":
			upstream = f[2]
		case len(f) >= 3 && f[0] == "#" && f[1] == "branch.ab":
			ahead, _ = strconv.Atoi(strings.TrimPrefix(f[2], "+"))
		case len(f) >= 2 && (f[0] == "1" || f[0] == "2" || f[0] == "u"):
			path := f[len(f)-1]
			if f[0] == "2" { // a rename: "new<TAB>old"
				path, _, _ = strings.Cut(line[strings.LastIndex(line, " ")+1:], "\t")
			}
			changed = append(changed, path)
		}
	}
	if n := len(changed); n > 0 {
		// How long they have sat: since the most recent of them was touched.
		var newest time.Time
		for i, p := range changed {
			if i >= 200 {
				break
			}
			if info, err := os.Lstat(filepath.Join(root, p)); err == nil && info.ModTime().After(newest) {
				newest = info.ModTime()
			}
		}
		if age := o.now().Sub(newest); !newest.IsZero() && age > sat {
			ev := []string{"Such as " + changed[0], "The last of them was changed " + agoText(age)}
			r.find(Uncommitted, jobhealth.Warn, fmt.Sprintf("%d change%s left uncommitted for %s", n, map[bool]string{true: " has been", false: "s have been"}[n == 1], ageText(age)), ev...)
		} else {
			r.fact("%d change%s not committed yet", n, plural(n))
		}
	}
	switch {
	case upstream == "":
		r.fact("It is not pushed anywhere: its history is on this machine only")
	case ahead > 0:
		// The oldest commit not pushed says how long they have sat.
		oldest := time.Time{}
		if out, err := run("log", "--format=%ct", "@{upstream}..HEAD"); err == nil {
			lines := strings.Fields(out)
			if len(lines) > 0 {
				if sec, err := strconv.ParseInt(lines[len(lines)-1], 10, 64); err == nil {
					oldest = time.Unix(sec, 0)
				}
			}
		}
		if age := o.now().Sub(oldest); !oldest.IsZero() && age > sat {
			r.find(Unpushed, jobhealth.Warn, fmt.Sprintf("%d commit%s not pushed to %s for %s", ahead, plural(ahead), upstream, ageText(age)), "Until they are pushed they are on this machine only")
		} else {
			r.fact("%d commit%s not pushed to %s yet", ahead, plural(ahead), upstream)
		}
	default:
		r.fact("Everything committed is pushed to %s, as far as this machine last heard", upstream)
	}
}

func probeGit(o Options, w Watch, r *WatchResult) {
	path := expandHome(w.Target)
	if _, err := os.Stat(path); err != nil {
		r.find(Unreachable, jobhealth.Problem, "It is not there: "+path)
		return
	}
	gitState(o, r, path, "git", "-C", path)
}

func probeYadm(o Options, w Watch, r *WatchResult) {
	home, _ := os.UserHomeDir()
	gitState(o, r, home, "yadm")
}

func probeChezmoi(o Options, w Watch, r *WatchResult) {
	out, err := runProbe(o, "chezmoi", "source-path")
	if err != nil {
		r.find(Unchecked, jobhealth.Warn, "chezmoi could not be asked", err.Error())
		return
	}
	src := strings.TrimSpace(out)
	gitState(o, r, src, "git", "-C", src)
	// What chezmoi would change: files edited in place, not in the source.
	if out, err := runProbe(o, "chezmoi", "status"); err == nil {
		if strings.TrimSpace(out) != "" {
			lines := strings.Count(strings.TrimSpace(out), "\n") + 1
			r.fact("%d file%s differ from what chezmoi would write: edited in place, or not applied yet", lines, plural(lines))
		}
	}
}

func probeEtckeeper(o Options, w Watch, r *WatchResult) {
	etc := o.etc()
	if !isDir(filepath.Join(etc, ".git")) {
		if _, err := os.Stat(filepath.Join(etc, ".git")); os.IsPermission(err) {
			r.find(Unchecked, jobhealth.Warn, "This account may not read /etc/.git", "etckeeper's history belongs to root: run the check as root to look here")
			return
		}
		r.find(Unreachable, jobhealth.Problem, "/etc has no Git history", "etckeeper init makes one. A history kept in another system (hg, bzr, darcs) is not read")
		return
	}
	gitState(o, r, etc, "git", "-C", etc)
	if !unitEnabled(o, "etckeeper.timer") && !isFile(filepath.Join(etc, "cron.daily", "etckeeper")) {
		r.find(Unhealthy, jobhealth.Warn, "Nothing commits /etc each day", "etckeeper.timer is not enabled, and there is no /etc/cron.daily/etckeeper",
			"Changes are then committed only when packages are installed")
	}
}
