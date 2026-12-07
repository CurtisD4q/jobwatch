package screens

import (
	"fmt"
	"strings"

	"github.com/CurtisD4q/jobwatch/internal/jw"
	mint "github.com/CurtisD4q/min-kit"
)

// watchChoices are the kinds of watch as the page offers them: in the
// order someone looks for them, each with what to ask for.
var watchChoices = []struct{ kind, label, ask, hint string }{
	{"path", "A folder, repository or drive…", "The folder", "Where the backups are, such as /mnt/backup. A restic, Borg, Kopia, duplicity, rdiff-backup, rsnapshot or Timeshift folder, or Clonezilla or Rescuezilla images, are read as what they are"},
	{"btrfs", "Btrfs snapshots…", "The filesystem", "Where it is mounted, such as /"},
	{"zfs", "ZFS snapshots and pools…", "A pool or dataset", "Such as tank/home. Leave empty for every pool"},
	{"lvm", "LVM snapshots…", "A volume group", "Leave empty for every one"},
	{"snapper", "Snapper…", "A Snapper configuration", "Leave empty for root"},
	{"timeshift", "Timeshift…", "Where its snapshots are", "Leave empty for the usual place"},
	{"dejadup", "Déjà Dup (Backups)", "", ""},
	{"restic", "restic, asking restic…", "The repository", "As restic's -r takes it, anywhere. A folder on this machine can be watched as a folder instead, with no password"},
	{"borg", "Borg, asking Borg…", "The repository", "As borg takes it, anywhere. A folder on this machine can be watched as a folder instead, with no passphrase"},
	{"kopia", "Kopia, asking Kopia", "", ""},
	{"git", "A Git folder of dotfiles or configuration…", "The folder", "A Git working folder, such as ~/dotfiles"},
	{"yadm", "yadm", "", ""},
	{"chezmoi", "chezmoi", "", ""},
	{"etckeeper", "etckeeper (/etc)", "", ""},
	{"syncthing", "Syncthing", "", ""},
	{"service", "A service that should be running…", "The systemd unit", "Such as lsyncd.service or zrepl.service. Put --user first for one of your own"},
	{"process", "A program that should be running…", "The program's name", "Such as dropbox, nextcloud, vorta or pika-backup-monitor"},
	{"plugin", "A monitoring plugin…", "The plugin and its arguments", "Such as sanoid --monitor-snapshots: exit 0 fine, 1 warning, 2 problem"},
	{"command", "A command that prints a time…", "The command and its arguments", "It prints when the newest backup was made: Unix seconds, or a date"},
}

