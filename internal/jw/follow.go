package jw

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/CurtisD4q/min-tools/action"

	loom "github.com/CurtisD4q/min-loom"
)

// Following a job jobwatch does not record.
//
// A job run by a systemd timer, or by a line of the system's cron files
// (/etc/crontab, /etc/cron.d), is not started by jobwatch, so it cannot
// record the run as it happens. It can read what the system kept: the
// journal, and what systemd remembers of a unit's last run. A followed job
// is read again on every check, so its history keeps up without anyone
// importing it. Nothing is changed: following only reads.

// Followed is a job read from the system's own records on every check.
type Followed struct {
	// Name is the job's name in jobwatch.
	Name string `json:"name"`
	// Kind is "timer" for a systemd service, "cron" for a line of the
	// system's cron files or another account's crontab, or "anacron" for
	// a job of /etc/anacrontab.
	Kind string `json:"kind"`
	// Unit is the service, such as snapper-timeline.service (timer).
	Unit string `json:"unit,omitempty"`
	// User is true for a service of the person's own systemd (timer).
	User bool `json:"user,omitempty"`
	// As is the account cron runs the line as (cron).
	As string `json:"as,omitempty"`
	// Command is the line's command, as cron logs it (cron).
	Command string `json:"command,omitempty"`
	// Job is anacron's name for a job, such as cron.daily (anacron).
	Job string `json:"job,omitempty"`
}

func followedPath(o Options) string { return filepath.Join(o.book().Dir, "followed.json") }

// LoadFollowed is the followed jobs, by name.
func LoadFollowed(o Options) ([]Followed, error) {
	b, err := os.ReadFile(followedPath(o))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var fs []Followed
	if err := json.Unmarshal(b, &fs); err != nil {
		return nil, fmt.Errorf("the list of followed jobs cannot be read: %w", err)
	}
	sort.Slice(fs, func(i, j int) bool { return fs[i].Name < fs[j].Name })
	return fs, nil
}

func saveFollowed(o Options, fs []Followed) error {
	sort.Slice(fs, func(i, j int) bool { return fs[i].Name < fs[j].Name })
	b, err := json.MarshalIndent(fs, "", "  ")
	if err != nil {
		return err
	}
	path := followedPath(o)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// TimerName is the job name a service gets: the unit without ".service".
func TimerName(unit string) string { return strings.TrimSuffix(strings.TrimSpace(unit), ".service") }

// Follow starts following f, reads it once, and returns how many runs it
// found. A job of the same name is replaced. An error from the first read
// is returned with the job still followed: a journal that cannot be read
// today may be readable to the check.
func Follow(o Options, f Followed) (int, error) {
	f.Name = strings.TrimSpace(f.Name)
	switch f.Kind {
	case "timer":
		f.Unit = strings.TrimSpace(f.Unit)
		if f.Unit == "" {
			return 0, errors.New("give the service to follow")
		}
		if !strings.Contains(f.Unit, ".") {
			f.Unit += ".service"
		}
		if f.Name == "" {
			f.Name = TimerName(f.Unit)
		}
	case "cron":
		f.Command = strings.TrimSpace(f.Command)
		if f.Command == "" || f.Name == "" {
			return 0, errors.New("a cron line to follow needs its command and a name")
		}
	case "anacron":
		f.Job = strings.TrimSpace(f.Job)
		if f.Job == "" {
			return 0, errors.New("give the anacron job to follow, such as cron.daily")
		}
		if f.Name == "" {
			f.Name = strings.ReplaceAll(f.Job, ".", "-")
		}
	default:
		return 0, errors.New("follow a timer, a cron line or an anacron job")
	}
	fs, err := LoadFollowed(o)
	if err != nil {
		return 0, err
	}
	kept := fs[:0]
	for _, x := range fs {
		if x.Name != f.Name {
			kept = append(kept, x)
		}
	}
	if err := saveFollowed(o, append(kept, f)); err != nil {
		return 0, err
	}
	n, err := refreshOne(o, f)
	if err != nil {
		return n, NotRead{err}
	}
	return n, nil
}

// NotRead is Follow's error when the job is followed but its first read
// failed.
type NotRead struct{ error }

// Unfollow stops following the job. Its history stays.
func Unfollow(o Options, name string) error {
	fs, err := LoadFollowed(o)
	if err != nil {
		return err
	}
	kept := fs[:0]
	found := false
	for _, x := range fs {
		if x.Name == name {
			found = true
			continue
		}
		kept = append(kept, x)
	}
	if !found {
		return fmt.Errorf("%s is not followed", name)
	}
	return saveFollowed(o, kept)
}

// Refresh reads every followed job again. It returns what could not be
// read, a line each; the jobs that could be are up to date.
func Refresh(o Options) []string {
	fs, err := LoadFollowed(o)
	if err != nil {
		return []string{err.Error()}
	}
	var problems []string
	for _, f := range fs {
		if _, err := refreshOne(o, f); err != nil {
			problems = append(problems, f.Name+": "+err.Error())
		}
	}
	return problems
}

func refreshOne(o Options, f Followed) (int, error) {
	var runs []loom.Run
	var err error
	switch f.Kind {
	case "cron":
		runs, err = readCronJournal(o, f)
	case "anacron":
		runs, err = readAnacronJournal(o, f)
	default:
		runs, err = readTimer(o, f)
	}
	if len(runs) == 0 {
		return 0, err
	}
	n, mergeErr := mergeImport(o, f.Name, runs)
	if mergeErr != nil {
		return 0, mergeErr
	}
	return n, err
}

// mergeImport adds runs to the job's imported history. A run already there
// with the same start is replaced, so a run first seen unfinished is
// completed, and runs the journal has since dropped are kept.
func mergeImport(o Options, name string, runs []loom.Run) (int, error) {
	b := o.book()
	old, err := b.History(name, 0)
	if err != nil {
		return 0, err
	}
	byStart := map[int64]loom.Run{}
	for _, r := range old {
		if r.By == "import" {
			byStart[r.Start.Unix()] = r
		}
	}
	for _, r := range runs {
		byStart[r.Start.Unix()] = r
	}
	all := make([]loom.Run, 0, len(byStart))
	for _, r := range byStart {
		all = append(all, r)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Start.Before(all[j].Start) })
	if err := b.ReplaceImport(name, all); err != nil {
		return 0, err
	}
	return len(all), nil
}

