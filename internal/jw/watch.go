package jw

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	jobhealth "github.com/CurtisD4q/min-jobhealth"
	"github.com/CurtisD4q/min-tools/action"
)

// Watching what leaves no run to record.
//
// Much of what keeps data safe is not a job jobwatch can time: a folder of
// backups written by a program that schedules itself, a pool of
// snapshots, a drive that has to be plugged in. A watch looks at the
// thing itself on every check: how old the newest backup is, whether the
// place is there, how full it is, and what the tool that owns it says. It
// only reads. What it finds is shown as a job is, under the watch's name;
// a watch named as a job is adds its findings to that job.

// Watch is one thing looked at on every check.
type Watch struct {
	Name string `json:"name"`
	// Kind is what is looked at and how: see watchKinds.
	Kind string `json:"kind"`
	// Target is the folder, dataset, command or address looked at.
	Target string `json:"target,omitempty"`
	// MaxAge is how old the newest backup may be before it is stale, such
	// as "26h" or "8d". Empty leaves its age unjudged.
	MaxAge string `json:"max_age,omitempty"`
	// Removable says the place is on a drive that is put away between
	// backups. While it is away that is not a problem: the watch goes by
	// what it saw when the drive was last attached.
	Removable bool `json:"removable,omitempty"`
}

// WatchFinding is one thing a watch noticed.
type WatchFinding struct {
	Kind     string          `json:"kind"`
	Level    jobhealth.Level `json:"level"`
	Says     string          `json:"says"`
	Evidence []string        `json:"evidence,omitempty"`
}

// WatchResult is what a watch saw the last time it looked.
type WatchResult struct {
	Name string    `json:"name"`
	At   time.Time `json:"at"`
	// Newest is when the newest backup, snapshot or change was made.
	Newest time.Time `json:"newest,omitempty"`
	// Facts are what it saw, a line each, said whether or not anything
	// is wrong.
	Facts    []string       `json:"facts,omitempty"`
	Findings []WatchFinding `json:"findings,omitempty"`
	// Seen is when the place was last there to look at.
	Seen time.Time `json:"seen,omitempty"`
	// wantAge is how old the newest may be by the tool's own schedule,
	// used when the watch names no age.
	wantAge time.Duration
}

// What a watch's findings are about.
const (
	Stale       = "stale"       // the newest backup is older than allowed
	Unreachable = "unreachable" // the place is not there
	Full        = "full"        // the drive or pool is nearly full
	Unhealthy   = "unhealthy"   // the tool that owns it says something is wrong
	Unchecked   = "unchecked"   // the watch could not look
)

// probe looks at one watch. It fills Facts, Findings and Newest; the
// caller adds the name, the time and the judgement of Newest's age.
type probe func(o Options, w Watch, r *WatchResult)

// watchKind is a kind of watch: what Target means for it and how it looks.
type watchKind struct {
	// Target says what to give as the target, for help and prompts; ""
	// when the kind takes none.
	Target string
	// What is the kind in a few words.
	What  string
	probe probe
}

var watchKinds = map[string]watchKind{}

