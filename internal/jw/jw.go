// Package jw is jobwatch's commands: record a run, report how jobs are
// doing, forecast an overrun, schedule the check, and raise an alert.
// Alerts carry the finding only. They never carry a command or its output.
package jw

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	jobhealth "github.com/CurtisD4q/min-jobhealth"
	loom "github.com/CurtisD4q/min-loom"
	"github.com/CurtisD4q/min-tools/action"
	"github.com/CurtisD4q/min-tools/audit"
	"github.com/CurtisD4q/min-tools/run"
)

// CheckRecipe is the recipe whose schedule runs the check.
const CheckRecipe = "jobwatch-check"

// Options is how the command reaches the machine. Tests set them.
type Options struct {
	Dir     string
	Exec    action.Executor
	Program string
	Now     func() time.Time
	Notify  func(text string) error
	Stdout  io.Writer
	Stderr  io.Writer
	// Name is what the command is called in help and messages: "jobwatch"
	// when empty.
	Name string
	// Record keeps the audit record of what jobwatch itself changes:
	// turning the schedule on or off. Nil is Recorder(). A job's runs are
	// not written here: its history is their record.
	Record action.Recorder
	// Home is the history a cron line records into: cron runs jobwatch
	// without --dir, so it is always the default folder. Empty is Dir
	// (tests, where the two are the same).
	Home string
	// Etc is where the system's cron files are: /etc when empty.
	Etc string
	// HTTPGet asks a program on this machine over HTTP: nil is the real
	// thing, which refuses any address that is not this machine's own.
	HTTPGet func(url string, header map[string]string) ([]byte, error)
	// Mounts is the kernel's list of what is mounted: /proc/mounts when
	// empty.
	Mounts string
}

// Elsewhere is why jobwatch will not write a schedule or a crontab line
// for this history, or "" when it may. A history opened with --dir is not
// the one cron lines record into, so a line written from it would fill
// another folder while this one stayed empty.
func Elsewhere(dir, home string) string {
	if dir == "" || home == "" || filepath.Clean(dir) == filepath.Clean(home) {
		return ""
	}
	return "this history was opened with --dir, and cron runs jobwatch without it, so a schedule made here would record into " + home + " instead. Open jobwatch without --dir to schedule"
}

func (o Options) name() string {
	if o.Name == "" {
		return "jobwatch"
	}
	return o.Name
}

func (o Options) book() *loom.Book {
	dir := o.Dir
	if dir == "" {
		dir = loom.DefaultDir()
	}
	exec := o.Exec
	if exec == nil {
		exec = run.Local{}
	}
	b := &loom.Book{Dir: dir, Exec: exec}
	if o.Now != nil {
		b.Now = o.Now
	}
	return b
}

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

func (o Options) out() io.Writer {
	if o.Stdout != nil {
		return o.Stdout
	}
	return os.Stdout
}

func (o Options) err() io.Writer {
	if o.Stderr != nil {
		return o.Stderr
	}
	return os.Stderr
}

// Main runs jobwatch's commands. Exit codes: 0 fine, 1 problems, 2 usage.
func Main(args []string, o Options) int {
	if len(args) == 0 {
		fmt.Fprintln(o.err(), usage(o.name()))
		return 2
	}
	dir, args := takeDir(args)
	if dir != "" {
		o.Dir = dir
	}
	switch args[0] {
	case "record":
		return record(args[1:], o)
	case "report":
		return report(args[1:], o)
	case "timeline":
		return timeline(args[1:], o)
	case "forecast":
		return forecast(args[1:], o)
	case "schedule":
		return schedule(args[1:], o)
	case "check":
		return check(args[1:], o)
	case "import":
		return importCmd(args[1:], o)
	case "follow":
		return follow(args[1:], o)
	case "unfollow":
		return unfollow(args[1:], o)
	case "suggest":
		return suggestCmd(args[1:], o)
	case "watch":
		return watchCmd(args[1:], o)
	case "unwatch":
		return unwatchCmd(args[1:], o)
	case "respace":
		return respaceCmd(args[1:], o)
	case "audit":
		// The record of what jobwatch itself changed (its schedule): check
		// it, print its head, or write it out.
		return audit.Run(o.name(), audit.DefaultPath("jobwatch"), args[1:], o.out(), o.err())
	case "-h", "--help", "help":
		fmt.Fprintln(o.out(), usage(o.name()))
		return 0
	default:
		fmt.Fprintln(o.err(), usage(o.name()))
		return 2
	}
}

// usage is the help, with name as the command.
func usage(name string) string {
	return strings.ReplaceAll(`{cmd} record NAME [--quiet] -- COMMAND...
{cmd} record --name NAME [--quiet] -- COMMAND...
{cmd} report [--json]
{cmd} timeline [--json]
{cmd} forecast [--json]
{cmd} schedule SPEC [--json] [--on | --undo]
{cmd} check [--json] [--shadow] [--file PATH] [--log PATH] [--notify] [--plugin]
{cmd} import journal --unit UNIT [--since 90d] [--user]
{cmd} import rclone|rsync|cron --name JOB FILE
{cmd} follow --unit UNIT [--user] [--name JOB]
{cmd} follow --cron COMMAND --name JOB [--as ACCOUNT]
{cmd} follow --anacron cron.daily [--name JOB]
{cmd} follow
{cmd} unfollow JOB
{cmd} watch KIND [TARGET] [--name NAME] [--max-age 26h] [--removable]
{cmd} watch [--now]
{cmd} unwatch NAME
{cmd} suggest [--add]
{cmd} respace [--window 2h] [--json]
{cmd} audit verify | head | export csv | export syslog | path

Exit 0 is fine, 1 is a problem, 2 is usage.
check writes one line per alert. An alert is the finding only.
--shadow writes what it would have alerted on and sends nothing.
follow reads a systemd timer's service, or a line of /etc/crontab or
/etc/cron.d, from the journal, again on every check. It changes nothing.
watch looks at a place or a tool on every check: how old its newest
backup is, whether it is there, how full it is. watch alone lists the
kinds. It only reads.
suggest looks for backups, snapshots and sync already set up on this
machine and says what it could follow or watch; --add adds them.
check --plugin answers as a monitoring plugin does: one line, and exit
0 fine, 1 warning, 2 problem.`, "{cmd}", name)
}

func exitOf(rep jobhealth.Report) int {
	for _, f := range rep.Findings {
		if f.Level >= jobhealth.Problem {
			return 1
		}
	}
	return 0
}

func writeJSON(o Options, v any) int {
	enc := json.NewEncoder(o.out())
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Fprintln(o.err(), err)
		return 1
	}
	return 0
}

// jsonFlag reads a command whose only flag is --json, and no words.
func jsonFlag(args []string) (map[string]bool, bool) {
	fs := newFlags("json")
	asJSON := fs.Bool("json", false, "")
	if words, err := parse(fs, args); err != nil || len(words) > 0 {
		return nil, false
	}
	return map[string]bool{"--json": *asJSON}, true
}

// Recorder is where jobwatch records what it changes itself (the schedule,
// the crontab): ~/.local/share/jobwatch/audit.jsonl, or under
// $XDG_DATA_HOME. A change is refused unless it can be recorded, so when
// the record cannot be opened each change says why it was refused.
func Recorder() action.Recorder {
	log, err := audit.Open(audit.DefaultPath("jobwatch"))
	if err != nil {
		return noRecord{err}
	}
	return log
}

type noRecord struct{ err error }

func (n noRecord) Record(action.Entry) error { return n.err }

func (o Options) record() action.Recorder {
	if o.Record != nil {
		return o.Record
	}
	return Recorder()
}
