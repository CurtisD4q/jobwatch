package screens

import (
	"testing"

	"github.com/CurtisD4q/min-kit/palettetest"
)

// Colours come from the theme, not from escape codes written here.
func TestPalette(t *testing.T) { palettetest.Check(t, "../..") }