// journalHidden is journalctl saying it showed less than there is, because
// this account may not read the system's journal.
func journalHidden(stderr []byte) bool {
	s := string(stderr)
	return strings.Contains(s, "not seeing messages") || strings.Contains(s, "insufficient permissions")
}

const journalNeeds = "this account cannot read the system's journal. Join the systemd-journal group, or run the check as root"

// readTimer reads a service's runs: from the journal, and, where the
// journal has none this account can see, its last run as systemd
// remembers it.
func readTimer(o Options, f Followed) ([]loom.Run, error) {
	argv := []string{"journalctl"}
	if f.User {
		argv = append(argv, "--user")
	}
	argv = append(argv, "-u", f.Unit, "--since="+journalSince(""), "--no-pager", "-o", "json")
	r := o.book().Exec.Run(context.Background(), action.Pipeline{{Argv: argv, Timeout: 30 * time.Second}})
	var runs []loom.Run
	if r.Err == nil {
		runs = ParseJournalJSON(string(r.Stdout), f.Name)
	}
	if len(runs) > 0 {
		return runs, nil
	}
	last, ok := lastRun(o, f)
	if ok {
		return []loom.Run{last}, nil
	}
	switch {
	case r.Err != nil:
		return nil, r.Err
	case journalHidden(r.Stderr):
		return nil, errors.New(journalNeeds)
	}
	return nil, nil
}

// The journal's own names for what happened to a unit (systemd's message
// catalogue). Older systemd, and journals read as text, have only the
// words, so each is matched by either.
const (
	msgStarting  = "7d4958e842da4a758f6c1cdc7b36dcc5"
	msgStarted   = "39f53479d3a045ac8e11786248231fbf"
	msgFailStart = "be02cf6855d2428ba40df7e9d022f03d"
	msgSuccess   = "7ad2d189f7e94e70a38c781354912448"
	msgFailure   = "d9b373ed55a64feb8242e02dbe79a49c"
	msgExit      = "98e322203f7a4ed290d09fe03c09fe15"
	msgSkipped   = "0e4284a0caca4bfc81c0bb6786972673"
)

