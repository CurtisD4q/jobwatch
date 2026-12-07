package screens

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/CurtisD4q/jobwatch/internal/jw"
	mint "github.com/CurtisD4q/min-kit"
	"github.com/CurtisD4q/min-tools/action"
)

// timerService is a service a systemd timer starts, in the system's
// journal or the person's own.
type timerService struct {
	Unit string
	User bool
}

// timerServices lists the services timers start: what is worth importing.
// It only reads; where systemctl cannot answer (a container, no systemd),
// the list is empty and a service can still be named by hand.
func timerServices(exec action.Executor) []timerService {
	var out []timerService
	seen := map[string]bool{}
	for _, user := range []bool{false, true} {
		argv := []string{"systemctl", "list-timers", "--all", "--no-legend"}
		if user {
			argv = []string{"systemctl", "--user", "list-timers", "--all", "--no-legend"}
		}
		r := exec.Run(context.Background(), action.Pipeline{{Argv: argv, Timeout: 10 * time.Second}})
		if r.Err != nil || r.Exit != 0 {
			continue
		}
		for _, line := range strings.Split(string(r.Stdout), "\n") {
			f := strings.Fields(line)
			if len(f) == 0 {
				continue
			}
			unit := f[len(f)-1]
			key := fmt.Sprint(user, unit)
			if strings.HasSuffix(unit, ".service") && !seen[key] {
				seen[key] = true
				out = append(out, timerService{Unit: unit, User: user})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Unit < out[j].Unit })
	return out
}

// Import reads history jobwatch did not record: a timer's service from the
// journal, or an rsync, rclone or cron log. The runs are kept apart from
// recorded ones and marked lower confidence; the log lines are not kept.
func Import(o Options) *mint.Screen {
	scr := &mint.Screen{Icon: "⇣", Title: "Import"}
	var services []timerService
	listed := false
	scr.Refresh = func(s *mint.Screen) {
		if !listed {
			services, listed = timerServices(o.Book.Exec), true
		}
		followed := map[string]bool{}
		list, _ := jw.LoadFollowed(o.jwOpts())
		for _, f := range list {
			if f.Kind == "timer" {
				followed[fmt.Sprint(f.User, f.Unit)] = true
			}
		}
		var journal []mint.Row
		for _, ts := range services {
			ts := ts
			where := "system"
			if ts.User {
				where = "yours"
			}
			on := followed[fmt.Sprint(ts.User, ts.Unit)]
			state := where
			if on {
				state = "✓ followed · " + where
			}
			journal = append(journal, mint.Action(mint.ActionOpts{ID: "imp-" + where + ts.Unit, Label: strings.TrimSuffix(ts.Unit, ".service"),
				Get: func() string { return state },
				OnActivate: func(ctx *mint.Ctx) {
					if on {
						stopFollowing(ctx, o, jw.TimerName(ts.Unit))
						return
					}
					followTimer(ctx, o, ts.Unit, ts.User)
				}}))
		}
		if len(journal) == 0 {
			journal = []mint.Row{mint.Note("No timers found here. Name a service below.")}
		}
		journal = append(journal, mint.Action(mint.ActionOpts{ID: "imp-named", Label: "A service by name…",
			OnActivate: func(ctx *mint.Ctx) {
				unit, ok := ctx.Prompt("Import a service", "Its name, such as backup.service", "")
				if !ok || strings.TrimSpace(unit) == "" {
					return
				}
				where, ok := ctx.Choose("Whose journal?", []string{"The system's", "Yours (a user service)"}, "")
				if !ok {
					return
				}
				followTimer(ctx, o, unit, strings.HasPrefix(where, "Yours"))
			}}))
		var logs []mint.Row
		for _, kind := range []string{"rsync", "rclone", "cron"} {
			kind := kind
			logs = append(logs, mint.Action(mint.ActionOpts{ID: "imp-log-" + kind, Label: kind + " log…",
				OnActivate: func(ctx *mint.Ctx) { importLog(ctx, o, kind) }}))
		}
		if len(list) > 0 {
			journal = append(journal, mint.Action(mint.ActionOpts{ID: "imp-refresh", Label: "Read the followed jobs again",
				Get: func() string { return plural(len(list), "job") },
				OnActivate: func(ctx *mint.Ctx) {
					problems := jw.Refresh(o.jwOpts())
					o.changed()
					if len(problems) > 0 {
						ctx.Message("Not everything could be read", strings.Join(problems, "\n"))
						return
					}
					ctx.Toast("Read " + plural(len(list), "followed job") + " again.")
				}}))
		}
		about := []mint.Row{caption("◌ Imported runs are kept apart from the runs jobwatch records, and marked lower confidence. A cron log has start times only, so it shows missed runs and nothing about how long they took. What the logs say is not kept.")}
		s.Sections = []mint.Section{
			{Name: "Timers: follow from the journal", Rows: append([]mint.Row{caption("A followed timer is read again on every check, so its history keeps up. Nothing is changed.")}, journal...)},
			{Name: "From a log file", Rows: logs},
			{Rows: about},
		}
	}
	return o.withKeys(scr)
}

// followTimer follows a timer's service and says what was read of it.
func followTimer(ctx *mint.Ctx, o Options, unit string, user bool) {
	followJob(ctx, o, jw.Followed{Kind: "timer", Unit: unit, User: user})
}

func followJob(ctx *mint.Ctx, o Options, f jw.Followed) {
	n, err := jw.Follow(o.jwOpts(), f)
	o.changed()
	name := f.Name
	if name == "" {
		name = jw.TimerName(f.Unit)
	}
	var notRead jw.NotRead
	switch {
	case errors.As(err, &notRead):
		ctx.Message("Following "+name, "It is followed, but not everything could be read yet: "+err.Error()+".")
	case err != nil:
		ctx.ToastError(err.Error())
	case n == 0:
		ctx.Toast("Following " + name + ". No runs in the journal yet.")
	default:
		ctx.Toast(fmt.Sprintf("Following %s: %s so far.", name, plural(n, "run")))
	}
}

func stopFollowing(ctx *mint.Ctx, o Options, name string) {
	if !ctx.Confirm("Stop following "+name+"?", "Its history is kept. The check will no longer read its new runs.") {
		return
	}
	if err := jw.Unfollow(o.jwOpts(), name); err != nil {
		ctx.ToastError(err.Error())
		return
	}
	o.changed()
	ctx.Toast("No longer following " + name + ".")
}

func importLog(ctx *mint.Ctx, o Options, kind string) {
	path, ok := ctx.Prompt("Import "+kind+" history", "The log file's path", "")
	path = strings.TrimSpace(path)
	if !ok || path == "" {
		return
	}
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, path[2:])
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		ctx.ToastError(err.Error())
		return
	}
	def := suggestName(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	name, ok := ctx.Prompt("Name the job", "A short name: lower-case letters, numbers and dashes", def)
	name = strings.TrimSpace(name)
	if !ok || name == "" {
		return
	}
	n, err := jw.ImportLog(o.jwOpts(), kind, name, string(b), o.now())
	o.changed()
	if err != nil {
		ctx.ToastError(err.Error())
		return
	}
	ctx.Toast(fmt.Sprintf("Imported %s of %s.", plural(n, "run"), name))
}
