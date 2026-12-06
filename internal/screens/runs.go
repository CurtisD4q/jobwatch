package screens

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	mint "github.com/CurtisD4q/min-kit"
	loom "github.com/CurtisD4q/min-loom"
)

const sparkBlocks = "▁▂▃▄▅▆▇█"

// sparkline draws values oldest to newest, one block each, as bars from
// zero to the longest (█), so lengths that are nearly the same look the
// same rather than being stretched to fill the height.
func sparkline(vals []float64) string {
	if len(vals) == 0 {
		return ""
	}
	hi := 0.0
	for _, v := range vals {
		hi = math.Max(hi, v)
	}
	blocks := []rune(sparkBlocks)
	var b strings.Builder
	for _, v := range vals {
		i := len(blocks) - 1
		if hi > 0 {
			i = int(math.Round(math.Max(v, 0) / hi * float64(len(blocks)-1)))
		}
		b.WriteRune(blocks[i])
	}
	return b.String()
}

// size says a number of bytes the way df -h does.
func size(b int64) string {
	if b <= 0 {
		return ""
	}
	f := float64(b)
	for _, u := range []string{"B", "kB", "MB", "GB", "TB"} {
		if f < 1000 || u == "TB" {
			if f < 10 && u != "B" {
				return fmt.Sprintf("%.1f %s", f, u)
			}
			return fmt.Sprintf("%.0f %s", f, u)
		}
		f /= 1000
	}
	return ""
}

func length(d time.Duration) string {
	switch {
	case d <= 0:
		return "—"
	case d < time.Minute:
		return d.Round(time.Second).String()
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Round(time.Minute)/time.Minute))
	}
	return fmt.Sprintf("%.1f h", d.Hours())
}

// result is how a run went, in a word or two.
func result(r loom.Run) string {
	switch {
	case r.Skip != "":
		return "skipped"
	case r.State == "running":
		return "running"
	case r.State == "lost":
		return "lost"
	case r.OK:
		return "done"
	}
	for _, s := range r.Steps {
		if s.Exit != 0 {
			return fmt.Sprintf("failed (exit %d)", s.Exit)
		}
	}
	return "failed"
}

// runRows are a job's recent runs, newest first, with a line drawing the
// lengths of the successful ones. Each run opens what it ran and the end of
// what it printed (kept unless the job stores no output).
func runRows(o Options, name string) []mint.Row {
	runs, err := o.Book.History(name, 30)
	if err != nil || len(runs) == 0 {
		return mint.Empty(mint.EmptyOpts{Icon: "◇", Title: "No runs recorded", Text: "This job's runs appear here, newest first, as each one ends."})
	}
	var lens []float64
	var lo, hi time.Duration
	for i := len(runs) - 1; i >= 0; i-- { // oldest first
		r := runs[i]
		if !r.OK || r.Skip != "" {
			continue
		}
		d := r.Duration()
		lens = append(lens, d.Seconds())
		if lo == 0 || d < lo {
			lo = d
		}
		if d > hi {
			hi = d
		}
	}
	var rows []mint.Row
	if len(lens) >= 2 {
		rows = append(rows, caption("Length of each run, oldest to newest"),
			mint.Note(fmt.Sprintf("%s  %s – %s", sparkline(lens), length(lo), length(hi))))
		rows = append(rows, mint.Action(mint.ActionOpts{ID: "chart", Label: "Chart the lengths", Hint: "as a line",
			OnActivate: func(ctx *mint.Ctx) { ctx.Push(LengthChart(o, name)) }}))
		rows = append(rows, mint.Spacer())
	}
	shown := runs
	if len(shown) > 12 {
		shown = shown[:12]
	}
	// Each run is a row: its mark, when, how long, that length as a rule
	// to scale with the longest shown, its size and how it went. Enter
	// opens what it ran and the end of what it printed.
	longest := 0.0
	for _, r := range shown {
		longest = math.Max(longest, r.Duration().Seconds())
	}
	// On a narrow screen (a phone) the rule and the size give way, so
	// when, how long and how it went are never cut off.
	narrow := termCols() < 80
	cells := make([][]string, len(shown))
	for i, r := range shown {
		if narrow {
			cells[i] = []string{r.Start.Local().Format("2 Jan 15:04"), length(r.Duration()), result(r)}
			continue
		}
		cells[i] = []string{r.Start.Local().Format("Mon 2 Jan 15:04"), length(r.Duration()),
			runBar(r.Duration().Seconds(), longest, 12), size(r.Bytes), result(r)}
	}
	cols := []mint.Column{{}, {Right: true}, {Dim: true}, {Dim: true, Right: true}, {Dim: true}}
	if narrow {
		cols = []mint.Column{{}, {Right: true}, {Dim: true}}
	}
	rows = append(rows, mint.Table(mint.TableOpts{
		ID:      "runs",
		Rows:    cells,
		Columns: cols,
		Mark:    func(i int, _ []string) mint.Mark { return runMark(shown[i]) },
		OnSelect: func(ctx *mint.Ctx, i int, _ []string) {
			r := shown[i]
			ctx.Message(r.Start.Local().Format("Mon 2 Jan 15:04"), runDetail(r))
		},
	}))
	return rows
}

