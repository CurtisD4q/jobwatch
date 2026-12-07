package screens

import (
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

// runBar is a run's length as a slider, the knob as far along as the run
// is long beside the longest shown, so a slow night stands out down the
// column without reading it.
func runBar(secs, longest float64, width int) string {
	frac := 0.0
	if longest > 0 && secs > 0 {
		frac = secs / longest
	}
	return mint.SliderText(width, frac)
}