// ParseJournalJSON builds runs from journalctl -o json output for one
// unit. It reads what systemd itself logged about the unit, so a service
// of any type is read the same way: one that is "started" and runs on
// (simple), and one that is only "starting" until it is done (oneshot).
// A start systemd skipped because a condition was not met (on battery,
// say) is a skipped run, not a missed one.
func ParseJournalJSON(text, name string) []loom.Run {
	type open struct {
		run    loom.Run
		inv    string
		ended  bool
		exit   int
		exited bool
	}
	var runs []loom.Run
	var cur *open
	flush := func() {
		if cur == nil {
			return
		}
		if !cur.ended {
			cur.run.OK = true
		}
		runs = append(runs, cur.run)
		cur = nil
	}
	end := func(when time.Time, ok bool) {
		if cur == nil || cur.ended {
			return
		}
		cur.ended = true
		cur.run.End = when
		if e := when.Sub(cur.run.Start).Seconds(); e > 0 {
			cur.run.Elapsed = e
		}
		cur.run.OK = ok && !(cur.exited && cur.exit != 0)
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] != '{' {
			continue
		}
		var e map[string]any
		if json.Unmarshal([]byte(line), &e) != nil {
			continue
		}
		str := func(k string) string { s, _ := e[k].(string); return s }
		usec, err := strconv.ParseInt(str("__REALTIME_TIMESTAMP"), 10, 64)
		if err != nil {
			continue
		}
		when := time.UnixMicro(usec).UTC()
		msg, id := str("MESSAGE"), str("MESSAGE_ID")
		// Only systemd's own lines about the unit carry UNIT or USER_UNIT;
		// what the job printed does not, and is read for a size alone.
		own := str("UNIT") != "" || str("USER_UNIT") != "" || id != ""
		if !own {
			if cur != nil && cur.run.Bytes == 0 {
				if sm := transferred.FindStringSubmatch(msg); sm != nil {
					if n, ok := parseSize(sm[1]); ok {
						cur.run.Bytes = n
					}
				}
			}
			continue
		}
		inv := str("INVOCATION_ID")
		if cur != nil && inv != "" && cur.inv != "" && inv != cur.inv {
			flush()
		}
		begin := func() {
			if cur != nil && cur.ended {
				flush()
			}
			if cur == nil {
				cur = &open{inv: inv, run: loom.Run{Recipe: name, Start: when, By: "import", Confidence: "low"}}
			}
		}
		switch {
		case id == msgSkipped || strings.Contains(msg, "was skipped because"):
			flush()
			runs = append(runs, loom.Run{Recipe: name, Start: when, End: when, OK: true, By: "import", Confidence: "low",
				Skip: "systemd did not start it: a condition was not met"})
		case id == msgFailStart || strings.HasPrefix(msg, "Failed to start"):
			// Said after the run's own failure, it is that run again.
			if cur != nil && cur.ended {
				cur.run.OK = false
				break
			}
			begin()
			end(when, false)
		case id == msgExit || strings.Contains(msg, "Main process exited"):
			if cur != nil {
				if n, err := strconv.Atoi(str("EXIT_STATUS")); err == nil {
					cur.exit, cur.exited = n, true
				} else if sm := exitStatus.FindStringSubmatch(msg); sm != nil {
					cur.exit, _ = strconv.Atoi(sm[1])
					cur.exited = true
				}
			}
		case id == msgFailure || strings.Contains(msg, "Failed with result"):
			end(when, false)
		case id == msgSuccess || strings.Contains(msg, "Deactivated successfully") || strings.HasSuffix(msg, ": Succeeded."):
			end(when, true)
		case strings.HasPrefix(msg, "Finished "):
			// A oneshot that stays "active" after it is done has no
			// "Deactivated" line; this is its end.
			end(when, true)
		case id == msgStarting || strings.HasPrefix(msg, "Starting "):
			begin()
		case id == msgStarted || strings.HasPrefix(msg, "Started "):
			// The same invocation, already over: a oneshot's start job
			// reporting done, whatever its words.
			if cur != nil && cur.ended && inv != "" && inv == cur.inv {
				break
			}
			begin()
		}
	}
	flush()
	return runs
}

