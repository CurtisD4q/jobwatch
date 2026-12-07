package jw

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/CurtisD4q/min-tools/action"
)

// Finding what is worth following and watching.
//
// Someone who already backs up should not have to tell jobwatch how. It
// looks for the tools it knows where they keep their settings and
// schedules, and suggests a follow or a watch for each. It only looks,
// and adds nothing until asked.

// Suggestion is one thing jobwatch found that it could follow or watch.
type Suggestion struct {
	// What is the thing found, and Why how it was recognised.
	What, Why string
	// One of the two is set.
	Follow *Followed
	Watch  *Watch
}

// Name is the job name the suggestion would add.
func (s Suggestion) Name() string {
	if s.Follow != nil {
		if s.Follow.Name != "" {
			return s.Follow.Name
		}
		return TimerName(s.Follow.Unit)
	}
	return s.Watch.Name
}

// backupWords mark a timer or a cron line as a backup, snapshot or sync.
var backupWords = []string{"snapper", "timeshift", "sanoid", "syncoid", "zfs-auto-snapshot", "zrepl", "znapzend", "pyznap", "btrbk", "yabsnap",
	"borg", "restic", "kopia", "duplicity", "duply", "duplicati", "duplicacy", "rustic", "bupstash", "tarsnap", "rdiff-backup", "rsnapshot", "backintime",
	"rsync", "rclone", "unison", "osync", "freefilesync", "luckybackup", "etckeeper", "chezmoi", "yadm", "backup", "snapshot", "mirror", "fsarchiver", "partclone", "rear"}

func backupWord(s string) string {
	low := strings.ToLower(s)
	for _, w := range backupWords {
		if strings.Contains(low, w) {
			return w
		}
	}
	return ""
}

