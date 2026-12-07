package jw

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	jobhealth "github.com/CurtisD4q/min-jobhealth"
	"github.com/CurtisD4q/min-loom/health"
)

// Keeping a repository in order.
//
// A deduplicating repository needs more than backups: a check that reads
// back what was stored (the only way to know it can be restored), and a
// prune that drops old backups so it does not grow for ever (and, for
// Borg 1.2 and later, a compact that frees the space). None of that
// leaves a mark in a restic or Borg repository that can be read without
// its key, so it is judged from the jobs jobwatch sees running the tool.
// Kopia keeps its own record of its maintenance, and that is read.

// What an upkeep finding is about.
const (
	Unverified  = "unverified"  // nothing checks that the backups can be read back
	Unpruned    = "unpruned"    // nothing removes old backups
	Uncompacted = "uncompacted" // old backups are removed and their space is never freed
)

// upkeepAge is how long a check or a prune may go: monthly is usual.
const upkeepAge = 45 * 24 * time.Hour

// upkeepJob is what a job does to a repository, from its command.
type upkeepJob struct {
	name                                           string
	backup, check, prune, forget, compact, onlyRun bool
	lastOK                                         time.Time
	runs, ok                                       int
}

// classify reads a command (or a unit's name) for what it does with tool.
func classify(tool, command string) (upkeepJob, bool) {
	words := strings.Fields(strings.ToLower(strings.NewReplacer("-", " ", "_", " ", ".", " ", "@", " ", "/", " ").Replace(command)))
	has := func(w string) bool {
		for _, x := range words {
			if x == w {
				return true
			}
		}
		return false
	}
	var j upkeepJob
	switch tool {
	case "borg":
		if has("borgmatic") {
			actions := has("create") || has("prune") || has("compact") || has("check")
			if !actions { // with no action named, borgmatic runs them all
				return upkeepJob{backup: true, prune: true, compact: true, check: true}, true
			}
		} else if !has("borg") {
			return j, false
		}
		j.backup = has("create")
		j.compact = has("compact")
	case "restic":
		if !has("restic") && !has("resticprofile") && !has("autorestic") && !has("rustic") {
			return j, false
		}
		j.backup = has("backup")
		j.forget = has("forget")
		j.prune = has("prune") // forget --prune, or prune on its own
	default:
		return j, false
	}
	j.check = has("check")
	if tool == "borg" {
		j.prune = has("prune")
	}
	// A unit called "restic" or "borg" with nothing more is a backup.
	if !j.backup && !j.check && !j.prune && !j.forget && !j.compact {
		j.backup, j.onlyRun = true, true
	}
	return j, true
}

// upkeepJobs are the jobs jobwatch sees that use tool.
func upkeepJobs(o Options, tool string) []upkeepJob {
	jobs, err := health.FromBook(context.Background(), o.book(), o.now())
	if err != nil {
		return nil
	}
	commands := map[string]string{}
	if fs, err := LoadFollowed(o); err == nil {
		for _, f := range fs {
			commands[f.Name] = f.Unit + " " + f.Command + " " + f.Job
		}
	}
	var out []upkeepJob
	for _, j := range jobs {
		command := commands[j.Name]
		for i := len(j.Runs) - 1; i >= 0 && command == ""; i-- {
			for _, s := range j.Runs[i].Steps {
				command += " " + s.Command
			}
		}
		if command == "" {
			command = j.Name
		}
		u, ok := classify(tool, command+" "+j.Name)
		if !ok {
			continue
		}
		u.name = j.Name
		for _, r := range j.Runs {
			if r.Skip != "" {
				continue
			}
			u.runs++
			if r.OK {
				u.ok++
				if r.Start.After(u.lastOK) {
					u.lastOK = r.Start
				}
			}
		}
		out = append(out, u)
	}
	return out
}