// lastRun is the unit's last run as systemd remembers it, which any
// account may ask for. It is one run, not a history, so it is what a
// followed job grows from when the journal cannot be read.
func lastRun(o Options, f Followed) (loom.Run, bool) {
	props := "Result,ExecMainStatus,ExecMainStartTimestamp,ExecMainExitTimestamp"
	base := []string{"systemctl"}
	if f.User {
		base = append(base, "--user")
	}
	var out string
	for _, extra := range [][]string{{"--timestamp=unix"}, nil} { // older systemctl has no --timestamp
		argv := append(append(append([]string{}, base...), "show", f.Unit, "-p", props), extra...)
		r := o.book().Exec.Run(context.Background(), action.Pipeline{{Argv: argv, Timeout: 10 * time.Second}})
		if r.Err == nil && r.Exit == 0 {
			out = string(r.Stdout)
			break
		}
	}
	p := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			p[k] = v
		}
	}
	start, ok := systemdTime(p["ExecMainStartTimestamp"])
	if !ok {
		return loom.Run{}, false
	}
	run := loom.Run{Recipe: f.Name, Start: start, By: "import", Confidence: "low", OK: true}
	if end, ok := systemdTime(p["ExecMainExitTimestamp"]); ok && !end.Before(start) {
		run.End = end
		run.Elapsed = end.Sub(start).Seconds()
		run.OK = p["Result"] == "success" && (p["ExecMainStatus"] == "" || p["ExecMainStatus"] == "0")
	}
	return run, true
}

// systemdTime reads a time as systemctl show prints it: "@1765065601"
// with --timestamp=unix, or "Mon 2026-12-07 00:00:01 UTC".
func systemdTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" || s == "n/a" || s == "0" {
		return time.Time{}, false
	}
	if rest, ok := strings.CutPrefix(s, "@"); ok {
		n, err := strconv.ParseInt(rest, 10, 64)
		if err != nil || n <= 0 {
			return time.Time{}, false
		}
		return time.Unix(n, 0).UTC(), true
	}
	t, err := time.ParseInLocation("Mon 2006-01-02 15:04:05 MST", s, time.Local)
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}

// readCronJournal reads when cron started the followed line, from cron's
// own lines in the journal: "(root) CMD (the command)". Each is a start
// and nothing else, so it shows a missed run and not how the run went.
func readCronJournal(o Options, f Followed) ([]loom.Run, error) {
	argv := []string{"journalctl", "--since=" + journalSince(""), "--no-pager", "-o", "json"}
	for _, t := range []string{"CRON", "cron", "crond", "CROND"} {
		argv = append(argv, "-t", t)
	}
	r := o.book().Exec.Run(context.Background(), action.Pipeline{{Argv: argv, Timeout: 30 * time.Second}})
	if r.Err != nil {
		return nil, r.Err
	}
	runs := ParseCronJournal(string(r.Stdout), f)
	if len(runs) == 0 && journalHidden(r.Stderr) {
		return nil, errors.New(journalNeeds)
	}
	return runs, nil
}

// readAnacronJournal reads a job's runs from anacron's own lines in the
// journal: when it started it, and how it ended.
func readAnacronJournal(o Options, f Followed) ([]loom.Run, error) {
	argv := []string{"journalctl", "--since=" + journalSince(""), "--no-pager", "-o", "json", "-t", "anacron"}
	r := o.book().Exec.Run(context.Background(), action.Pipeline{{Argv: argv, Timeout: 30 * time.Second}})
	if r.Err != nil {
		return nil, r.Err
	}
	runs := ParseAnacronJournal(string(r.Stdout), f)
	if len(runs) == 0 && journalHidden(r.Stderr) {
		return nil, errors.New(journalNeeds)
	}
	return runs, nil
}

