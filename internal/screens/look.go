package screens

import (
	"strings"

	jobhealth "github.com/CurtisD4q/min-jobhealth"
	mint "github.com/CurtisD4q/min-kit"
)

// The page bodies share a small vocabulary, so a glance means the same
// thing everywhere:
//
//	!  a problem      ●  a warning      ○  new, or a note
//	✓  fine           ✕  a run that failed     ◌  read from an outside log
//
// Text that explains or qualifies is muted (a caption); what matters is in
// the body colour; a heading names the thing it heads.

// levelGlyph is the mark for a finding of this level, the same marks the
// job list uses.
func levelGlyph(l jobhealth.Level) string {
	switch l {
	case jobhealth.Problem:
		return "!"
	case jobhealth.Warn:
		return "●"
	}
	return "○"
}

// stateGlyph is the mark for a job's state, as in the list.
func stateGlyph(st jobhealth.Status) string { return jobMark(st).Glyph }

// caption is a line in the muted colour: what explains rather than says.
func caption(text string) mint.Row { return mint.Label(mint.StyleCaption, text) }

// tree hangs details off the line above them, as a finding's evidence:
//
//	├ Last success: Sat 5 Dec 02:46
//	╰ Last attempt: Sun 6 Dec 02:00
func tree(lines []string) []mint.Row {
	rows := make([]mint.Row, 0, len(lines))
	for i, l := range lines {
		branch := "├ "
		if i == len(lines)-1 {
			branch = "╰ "
		}
		rows = append(rows, caption(branch+l))
	}
	return rows
}

// runBar is a run's length as a short rule, to scale with the longest run
// shown, so a slow night stands out down the column without reading it.
func runBar(secs, longest float64, width int) string {
	if longest <= 0 || secs <= 0 {
		return ""
	}
	n := secs / longest * float64(width)
	full := int(n)
	s := strings.Repeat("━", full)
	if n-float64(full) >= 0.5 || full == 0 {
		s += "╸"
	}
	return s
}