// Suggest looks over the machine for backups, snapshots and sync that
// jobwatch is not yet following or watching.
func Suggest(o Options) []Suggestion {
	var out []Suggestion
	have := map[string]bool{}
	followed, _ := LoadFollowed(o)
	for _, f := range followed {
		have["follow:"+fmt.Sprint(f.User)+f.Unit+f.Command+f.Job] = true
	}
	watches, _ := LoadWatches(o)
	for _, w := range watches {
		have["watch:"+w.Kind+":"+w.Target] = true
		have["name:"+w.Name] = true
	}
	follow := func(what, why string, f Followed) {
		if key := "follow:" + fmt.Sprint(f.User) + f.Unit + f.Command + f.Job; !have[key] {
			have[key] = true
			out = append(out, Suggestion{What: what, Why: why, Follow: &f})
		}
	}
	watch := func(what, why string, w Watch) {
		if key := "watch:" + w.Kind + ":" + w.Target; !have[key] && !have["name:"+w.Name] {
			have[key], have["name:"+w.Name] = true, true
			out = append(out, Suggestion{What: what, Why: why, Watch: &w})
		}
	}
	home, _ := os.UserHomeDir()
	etc := o.etc()
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }

	// Timers that start a backup.
	for _, user := range []bool{false, true} {
		argv := []string{"systemctl", "list-timers", "--all", "--no-legend"}
		if user {
			argv = []string{"systemctl", "--user", "list-timers", "--all", "--no-legend"}
		}
		r := o.book().Exec.Run(context.Background(), action.Pipeline{{Argv: argv, Timeout: 10 * time.Second}})
		if r.Err != nil || r.Exit != 0 {
			continue
		}
		for _, line := range strings.Split(string(r.Stdout), "\n") {
			f := strings.Fields(line)
			if len(f) == 0 || !strings.HasSuffix(f[len(f)-1], ".service") {
				continue
			}
			unit := f[len(f)-1]
			if w := backupWord(unit); w != "" {
				follow("The timer for "+TimerName(unit), "a systemd timer whose name says "+w, Followed{Kind: "timer", Unit: unit, User: user})
			}
		}
	}
	// System cron lines and anacron jobs that start one, and the folders
	// of programs that hold one.
	for _, l := range SystemCron(o) {
		for _, script := range l.Scripts {
			if tool := scriptTool(script); tool != "" {
				w := scriptWatch[tool]
				watch("What "+script+" in "+l.Folder()+" makes", "a program in a cron folder, which Linux does not log on its own", w)
			}
		}
		if l.Job != "" && len(KnownScripts(l.Scripts)) > 0 {
			follow("Anacron's "+l.Job+" job", "it runs "+strings.Join(KnownScripts(l.Scripts), ", ")+"; anacron says how each run ended", Followed{Name: strings.ReplaceAll(l.Job, ".", "-"), Kind: "anacron", Job: l.Job})
			continue
		}
		if w := backupWord(l.Command); w != "" && !l.Anacron && len(l.Scripts) == 0 {
			name := w
			if strings.HasPrefix(l.Schedule, "@reboot") {
				name += "-boot"
			}
			follow("The cron line for "+w+" in "+l.File, "a line of the system's cron files that runs "+w, Followed{Name: name, Kind: "cron", As: l.As, Command: l.Command})
		}
	}
	// Anacron keeps the day it last ran each folder of daily jobs, which
	// is where many backups are run from.
	for _, set := range []struct{ name, age string }{{"cron.daily", "2d"}, {"cron.weekly", "9d"}} {
		stamp := filepath.Join(o.spool(), "anacron", set.name)
		if exists(stamp) {
			watch("Anacron's "+set.name+" jobs", "anacron notes there when it last ran them", Watch{Name: "anacron-" + strings.TrimPrefix(set.name, "cron."), Kind: "path", Target: stamp, MaxAge: set.age})
		}
	}
	// Snapshot tools, by their settings.
	if entries, err := os.ReadDir(filepath.Join(etc, "snapper", "configs")); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				watch("Snapper's snapshots of "+e.Name(), "it has a configuration in /etc/snapper/configs", Watch{Name: "snapper-" + e.Name(), Kind: "snapper", Target: e.Name()})
			}
		}
	}
	if exists(filepath.Join(etc, "timeshift", "timeshift.json")) || exists(filepath.Join(etc, "timeshift.json")) {
		watch("Timeshift's snapshots", "it has settings in /etc/timeshift", Watch{Name: "timeshift", Kind: "timeshift"})
	}
	if exists(filepath.Join(etc, "sanoid", "sanoid.conf")) {
		watch("sanoid's own check of its snapshots", "it has /etc/sanoid/sanoid.conf", Watch{Name: "sanoid", Kind: "plugin", Target: "sanoid --monitor-snapshots"})
	}
	if exists(filepath.Join(etc, "zfs", "zpool.cache")) || exists("/proc/spl/kstat/zfs") {
		watch("ZFS pools and snapshots", "this machine has ZFS pools", Watch{Name: "zfs", Kind: "zfs"})
	}
	for _, m := range o.mounts() {
		if m.fs == "btrfs" && (m.at == "/" || m.at == "/home") {
			name := "btrfs-root"
			if m.at != "/" {
				name = "btrfs" + strings.ReplaceAll(m.at, "/", "-")
			}
			watch("Btrfs snapshots on "+m.at, m.at+" is a Btrfs filesystem", Watch{Name: name, Kind: "btrfs", Target: m.at})
		}
	}
	// Backup programs that run in the desktop session.
	if home != "" {
		if exists(filepath.Join(home, ".var/app/org.gnome.DejaDup")) || exists(filepath.Join(home, ".cache/deja-dup")) {
			watch("Déjà Dup (Backups)", "it has been used by this account", Watch{Name: "deja-dup", Kind: "dejadup"})
		}
		for _, p := range []string{".local/share/Vorta/settings.db", ".var/app/com.borgbase.Vorta/data/Vorta/settings.db"} {
			if exists(filepath.Join(home, p)) {
				watch("Vorta, which backs up only while it is open", "it has settings for this account", Watch{Name: "vorta", Kind: "process", Target: "vorta"})
			}
		}
		if exists(filepath.Join(home, ".config/pika-backup/backup.json")) || exists(filepath.Join(home, ".var/app/org.gnome.World.PikaBackup")) {
			watch("Pika Backup's monitor, which runs its schedule", "it has settings for this account", Watch{Name: "pika-backup", Kind: "process", Target: "pika-backup-monitor"})
		}
		if exists(filepath.Join(home, ".config/kopia/repository.config")) {
			watch("Kopia's snapshots", "this account is connected to a Kopia repository", Watch{Name: "kopia", Kind: "kopia"})
		}
		for _, p := range []string{".local/state/syncthing/config.xml", ".config/syncthing/config.xml"} {
			if exists(filepath.Join(home, p)) {
				watch("Syncthing", "it is set up for this account", Watch{Name: "syncthing", Kind: "syncthing"})
				break
			}
		}
		if exists(filepath.Join(home, ".local/share/yadm/repo.git")) {
			watch("yadm's dotfiles", "this account has a yadm repository", Watch{Name: "yadm", Kind: "yadm"})
		}
		if exists(filepath.Join(home, ".local/share/chezmoi/.git")) {
			watch("chezmoi's dotfiles", "this account has a chezmoi source folder", Watch{Name: "chezmoi", Kind: "chezmoi"})
		}
	}
	if exists(filepath.Join(etc, ".git")) && exists(filepath.Join(etc, "etckeeper")) {
		watch("etckeeper's history of /etc", "/etc is kept in Git by etckeeper", Watch{Name: "etckeeper", Kind: "etckeeper"})
	}
	sort.SliceStable(out, func(i, j int) bool { return (out[i].Follow != nil) && (out[j].Follow == nil) })
	return out
}