// Watches is what jobwatch looks at on every check that is not a job it
// can time: a folder of backups, a pool of snapshots, a drive that has to
// be there. It lists each with what it last saw, and adds one.
func Watches(o Options) *mint.Screen {
	scr := &mint.Screen{Icon: "◎", Title: "Watch"}
	scr.Poll = o.live()
	// What is found on the machine is looked for when the page opens and
	// after something is added, not on every redraw.
	var found []jw.Suggestion
	looked := false
	scr.Refresh = func(s *mint.Screen) {
		jo := o.jwOpts()
		ws, err := jw.LoadWatches(jo)
		if err != nil {
			s.Sections = []mint.Section{{Rows: []mint.Row{mint.Note(err.Error())}}}
			return
		}
		_, rep, _, _ := o.check()
		intro := []mint.Row{caption("For what leaves no run to record: a program that schedules itself, snapshots, a drive that has to be plugged in. Each is looked at on every check: how old its newest backup is, whether it is there, how full it is. Nothing is changed.")}
		var list []mint.Row
		if len(ws) > 0 {
			cells := make([][]string, len(ws))
			for i, w := range ws {
				what := w.Kind
				if w.Target != "" {
					what += " " + w.Target
				}
				says := "not looked at yet"
				for _, st := range rep.Statuses {
					if st.Job == w.Name {
						says = st.State
						if st.Says != "" {
							says = st.Says
						}
					}
				}
				cells[i] = []string{w.Name, shorten(what, 34), shorten(says, 44)}
			}
			list = []mint.Row{
				mint.Table(mint.TableOpts{
					ID:      "watches",
					Rows:    cells,
					Columns: []mint.Column{{}, {Dim: true}, {Dim: true}},
					Mark: func(i int, _ []string) mint.Mark {
						for _, st := range rep.Statuses {
							if st.Job == ws[i].Name {
								return jobMark(st)
							}
						}
						return mint.Mark{Glyph: "○", Kind: mint.BadgeIdle}
					},
					OnSelect: func(ctx *mint.Ctx, i int, _ []string) { ctx.Push(Evidence(o, ws[i].Name)) },
				}),
				mint.Spacer(),
				mint.Action(mint.ActionOpts{ID: "watch-now", Label: "Look at them all now", Get: func() string { return watchCount(len(ws)) },
					OnActivate: func(ctx *mint.Ctx) {
						var err error
						ctx.Busy("Looking…", func() { _, err = jw.LookAll(jo) })
						o.changed()
						if err != nil {
							ctx.ToastError(err.Error())
							return
						}
						ctx.Toast("Looked at " + watchCount(len(ws)) + ".")
					}}),
				mint.Action(mint.ActionOpts{ID: "watch-stop", Label: "Stop watching one…",
					OnActivate: func(ctx *mint.Ctx) {
						names := make([]string, len(ws))
						for i, w := range ws {
							names[i] = w.Name
						}
						name, ok := ctx.Choose("Stop watching", names, "What it saw is forgotten. Nothing else is changed")
						if !ok {
							return
						}
						if err := jw.RemoveWatch(jo, name); err != nil {
							ctx.ToastError(err.Error())
							return
						}
						o.changed()
						ctx.Toast("No longer watching " + name + ".")
					}}),
			}
		} else {
			list = []mint.Row{caption("Nothing is watched yet.")}
		}
		var add []mint.Row
		for _, c := range watchChoices {
			c := c
			if _, _, ok := jw.WatchKindInfo(c.kind); !ok {
				continue
			}
			add = append(add, mint.Action(mint.ActionOpts{ID: "watch-add-" + c.kind, Label: c.label,
				OnActivate: func(ctx *mint.Ctx) { addWatch(ctx, o, c.kind, c.ask, c.hint) }}))
		}
		s.Sections = []mint.Section{{Rows: intro}, {Name: "Watching", Rows: list}}
		if !looked {
			found, looked = jw.Suggest(jo), true
		}
		if len(found) > 0 {
			sug := []mint.Row{caption("Backups, snapshots and sync already set up here. Adding one changes nothing on the machine.")}
			for i, sg := range found {
				sg := sg
				verb := "watch"
				if sg.Follow != nil {
					verb = "follow"
				}
				sug = append(sug, mint.Action(mint.ActionOpts{ID: fmt.Sprintf("watch-found-%d", i), Label: "+ " + sg.What, Get: func() string { return verb },
					OnActivate: func(ctx *mint.Ctx) {
						var err error
						ctx.Busy("Looking…", func() { err = sg.Accept(jo) })
						looked = false
						o.changed()
						if err != nil {
							ctx.ToastError(err.Error())
							return
						}
						ctx.Toast("Added as " + sg.Name() + ".")
					}}))
			}
			if len(found) > 1 {
				sug = append(sug, mint.Action(mint.ActionOpts{ID: "watch-found-all", Label: "Add them all", Get: func() string { return plural(len(found), "thing") },
					OnActivate: func(ctx *mint.Ctx) {
						failed := 0
						ctx.Busy("Looking…", func() {
							for _, sg := range found {
								if sg.Accept(jo) != nil {
									failed++
								}
							}
						})
						looked = false
						o.changed()
						if failed > 0 {
							ctx.ToastWarn(fmt.Sprintf("%d could not be added.", failed))
							return
						}
						ctx.Toast("Added.")
					}}))
			}
			s.Sections = append(s.Sections, mint.Section{Name: "Found on this machine", Rows: sug})
		}
		s.Sections = append(s.Sections, mint.Section{Name: "Watch something", Rows: add})
	}
	return o.withKeys(scr)
}

// addWatch asks for a watch's target, name and allowed age, adds it, and
// says what it saw.
func addWatch(ctx *mint.Ctx, o Options, kind, ask, hint string) {
	target := ""
	if ask != "" {
		var ok bool
		if target, ok = ctx.Prompt(ask, hint, ""); !ok {
			return
		}
		target = strings.TrimSpace(target)
	}
	def := kind
	if target != "" {
		def = suggestName(target)
	}
	name, ok := ctx.Prompt("Name it", "A short name. The name of a job adds what this sees to that job", def)
	name = strings.TrimSpace(name)
	if !ok || name == "" {
		return
	}
	age := ""
	// An age is asked where no news is bad news: not of a program that
	// only has to be running, nor of configuration that may simply not
	// have changed.
	if !map[string]bool{"plugin": true, "service": true, "process": true, "git": true, "yadm": true, "chezmoi": true, "etckeeper": true}[kind] {
		age, ok = ctx.Prompt("How old may the newest be?", "Such as 26h for a daily backup, or 8d for a weekly one. Leave empty not to judge its age", "")
		if !ok {
			return
		}
	}
	removable := false
	if kind == "path" || kind == "timeshift" {
		removable = ctx.Ask("Is it always there?", "A drive that is put away between backups is not a problem while it is away: jobwatch goes by what it saw when the drive was last attached.", []string{"Always there", "On a drive I put away"}, 0) == 1
	}
	var res jw.WatchResult
	var err error
	ctx.Busy("Looking…", func() {
		res, err = jw.AddWatch(o.jwOpts(), jw.Watch{Name: name, Kind: kind, Target: target, MaxAge: strings.TrimSpace(age), Removable: removable})
	})
	o.changed()
	if err != nil {
		ctx.ToastError(err.Error())
		return
	}
	lines := append([]string{}, res.Facts...)
	for _, f := range res.Findings {
		lines = append(lines, fmt.Sprintf("%s: %s", f.Level, f.Says))
	}
	if len(lines) == 0 {
		lines = []string{"Nothing to say about it yet."}
	}
	ctx.Message("Watching "+name, strings.Join(lines, "\n"))
}

func watchCount(n int) string {
	if n == 1 {
		return "1 watch"
	}
	return fmt.Sprintf("%d watches", n)
}