// ParseAnacronJournal reads anacron's lines about one job (journalctl -o
// json), worded as anacron 2.3 words them: "Job `cron.daily' started",
// then "Job `cron.daily' terminated", "... terminated (exit status: 1)",
// "... terminated due to signal 9" or "... terminated abnormally", each
// perhaps followed by " (mailing output)".
func ParseAnacronJournal(text string, f Followed) []loom.Run {
	started := "Job `" + f.Job + "' started"
	ended := "Job `" + f.Job + "' terminated"
	var runs []loom.Run
	open := -1
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] != '{' {
			continue
		}
		var e map[string]any
		if json.Unmarshal([]byte(line), &e) != nil {
			continue
		}
		msg, _ := e["MESSAGE"].(string)
		ts, _ := e["__REALTIME_TIMESTAMP"].(string)
		usec, err := strconv.ParseInt(ts, 10, 64)
		if err != nil {
			continue
		}
		when := time.UnixMicro(usec).UTC()
		switch {
		case strings.HasPrefix(msg, started):
			runs = append(runs, loom.Run{Recipe: f.Name, Start: when, OK: true, By: "import", Confidence: "low"})
			open = len(runs) - 1
		case strings.HasPrefix(msg, ended) && open >= 0:
			r := &runs[open]
			r.End = when
			r.Elapsed = when.Sub(r.Start).Seconds()
			rest := strings.TrimPrefix(msg, ended)
			r.OK = !strings.Contains(rest, "exit status") && !strings.Contains(rest, "signal") && !strings.Contains(rest, "abnormally")
			if m := anacronExit.FindStringSubmatch(rest); m != nil {
				code, _ := strconv.Atoi(m[1])
				r.Steps = []loom.StepResult{{Label: "Run", Command: f.Job, Exit: code}}
			}
			open = -1
		}
	}
	return runs
}

var anacronExit = regexp.MustCompile(`exit status: (\d+)`)

// ParseCronJournal picks the followed line's starts out of cron's journal
// lines (journalctl -o json).
func ParseCronJournal(text string, f Followed) []loom.Run {
	want := cronLogged(f.Command)
	var runs []loom.Run
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] != '{' {
			continue
		}
		var e map[string]any
		if json.Unmarshal([]byte(line), &e) != nil {
			continue
		}
		msg, _ := e["MESSAGE"].(string)
		ts, _ := e["__REALTIME_TIMESTAMP"].(string)
		usec, err := strconv.ParseInt(ts, 10, 64)
		if err != nil {
			continue
		}
		who, cmd, ok := cronCmd(msg)
		if !ok || (f.As != "" && who != f.As) {
			continue
		}
		if cmd != want && !(len(cmd) >= 40 && strings.HasPrefix(want, cmd)) { // some crons cut a long command
			continue
		}
		when := time.UnixMicro(usec).UTC()
		runs = append(runs, loom.Run{Recipe: f.Name, Start: when, OK: true, By: "import", Confidence: "low"})
	}
	return runs
}

// cronCmd splits cron's "(root) CMD (command)" into who and what.
func cronCmd(msg string) (who, cmd string, ok bool) {
	msg = strings.TrimSpace(msg)
	if !strings.HasPrefix(msg, "(") {
		return "", "", false
	}
	who, rest, found := strings.Cut(msg[1:], ") CMD (")
	if !found || !strings.HasSuffix(rest, ")") {
		return "", "", false
	}
	return who, strings.TrimSpace(strings.TrimSuffix(rest, ")")), true
}

// cronLogged is a command as cron logs it: up to the first unescaped %,
// where its standard input begins.
func cronLogged(cmd string) string {
	for i := 0; i < len(cmd); i++ {
		if cmd[i] == '%' && (i == 0 || cmd[i-1] != '\\') {
			cmd = cmd[:i]
			break
		}
	}
	return strings.TrimSpace(cmd)
}

// SystemCronLine is a job line of the system's cron files, which name the
// account each line runs as.
type SystemCronLine struct {
	// File is where the line is, such as /etc/cron.d/timeshift-hourly.
	File     string
	Schedule string
	As       string
	Command  string
	// Scripts are the programs the line runs when it runs a folder of
	// them (run-parts /etc/cron.daily).
	Scripts []string
	// Anacron is true when the line hands the work to anacron where that
	// is installed: cron starting the line then says nothing about
	// whether the folder's programs ran.
	Anacron bool
	// Job is set for a job of /etc/anacrontab: anacron's name for it, such
	// as cron.daily. Anacron says when such a job starts and how it ends.
	Job string
}

// Folder is the folder of programs the line runs, such as
// /etc/cron.daily, or "".
func (l SystemCronLine) Folder() string { return runPartsDir(l.Command) }

func (o Options) etc() string {
	if o.Etc != "" {
		return o.Etc
	}
	return "/etc"
}