// Accept adds what a suggestion suggests.
func (s Suggestion) Accept(o Options) error {
	if s.Follow != nil {
		_, err := Follow(o, *s.Follow)
		var nr NotRead
		if err != nil && !errors.As(err, &nr) {
			return err
		}
		return nil
	}
	_, err := AddWatch(o, *s.Watch)
	return err
}

type mount struct{ at, fs string }

// mounts is what is mounted, from the kernel's own list.
func (o Options) mounts() []mount {
	path := o.Mounts
	if path == "" {
		path = "/proc/mounts"
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []mount
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) >= 3 {
			out = append(out, mount{at: f[1], fs: f[2]})
		}
	}
	return out
}

func (o Options) spool() string {
	if o.Etc != "" {
		return filepath.Join(o.Etc, "..", "var", "spool")
	}
	return "/var/spool"
}

func suggestCmd(args []string, o Options) int {
	fs := newFlags("suggest")
	add := fs.Bool("add", false, "")
	if words, err := parse(fs, args); err != nil || len(words) > 0 {
		fmt.Fprintln(o.err(), usage(o.name()))
		return 2
	}
	found := Suggest(o)
	if len(found) == 0 {
		fmt.Fprintln(o.out(), "Nothing more was found to follow or watch.")
		return 0
	}
	code := 0
	for _, s := range found {
		verb := "watch"
		if s.Follow != nil {
			verb = "follow"
		}
		fmt.Fprintf(o.out(), "%s  (%s: %s)\n", s.What, verb, s.Why)
		if *add {
			if err := s.Accept(o); err != nil {
				fmt.Fprintf(o.err(), "  not added: %v\n", err)
				code = 1
				continue
			}
			fmt.Fprintf(o.out(), "  added as %s\n", s.Name())
		}
	}
	if !*add {
		fmt.Fprintf(o.out(), "\n%s suggest --add adds them all. Nothing on the machine is changed either way.\n", o.name())
	}
	return code
}

// scriptWatch is the watch that looks at what a program in a cron folder
// makes, for the programs jobwatch knows.
var scriptWatch = map[string]Watch{
	"snapper":           {Name: "snapper-root", Kind: "snapper"},
	"etckeeper":         {Name: "etckeeper", Kind: "etckeeper"},
	"zfs-auto-snapshot": {Name: "zfs", Kind: "zfs"},
	"sanoid":            {Name: "sanoid", Kind: "plugin", Target: "sanoid --monitor-snapshots"},
	"timeshift":         {Name: "timeshift", Kind: "timeshift"},
}

// scriptTool is the known tool a cron folder's program is, or "".
func scriptTool(script string) string {
	for tool := range scriptWatch {
		if strings.HasPrefix(script, tool) || strings.HasPrefix(script, "0"+tool) {
			return tool
		}
	}
	return ""
}

// KnownScripts are the programs among scripts whose results Watch can
// look at on their own.
func KnownScripts(scripts []string) []string {
	var out []string
	for _, s := range scripts {
		if scriptTool(s) != "" {
			out = append(out, s)
		}
	}
	return out
}