// runMark is a run's mark: ✓ done, ✕ failed or lost, ● still running, ○
// skipped.
func runMark(r loom.Run) mint.Mark {
	switch res := result(r); {
	case res == "done":
		return mint.Mark{Glyph: "✓", Kind: mint.BadgeOK}
	case res == "running":
		return mint.Mark{Glyph: "●", Kind: mint.BadgeInfo}
	case res == "skipped":
		return mint.Mark{Glyph: "○", Kind: mint.BadgeIdle}
	}
	return mint.Mark{Glyph: "✕", Kind: mint.BadgeError}
}

// runDetail is one run in full: how it went, each step's command and exit,
// and the end of what a failed step printed.
func runDetail(r loom.Run) string {
	var b strings.Builder
	b.WriteString(r.Summary() + "\n")
	if r.By != "" {
		b.WriteString("Started by: " + r.By + "\n")
	}
	if s := size(r.Bytes); s != "" {
		fmt.Fprintf(&b, "Data: %s", s)
		if r.Files > 0 {
			fmt.Fprintf(&b, " in %d files", r.Files)
		}
		b.WriteString("\n")
	}
	if r.Confidence == "low" {
		b.WriteString("Read from an outside log, so lower confidence.\n")
	}
	for _, s := range r.Steps {
		fmt.Fprintf(&b, "\n%s: %s\n", s.Label, s.Command)
		if s.Exit != 0 {
			fmt.Fprintf(&b, "Exit %d\n", s.Exit)
		}
		if s.Error != "" {
			b.WriteString(s.Error + "\n")
		}
		if out := strings.TrimSpace(s.Output); out != "" && (s.Exit != 0 || s.Error != "") {
			lines := strings.Split(out, "\n")
			if len(lines) > 12 {
				lines = lines[len(lines)-12:]
			}
			b.WriteString("It printed (the end):\n" + strings.Join(lines, "\n") + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// runLengths are how long a job's runs that finished took, oldest first,
// from its last n runs, with the unit they are given in: seconds for a
// quick job, minutes for a longer one, hours beyond that.
func runLengths(o Options, name string, n int) (vals []float64, unit string) {
	runs, _ := o.Book.History(name, n)
	hi := 0.0
	for i := len(runs) - 1; i >= 0; i-- {
		if r := runs[i]; r.OK && r.Skip == "" {
			v := r.Duration().Seconds()
			vals = append(vals, v)
			hi = math.Max(hi, v)
		}
	}
	div := 1.0
	switch unit = " s"; {
	case hi >= 2*3600:
		div, unit = 3600, " h"
	case hi >= 120:
		div, unit = 60, " min"
	}
	for i := range vals {
		vals[i] /= div
	}
	return vals, unit
}

// LengthChart is a job's run lengths as a line, over its last 120 runs:
// the same as the row of blocks in Runs, with room to see a trend. It
// reads the history each time it is drawn, so a run that ends shows up.
func LengthChart(o Options, name string) *mint.Screen {
	_, unit := runLengths(o, name, 120)
	return &mint.Screen{
		Title: "Lengths of " + name, Boxed: true, TopTitle: "Runs that finished",
		Sections: []mint.Section{{Rows: []mint.Row{
			mint.Note("Runs that finished, oldest on the left. Green is the usual length, amber a third longer, red two thirds longer."),
			mint.Value(mint.ValueOpts{Label: "Runs drawn", Flash: true, Get: func() string {
				v, _ := runLengths(o, name, 120)
				if len(v) == 0 {
					return "none yet"
				}
				lo, hi := v[0], v[0]
				for _, x := range v {
					lo, hi = math.Min(lo, x), math.Max(hi, x)
				}
				return fmt.Sprintf("%d · %.0f to %.0f%s", len(v), lo, hi, unit)
			}}),
		}}},
		Panes: []*mint.Pane{{Title: "How long it took", Draw: func(p *mint.Paint, _ bool) {
			// The line is green at the job's usual length, amber once a run
			// took a third longer than usual and red at two thirds longer.
			v, unit := runLengths(o, name, 120)
			w, h := p.Size()
			if len(v) == 0 || w < 12 || h < 2 {
				p.Text(1, 0, "Nothing to plot yet.", mint.RoleMuted)
				return
			}
			lo, hi := v[0], v[0]
			for _, x := range v {
				lo, hi = math.Min(lo, x), math.Max(hi, x)
			}
			top, bottom := fmt.Sprintf("%.0f%s", hi, unit), fmt.Sprintf("%.0f%s", lo, unit)
			gutter := max(len(top), len(bottom)) + 2
			p.Text(1, 0, top, mint.RoleMuted)
			p.Text(1, h-1, bottom, mint.RoleMuted)
			usual := usualLength(v)
			p.PlotLevels(gutter, 0, w-gutter, h, v, mint.Levels{Warn: usual * 4 / 3, Bad: usual * 5 / 3})
		}}},
	}
}

// usualLength is the middle of the lengths: half the runs took less.
func usualLength(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	return s[len(s)/2]
}