// SystemCron reads /etc/crontab and /etc/cron.d. It only reads, and a file
// this account may not read is left out.
func SystemCron(o Options) []SystemCronLine {
	etc := o.etc()
	files := []string{filepath.Join(etc, "crontab")}
	if entries, err := os.ReadDir(filepath.Join(etc, "cron.d")); err == nil {
		for _, e := range entries {
			n := e.Name()
			// cron itself skips these: hidden files, backups and what a
			// package manager left behind.
			if e.IsDir() || strings.HasPrefix(n, ".") || strings.HasSuffix(n, "~") || strings.Contains(n, ".dpkg-") || strings.HasSuffix(n, ".rpmsave") || strings.HasSuffix(n, ".rpmnew") {
				continue
			}
			files = append(files, filepath.Join(etc, "cron.d", n))
		}
	}
	var out []SystemCronLine
	folder := func(l *SystemCronLine) {
		if dir := runPartsDir(l.Command); dir != "" {
			l.Scripts = scriptsIn(filepath.Join(etc, strings.TrimPrefix(dir, "/etc/")))
		}
	}
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		shown := "/etc" + strings.TrimPrefix(file, etc)
		for _, line := range strings.Split(string(b), "\n") {
			l, ok := parseCronLine(line, true)
			if !ok {
				continue
			}
			l.File = shown
			l.Anacron = strings.Contains(l.Command, "anacron")
			folder(&l)
			out = append(out, l)
		}
	}
	// The jobs anacron runs: cron.daily and the like on most systems,
	// with what each ran written down when it ends.
	if b, err := os.ReadFile(filepath.Join(etc, "anacrontab")); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if l, ok := parseAnacronLine(line); ok {
				folder(&l)
				out = append(out, l)
			}
		}
	}
	// Other accounts' crontabs, where this account may read them.
	for _, dir := range spoolDirs(o) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			who := e.Name()
			if e.IsDir() || strings.HasPrefix(who, ".") || strings.HasPrefix(who, "#") || who == currentUser() {
				continue
			}
			b, err := os.ReadFile(filepath.Join(dir, who))
			if err != nil {
				continue
			}
			shown := "/var/spool" + strings.TrimPrefix(filepath.Join(dir, who), o.spool())
			for _, line := range strings.Split(string(b), "\n") {
				l, ok := parseCronLine(line, false)
				if !ok {
					continue
				}
				l.File, l.As = shown, who
				folder(&l)
				out = append(out, l)
			}
		}
	}
	return out
}

// spoolDirs are where cron keeps each account's crontab: Debian and
// Ubuntu, then Fedora, RHEL and Arch (cronie), then openSUSE.
func spoolDirs(o Options) []string {
	s := o.spool()
	return []string{filepath.Join(s, "cron", "crontabs"), filepath.Join(s, "cron", "tabs"), filepath.Join(s, "cron")}
}

// OtherCrontabsHidden reports whether other accounts have crontabs this
// account may not read: they belong to root.
func OtherCrontabsHidden(o Options) bool {
	for _, dir := range spoolDirs(o) {
		if _, err := os.ReadDir(dir); err != nil && os.IsPermission(err) {
			return true
		}
	}
	return false
}

func currentUser() string {
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	if u := os.Getenv("LOGNAME"); u != "" {
		return u
	}
	return ""
}

// parseAnacronLine reads a job of /etc/anacrontab: "period delay name
// command", the period in days or @monthly. A setting is not a job.
func parseAnacronLine(line string) (SystemCronLine, bool) {
	line = strings.TrimSpace(line)
	f := strings.Fields(line)
	if len(f) < 4 || line[0] == '#' || strings.Contains(f[0], "=") {
		return SystemCronLine{}, false
	}
	every := ""
	switch {
	case f[0] == "@monthly":
		every = "every month"
	case f[0] == "@weekly":
		every = "every week"
	case f[0] == "@daily" || f[0] == "1":
		every = "every day"
	case f[0] == "7":
		every = "every week"
	default:
		if _, err := strconv.Atoi(f[0]); err != nil {
			return SystemCronLine{}, false
		}
		every = "every " + f[0] + " days"
	}
	rest := line
	for i := 0; i < 3; i++ {
		rest = strings.TrimLeft(rest, " \t")
		rest = rest[len(f[i]):]
	}
	return SystemCronLine{File: "/etc/anacrontab", Schedule: every, As: "root", Command: strings.TrimSpace(rest), Job: f[2]}, true
}