// upkeep says whether a repository of tool is checked and pruned, as far
// as the jobs jobwatch sees tell.
func upkeep(o Options, tool string, r *WatchResult) {
	jobs := upkeepJobs(o, tool)
	if len(jobs) == 0 {
		r.fact("jobwatch sees no job that runs %s, so it cannot tell whether this repository is checked and pruned: record or follow the jobs that do", tool)
		return
	}
	about := "Judged from the " + tool + " jobs jobwatch sees (" + upkeepNames(jobs) + "), not from the repository itself"
	judge := func(kind, what, never, doing string, does func(upkeepJob) bool) {
		var last time.Time
		seen, ran := false, false
		for _, j := range jobs {
			if !does(j) {
				continue
			}
			seen = true
			ran = ran || j.runs > 0
			if j.lastOK.After(last) {
				last = j.lastOK
			}
		}
		switch {
		case !seen:
			r.find(kind, jobhealth.Warn, never, doing, about, "If it is done some other way, record or follow that job, or mute this")
		case last.IsZero() && ran:
			r.find(kind, jobhealth.Warn, "Its "+what+" has not once succeeded", about)
		case last.IsZero():
			r.fact("Its %s has not run yet", what)
		case o.now().Sub(last) > upkeepAge:
			r.find(kind, jobhealth.Warn, "Its last "+what+" was "+ageText(o.now().Sub(last))+" ago", doing, about)
		default:
			r.fact("Last %s %s", what, agoText(o.now().Sub(last)))
		}
	}
	judge(Unverified, "check", "Nothing checks this repository", tool+" check reads back what was stored: it is the only way to know a backup can be restored",
		func(j upkeepJob) bool { return j.check })
	judge(Unpruned, "prune", "Nothing prunes this repository, so it only grows", "Old backups are kept for ever until something prunes them",
		func(j upkeepJob) bool { return j.prune })
	if tool == "restic" {
		forgets, prunes := false, false
		for _, j := range jobs {
			forgets = forgets || j.forget
			prunes = prunes || j.prune
		}
		if forgets && !prunes {
			// Said in place of "nothing prunes": it is the reason.
			for i, f := range r.Findings {
				if f.Kind == Unpruned {
					r.Findings[i].Says = "Snapshots are forgotten and never pruned, so their space is never freed"
					r.Findings[i].Evidence = []string{"restic forget only drops the list entry; forget --prune, or prune, frees the space", about}
				}
			}
		}
	}
	if tool == "borg" {
		prunes, compacts := false, false
		for _, j := range jobs {
			prunes = prunes || j.prune
			compacts = compacts || j.compact
		}
		if prunes && !compacts {
			r.find(Uncompacted, jobhealth.Warn, "Old archives are pruned and their space is never freed", "Borg 1.2 and later free space only when borg compact runs", about)
		}
	}
}

func upkeepNames(jobs []upkeepJob) string {
	var names []string
	for _, j := range jobs {
		names = append(names, j.name)
	}
	if len(names) > 4 {
		names = append(names[:4], "…")
	}
	return strings.Join(names, ", ")
}

// kopiaMaintenance reads Kopia's own record of its maintenance, as
// `kopia maintenance info --json` gives it (Kopia's MaintenanceInfo:
// owner, quick and full cycles, and the schedule with each task's runs).
func kopiaMaintenance(o Options, r *WatchResult) {
	out, err := runProbe(o, "kopia", "maintenance", "info", "--json")
	if err != nil {
		r.fact("Kopia's maintenance could not be read: %s", firstLine(err.Error()))
		return
	}
	var info struct {
		Owner string `json:"owner"`
		Full  struct {
			Enabled  bool          `json:"enabled"`
			Interval time.Duration `json:"interval"`
		} `json:"full"`
		Schedule struct {
			NextFull time.Time `json:"nextFullMaintenance"`
			Runs     map[string][]struct {
				Start   time.Time `json:"start"`
				End     time.Time `json:"end"`
				Success bool      `json:"success"`
				Error   string    `json:"error"`
			} `json:"runs"`
		} `json:"schedule"`
	}
	if err := json.Unmarshal([]byte(out), &info); err != nil {
		r.fact("What Kopia said of its maintenance could not be read: %s", err.Error())
		return
	}
	owner := "Maintenance is run by " + info.Owner + ", and only where Kopia is connected as that"
	if !info.Full.Enabled {
		r.find(Unpruned, jobhealth.Warn, "Kopia's full maintenance is switched off", "Snapshots that expire never free their space", "kopia maintenance set --enable-full true turns it on")
		return
	}
	// snapshot-gc is the heart of full maintenance: what frees the space
	// of expired snapshots.
	var last time.Time
	failed := ""
	for task, runs := range info.Schedule.Runs {
		for _, run := range runs {
			if task == "snapshot-gc" && run.Success && run.End.After(last) {
				last = run.End
			}
			if !run.Success && run.Error != "" && o.now().Sub(run.Start) < 7*24*time.Hour && failed == "" {
				failed = task + ": " + run.Error
			}
		}
	}
	allowed := 3 * info.Full.Interval
	if allowed < 3*24*time.Hour {
		allowed = 3 * 24 * time.Hour
	}
	switch {
	case last.IsZero():
		r.find(Unpruned, jobhealth.Warn, "Kopia's full maintenance has not once run", owner, "Without it, expired snapshots never free their space")
	case o.now().Sub(last) > allowed:
		r.find(Unpruned, jobhealth.Warn, "Kopia's full maintenance last ran "+ageText(o.now().Sub(last))+" ago", owner, fmt.Sprintf("It is set to run every %s", ageText(info.Full.Interval)))
	default:
		r.fact("Full maintenance last ran %s", agoText(o.now().Sub(last)))
	}
	if failed != "" {
		r.find(Unhealthy, jobhealth.Warn, "A maintenance task failed this week", failed)
	}
	if host, err := os.Hostname(); err == nil && info.Owner != "" && !strings.HasSuffix(info.Owner, "@"+host) {
		r.fact("%s, not this machine", owner)
	}
}