// WatchKinds are the kinds of watch, by name.
func WatchKinds() []string {
	out := make([]string, 0, len(watchKinds))
	for k := range watchKinds {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// WatchKindInfo is what a kind looks at and what its target is.
func WatchKindInfo(kind string) (what, target string, ok bool) {
	k, ok := watchKinds[kind]
	return k.What, k.Target, ok
}

func (r *WatchResult) fact(format string, a ...any) {
	r.Facts = append(r.Facts, fmt.Sprintf(format, a...))
}

func (r *WatchResult) find(kind string, level jobhealth.Level, says string, evidence ...string) {
	r.Findings = append(r.Findings, WatchFinding{Kind: kind, Level: level, Says: says, Evidence: evidence})
}

// saw notes a time as the newest so far.
func (r *WatchResult) saw(t time.Time) {
	if t.After(r.Newest) {
		r.Newest = t.UTC()
	}
}

func watchesPath(o Options) string { return filepath.Join(o.book().Dir, "watches.json") }
func watchResultsPath(o Options) string {
	return filepath.Join(o.book().Dir, "health", "watch.json")
}

// LoadWatches is the watches, by name.
func LoadWatches(o Options) ([]Watch, error) {
	b, err := os.ReadFile(watchesPath(o))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ws []Watch
	if err := json.Unmarshal(b, &ws); err != nil {
		return nil, fmt.Errorf("the list of watches cannot be read: %w", err)
	}
	sort.Slice(ws, func(i, j int) bool { return ws[i].Name < ws[j].Name })
	return ws, nil
}

func writeJSONFile(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// AddWatch adds w, or replaces the watch of its name, and looks at once.
func AddWatch(o Options, w Watch) (WatchResult, error) {
	w.Name, w.Target, w.MaxAge = strings.TrimSpace(w.Name), strings.TrimSpace(w.Target), strings.TrimSpace(w.MaxAge)
	k, ok := watchKinds[w.Kind]
	switch {
	case !ok:
		return WatchResult{}, fmt.Errorf("there is no watch of kind %q: the kinds are %s", w.Kind, strings.Join(WatchKinds(), ", "))
	case w.Name == "":
		return WatchResult{}, errors.New("a watch needs a name")
	case w.Target == "" && k.Target != "" && !strings.HasPrefix(k.Target, "optional"):
		return WatchResult{}, fmt.Errorf("a %s watch needs its target: %s", w.Kind, k.Target)
	}
	if w.MaxAge != "" {
		if _, err := ParseAge(w.MaxAge); err != nil {
			return WatchResult{}, err
		}
	}
	ws, err := LoadWatches(o)
	if err != nil {
		return WatchResult{}, err
	}
	kept := ws[:0]
	for _, x := range ws {
		if x.Name != w.Name {
			kept = append(kept, x)
		}
	}
	kept = append(kept, w)
	sort.Slice(kept, func(i, j int) bool { return kept[i].Name < kept[j].Name })
	if err := writeJSONFile(watchesPath(o), kept); err != nil {
		return WatchResult{}, err
	}
	res := Look(o, w)
	all := watchResults(o)
	all[w.Name] = res
	return res, writeJSONFile(watchResultsPath(o), all)
}

// RemoveWatch stops watching name.
func RemoveWatch(o Options, name string) error {
	ws, err := LoadWatches(o)
	if err != nil {
		return err
	}
	kept := ws[:0]
	for _, x := range ws {
		if x.Name != name {
			kept = append(kept, x)
		}
	}
	if len(kept) == len(ws) {
		return fmt.Errorf("%s is not watched", name)
	}
	if err := writeJSONFile(watchesPath(o), kept); err != nil {
		return err
	}
	all := watchResults(o)
	delete(all, name)
	return writeJSONFile(watchResultsPath(o), all)
}

func watchResults(o Options) map[string]WatchResult {
	all := map[string]WatchResult{}
	if b, err := os.ReadFile(watchResultsPath(o)); err == nil {
		_ = json.Unmarshal(b, &all)
	}
	return all
}

// WatchResultOf is what the watch saw when it last looked.
func WatchResultOf(o Options, name string) (WatchResult, bool) {
	r, ok := watchResults(o)[name]
	return r, ok
}

// LookAll looks at every watch and keeps what each saw. The check does
// this first, so it judges what is there now.
func LookAll(o Options) ([]WatchResult, error) {
	ws, err := LoadWatches(o)
	if err != nil || len(ws) == 0 {
		return nil, err
	}
	all := map[string]WatchResult{}
	out := make([]WatchResult, 0, len(ws))
	for _, w := range ws {
		r := Look(o, w)
		all[w.Name] = r
		out = append(out, r)
	}
	return out, writeJSONFile(watchResultsPath(o), all)
}

// Look looks at one watch now. It changes nothing, on disk or elsewhere.
func Look(o Options, w Watch) WatchResult {
	r := WatchResult{Name: w.Name, At: o.now().UTC()}
	k, ok := watchKinds[w.Kind]
	if !ok {
		r.find(Unchecked, jobhealth.Warn, "This version of jobwatch has no watch of kind "+w.Kind)
		return r
	}
	k.probe(o, w, &r)
	there := true
	for _, f := range r.Findings {
		if f.Kind == Unreachable || f.Kind == Unchecked {
			there = false
		}
	}
	if there {
		r.Seen = r.At
	} else if prev, ok := WatchResultOf(o, w.Name); ok {
		r.Seen = prev.Seen
		if w.Removable && !prev.Seen.IsZero() {
			// Put away: go by what was there when it was last attached.
			r.Findings = nil
			r.Newest = prev.Newest
			r.Facts = []string{"The drive is put away. It was last attached " + agoText(o.now().Sub(prev.Seen))}
			if !prev.Newest.IsZero() {
				r.fact("The newest on it was made %s", agoText(o.now().Sub(prev.Newest)))
			}
			for _, f := range prev.Findings {
				if f.Kind != Stale && f.Kind != Full {
					r.Findings = append(r.Findings, f)
				}
			}
		}
	}
	if !there && !r.Seen.IsZero() && !w.Removable {
		for i := range r.Findings {
			if r.Findings[i].Kind == Unreachable {
				r.Findings[i].Evidence = append(r.Findings[i].Evidence, "It was last there "+agoText(o.now().Sub(r.Seen)))
			}
		}
	}
	judgeAge(o, w, &r)
	sort.SliceStable(r.Findings, func(i, j int) bool { return r.Findings[i].Level > r.Findings[j].Level })
	return r
}

// judgeAge says whether the newest thing seen is older than the watch
// allows: a warning past the age, a problem past twice it.
func judgeAge(o Options, w Watch, r *WatchResult) {
	max := r.wantAge
	if w.MaxAge != "" {
		var err error
		if max, err = ParseAge(w.MaxAge); err != nil {
			return
		}
	}
	if max <= 0 {
		return
	}
	for _, f := range r.Findings {
		if f.Kind == Unreachable || f.Kind == Unchecked || f.Kind == Stopped && r.Newest.IsZero() {
			return // nothing was seen, so its age says nothing
		}
	}
	if r.Newest.IsZero() {
		r.find(Stale, jobhealth.Warn, "Nothing has been made here yet", "Expected at least every "+ageText(max))
		return
	}
	age := o.now().Sub(r.Newest)
	if age <= max {
		return
	}
	level := jobhealth.Warn
	if age > 2*max {
		level = jobhealth.Problem
	}
	r.find(Stale, level, "The newest is "+ageText(age)+" old", "Made: "+r.Newest.Local().Format("Mon 2 Jan 2006 15:04"), "Expected at least every "+ageText(max))
}

// ParseAge reads an age such as "90m", "26h", "8d" or "2w".
func ParseAge(s string) (time.Duration, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	bad := fmt.Errorf("%q is not an age: write a number and m, h, d or w, such as 26h or 8d", s)
	if len(s) < 2 {
		return 0, bad
	}
	n, err := strconv.ParseFloat(s[:len(s)-1], 64)
	if err != nil || n <= 0 {
		return 0, bad
	}
	unit := map[byte]time.Duration{'m': time.Minute, 'h': time.Hour, 'd': 24 * time.Hour, 'w': 7 * 24 * time.Hour}[s[len(s)-1]]
	if unit == 0 {
		return 0, bad
	}
	return time.Duration(n * float64(unit)), nil
}

// ageText is a span in its largest sensible unit: "5 minutes", "26 hours",
// "9 days".
func ageText(d time.Duration) string {
	unit := func(n float64, word string) string {
		v := int(n + 0.5)
		if v == 1 {
			return "1 " + word
		}
		return strconv.Itoa(v) + " " + word + "s"
	}
	switch {
	case d < 2*time.Hour:
		return unit(d.Minutes(), "minute")
	case d < 72*time.Hour:
		return unit(d.Hours(), "hour")
	}
	return unit(d.Hours()/24, "day")
}

// WithWatches adds what the watches last saw to a report: a watch named
// as a job adds its findings to that job, and any other is listed as a job
// is, under its own name.
func WithWatches(o Options, rep jobhealth.Report) jobhealth.Report {
	ws, err := LoadWatches(o)
	if err != nil || len(ws) == 0 {
		return rep
	}
	results := watchResults(o)
	at := map[string]int{}
	for i, s := range rep.Statuses {
		at[s.Job] = i
	}
	for _, w := range ws {
		res, looked := results[w.Name]
		st := jobhealth.Status{Job: w.Name, State: "fine", LastOK: res.Newest}
		switch {
		case !looked:
			st.State, st.Says = "new", "Not looked at yet: the check looks at it each time it runs"
		case len(res.Facts) > 0:
			st.Says = res.Facts[0]
		}
		for _, f := range res.Findings {
			rep.Findings = append(rep.Findings, jobhealth.Finding{Job: w.Name, Level: f.Level, Kind: jobhealth.Kind(f.Kind), Says: f.Says, Evidence: f.Evidence})
			if f.Level > st.Level || st.State == "fine" && f.Level >= jobhealth.Warn {
				st.Level, st.State, st.Says = f.Level, f.Kind, f.Says
			}
		}
		if i, ok := at[w.Name]; ok {
			// A job of this name: the watch's findings are that job's too,
			// and the worse of the two is how it stands.
			if st.Level > rep.Statuses[i].Level {
				rep.Statuses[i].Level, rep.Statuses[i].State, rep.Statuses[i].Says = st.Level, st.State, st.Says
			}
			continue
		}
		at[w.Name] = len(rep.Statuses)
		rep.Statuses = append(rep.Statuses, st)
	}
	sort.SliceStable(rep.Statuses, func(i, j int) bool { return rep.Statuses[i].Level > rep.Statuses[j].Level })
	sort.SliceStable(rep.Findings, func(i, j int) bool { return rep.Findings[i].Level > rep.Findings[j].Level })
	return rep
}

// runProbe runs a read-only command for a probe and returns what it
// printed. An error says, in plain words, why it could not be run or
// what it said when it failed.
func runProbe(o Options, argv ...string) (string, error) {
	r := o.book().Exec.Run(context.Background(), action.Pipeline{{Argv: argv, Timeout: 60 * time.Second, Env: toolEnv()}})
	if r.Err != nil {
		return "", fmt.Errorf("%s could not be run: %v", argv[0], r.Err)
	}
	if r.Exit != 0 {
		msg := firstLine(string(r.Stderr))
		if msg == "" {
			msg = firstLine(string(r.Stdout))
		}
		if msg == "" {
			msg = "exit " + strconv.Itoa(r.Exit)
		}
		if needsRoot(msg) {
			msg += " (this needs root: run the check as root to look here)"
		}
		return string(r.Stdout), fmt.Errorf("%s: %s", argv[0], msg)
	}
	return string(r.Stdout), nil
}

// toolEnv is the part of jobwatch's own environment a backup tool is set
// up through: where its repository is and how it gets its password, the
// cloud it stores to, and the desktop session its settings are in.
// Commands otherwise start with a small fixed environment.
func toolEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		for _, p := range []string{"RESTIC_", "BORG_", "KOPIA_", "RCLONE_", "AWS_", "B2_", "AZURE_", "GOOGLE_", "ST_", "OS_", "XDG_", "SSH_AUTH_SOCK", "DBUS_SESSION_BUS_ADDRESS", "PASSPHRASE", "FTP_PASSWORD"} {
			if strings.HasPrefix(name, p) {
				out = append(out, kv)
				break
			}
		}
	}
	return out
}

func needsRoot(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "permission denied") || strings.Contains(m, "not permitted") || strings.Contains(m, "must be root") || strings.Contains(m, "no permissions")
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func watchCmd(args []string, o Options) int {
	fs := newFlags("watch")
	name := fs.String("name", "", "")
	maxAge := fs.String("max-age", "", "")
	now := fs.Bool("now", false, "")
	removable := fs.Bool("removable", false, "")
	words, err := parse(fs, args)
	if err != nil || len(words) > 2 {
		fmt.Fprintln(o.err(), usage(o.name()))
		return 2
	}
	if len(words) == 0 {
		if *now {
			if _, err := LookAll(o); err != nil {
				fmt.Fprintln(o.err(), err)
				return 1
			}
		}
		ws, err := LoadWatches(o)
		if err != nil {
			fmt.Fprintln(o.err(), err)
			return 1
		}
		if len(ws) == 0 {
			fmt.Fprintln(o.out(), "Nothing is watched. The kinds of watch:")
			for _, k := range WatchKinds() {
				what, target, _ := WatchKindInfo(k)
				fmt.Fprintf(o.out(), "  %-10s %s", k, what)
				if target != "" {
					fmt.Fprintf(o.out(), " (target: %s)", target)
				}
				fmt.Fprintln(o.out())
			}
			return 0
		}
		for _, w := range ws {
			res, ok := WatchResultOf(o, w.Name)
			printWatch(o, w, res, ok)
		}
		return 0
	}
	w := Watch{Name: *name, Kind: words[0], MaxAge: *maxAge, Removable: *removable}
	if len(words) == 2 {
		w.Target = words[1]
	}
	if w.Name == "" {
		w.Name = w.Kind
		if base := filepath.Base(w.Target); w.Kind == "path" && w.Target != "" && base != "/" && base != "." && !strings.ContainsAny(base, " \t") {
			w.Name = base
		}
	}
	res, err := AddWatch(o, w)
	if err != nil {
		fmt.Fprintln(o.err(), err)
		return 1
	}
	printWatch(o, w, res, true)
	return 0
}

func printWatch(o Options, w Watch, res WatchResult, looked bool) {
	line := w.Name + "  " + w.Kind
	if w.Target != "" {
		line += " " + w.Target
	}
	if w.MaxAge != "" {
		line += "  at least every " + w.MaxAge
	}
	if w.Removable {
		line += "  on a drive that is put away"
	}
	fmt.Fprintln(o.out(), line)
	if !looked {
		fmt.Fprintln(o.out(), "  not looked at yet")
		return
	}
	for _, f := range res.Facts {
		fmt.Fprintln(o.out(), "  "+f)
	}
	for _, f := range res.Findings {
		fmt.Fprintf(o.out(), "  %s  %s  %s\n", f.Level, f.Kind, f.Says)
	}
}

func unwatchCmd(args []string, o Options) int {
	if len(args) != 1 {
		fmt.Fprintln(o.err(), usage(o.name()))
		return 2
	}
	if err := RemoveWatch(o, args[0]); err != nil {
		fmt.Fprintln(o.err(), err)
		return 1
	}
	fmt.Fprintf(o.out(), "No longer watching %s.\n", args[0])
	return 0
}

type pluginResult struct {
	exit int
	says string
	err  error
}

// runPlugin runs a monitoring plugin and reads its verdict: the exit code
// and the first line it printed, without the numbers after "|".
func runPlugin(o Options, argv []string) pluginResult {
	r := o.book().Exec.Run(context.Background(), action.Pipeline{{Argv: argv, Timeout: 60 * time.Second}})
	if r.Err != nil {
		return pluginResult{err: r.Err}
	}
	says := firstLine(string(r.Stdout))
	if says == "" {
		says = firstLine(string(r.Stderr))
	}
	if i := strings.IndexByte(says, '|'); i >= 0 {
		says = strings.TrimSpace(says[:i])
	}
	return pluginResult{exit: r.Exit, says: says}
}