// parseCronLine reads "m h dom mon dow user command" or "@daily user
// command" (withUser, the system's files), or the same without the user
// (an account's own crontab). A comment, a blank line and a setting
// (NAME=value) are not job lines.
func parseCronLine(line string, withUser bool) (SystemCronLine, bool) {
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '#' {
		return SystemCronLine{}, false
	}
	f := strings.Fields(line)
	n := 5
	if line[0] == '@' {
		n = 1
	} else if c := line[0]; !(c >= '0' && c <= '9') && c != '*' {
		return SystemCronLine{}, false // a setting, such as PATH=...
	}
	user := 0
	if withUser {
		user = 1
	}
	if len(f) < n+user+1 {
		return SystemCronLine{}, false
	}
	// The command is the rest of the line as written, spacing kept.
	rest := line
	for i := 0; i < n+user; i++ {
		rest = strings.TrimLeft(rest, " \t")
		rest = rest[len(f[i]):]
	}
	l := SystemCronLine{Schedule: strings.Join(f[:n], " "), Command: strings.TrimSpace(rest)}
	if withUser {
		l.As = f[n]
	}
	return l, true
}

// runPartsDir is the /etc folder a command hands to run-parts, or "".
func runPartsDir(cmd string) string {
	if !strings.Contains(cmd, "run-parts") {
		return ""
	}
	for _, w := range strings.Fields(cmd) {
		w = strings.Trim(w, ";")
		if strings.HasPrefix(w, "/etc/cron.") {
			return w
		}
	}
	return ""
}

// scriptsIn names the programs run-parts would run in dir: executable
// files without a dot in the name.
func scriptsIn(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || e.IsDir() || strings.HasPrefix(e.Name(), ".") || strings.Contains(e.Name(), ".") || info.Mode()&0o111 == 0 {
			continue
		}
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

func follow(args []string, o Options) int {
	fs := newFlags("follow")
	unit := fs.String("unit", "", "")
	user := fs.Bool("user", false, "")
	cron := fs.String("cron", "", "")
	as := fs.String("as", "", "")
	anacron := fs.String("anacron", "", "")
	name := fs.String("name", "", "")
	words, err := parse(fs, args)
	if err != nil || len(words) > 0 || (*unit != "" && *cron != "") || (*anacron != "" && (*unit != "" || *cron != "")) {
		fmt.Fprintln(o.err(), usage(o.name()))
		return 2
	}
	if *unit == "" && *cron == "" && *anacron == "" {
		list, err := LoadFollowed(o)
		if err != nil {
			fmt.Fprintln(o.err(), err)
			return 1
		}
		if len(list) == 0 {
			fmt.Fprintln(o.out(), "No job is followed.")
		}
		for _, f := range list {
			what := f.Unit
			switch f.Kind {
			case "cron":
				what = "cron: " + f.Command
				if f.As != "" {
					what += " (as " + f.As + ")"
				}
			case "anacron":
				what = "anacron: " + f.Job
			}
			fmt.Fprintf(o.out(), "%s  %s\n", f.Name, what)
		}
		return 0
	}
	f := Followed{Name: *name, Kind: "timer", Unit: *unit, User: *user}
	if *cron != "" {
		f = Followed{Name: *name, Kind: "cron", Command: *cron, As: *as}
	}
	if *anacron != "" {
		f = Followed{Name: *name, Kind: "anacron", Job: *anacron}
	}
	n, err := Follow(o, f)
	var nr NotRead
	if errors.As(err, &nr) {
		fmt.Fprintf(o.out(), "Following it. Not everything could be read yet: %s.\n", err)
		return 0
	}
	if err != nil {
		fmt.Fprintln(o.err(), err)
		return 1
	}
	fmt.Fprintf(o.out(), "Following it: %d run%s so far. The check reads it again each time.\n", n, plural(n))
	return 0
}

func unfollow(args []string, o Options) int {
	if len(args) != 1 {
		fmt.Fprintln(o.err(), usage(o.name()))
		return 2
	}
	if err := Unfollow(o, args[0]); err != nil {
		fmt.Fprintln(o.err(), err)
		return 1
	}
	fmt.Fprintf(o.out(), "No longer following %s. Its history is kept.\n", args[0])
	return 0
}
