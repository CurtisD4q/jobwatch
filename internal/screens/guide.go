package screens

import (
	"strings"
	"unicode/utf8"

	mint "github.com/CurtisD4q/min-kit"
)

// Guide is the short orientation: what jobwatch does, in a few steps, in
// plain words.
func Guide(o Options) *mint.Screen {
	var rows []mint.Row
	add := func(head, body string) {
		rows = append(rows, mint.Label(mint.StyleHeading, head))
		rows = append(rows, wrapped(body, "")...)
		rows = append(rows, mint.Spacer())
	}
	add("◇ What it is for", "Backups and syncs usually fail slowly: the data grows, runs take longer, the gap before the next job shrinks, until one runs into the next or is skipped. jobwatch reads how your jobs have been running and says, in a word, how each is doing, before that happens. It never changes a schedule.")
	add("① Add your jobs", "Add job lists your crontab: choose a line, and jobwatch shows the one change that records its runs, before and after, and changes it when you agree, with undo. The job still runs as before. Or put "+o.command()+" record NAME -- in front of a command yourself.")
	add("② Bring in what already happened", "Import reads a timer's service from the journal, or an rsync, rclone or cron log, so there is something to go on from the first day. Those runs are marked ◌, lower confidence.")
	add("③ Watch what leaves no run", "Watch is for backups jobwatch cannot time: a folder or drive of backups, snapshots (Snapper, Timeshift, ZFS, Btrfs), a repository (restic, Borg, Kopia), Syncthing, disk images on a drive you put away, dotfiles in Git. It lists what it finds already set up on this machine. Each is looked at on every check: is it fresh, is it there, is it full. Nothing is changed.")
	add("④ Try the check in shadow", "Check runs the check on a schedule. In shadow it writes what it would have sent and sends nothing: leave it for a week or two and compare with what really happened, then switch it to sending.")
	add("⑤ Read the overview", "Overview is the jobs, worst first, today's starts, and the check. A missed or failed run shows at once. Slowing down, running into the next job, and a step to a new level need some runs first, and say how sure they are.")
	add("⑥ Open a job for the evidence", "A job's screen has every finding with the numbers and the test behind it, its recent runs, and settings: mute a finding you know about, or delete the history.")
	add("◇ What it does not do", "It suggests; it never moves or stops a job. Respace shows start times that would overlap less, for you to change by hand. Contention between jobs is a hint, never proof: moving one job is the test.")
	rows = append(rows, mint.Label(mint.StyleHeading, "Every key"))
	rows = append(rows, wrapped("? opens this page from any screen.", "")...)
	for _, k := range guideKeys() {
		if k[0] == "" {
			rows = append(rows, mint.Spacer(), mint.Label(mint.StyleHeading, k[1]))
			continue
		}
		// A line of text, not a row to select: the guide is for reading.
		rows = append(rows, mint.Note(k[0]+strings.Repeat(" ", max(2, 16-utf8.RuneCountInString(k[0])))+k[1]))
	}
	rows = append(rows, mint.Spacer())
	rows = append(rows, wrapped("Set MIN_KEYS=emacs or vim for those key styles.", "")...)
	return o.withKeys(&mint.Screen{Icon: "?", Title: "Guide", Hints: " ↑↓ scroll   b back   q quit ", Sections: []mint.Section{{Rows: rows}}})
}

// guideKeys are every key, in groups (a group's name has no key):
// jobwatch's own, then the keys Mint gives every screen.
func guideKeys() [][2]string {
	keys := [][2]string{{"", "jobwatch, on every screen"}}
	for _, j := range jumps() {
		what := "open " + j.what
		if j.key == "?" {
			what = "this page"
		}
		keys = append(keys, [2]string{j.key, what})
	}
	return append(keys, [][2]string{
		{"r", "read the history and crontab again"},
		{"", "Moving"},
		{"↑ ↓", "move up and down"},
		{"PgUp PgDn", "a page at a time"},
		{"Home End", "the first or last row"},
		{"Tab  Shift+Tab", "the next or previous pane"},
		{"1 – 9", "go straight to a pane"},
		{"[  ]", "make the pane smaller or larger"},
		{"|", "hide or show the pane"},
		{"z", "the pane alone, filling the page; z again for every pane"},
		{"", "Rows"},
		{"Enter", "open the row, or change it"},
		{"Space", "tick or change the row"},
		{"← →", "change the row's value; on a wide table, scroll sideways"},
		{"H  L", "on a wide table, make the column narrower or wider"},
		{"y", "copy the row"},
		{"/", "filter the list: ↑ ↓ move, Enter keeps the filter, Esc clears it"},
		{"", "While changing a row"},
		{"type", "the new value"},
		{"Enter", "save it"},
		{"Esc", "leave it as it was"},
		{"", "In a pop-up"},
		{"← →", "choose between the answers"},
		{"y  n", "yes or no"},
		{"↑ ↓", "move in a list; type to filter it"},
		{"Enter", "confirm, select or dismiss"},
		{"Esc", "cancel"},
		{"", "Pages"},
		{"m", "the list of pages; Enter opens one, m or Esc closes the list"},
		{"b  Esc", "back"},
		{"q", "quit"},
		{"", "The mouse"},
		{"click", "choose a row; twice to open it"},
		{"wheel", "scroll"},
		{"drag", "a pane's title line to resize it, a scroll bar to scroll"},
		{"right button", "a menu for the row"},
	}...)
}
