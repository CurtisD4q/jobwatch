package screens

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CurtisD4q/jobwatch/internal/jw"
	loom "github.com/CurtisD4q/min-loom"
	"github.com/CurtisD4q/min-tools/run"
)

// A watch is listed on the Watch page with what it saw, counts on the
// overview as a job does, and its own page says what it saw.
func TestWatchPage(t *testing.T) {
	o := Options{Book: &loom.Book{Dir: t.TempDir(), Exec: run.Local{}}}
	empty := text(Watches(o))
	for _, w := range []string{"Nothing is watched yet", "A folder, repository or drive", "Snapper", "Déjà Dup", "ZFS snapshots", "Btrfs snapshots", "A monitoring plugin"} {
		if !strings.Contains(empty, w) {
			t.Errorf("lacks %q:\n%s", w, empty)
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "backup.tar"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := jw.AddWatch(o.jwOpts(), jw.Watch{Name: "offsite", Kind: "path", Target: dir, MaxAge: "1d"}); err != nil {
		t.Fatal(err)
	}
	if _, err := jw.AddWatch(o.jwOpts(), jw.Watch{Name: "usb", Kind: "path", Target: filepath.Join(dir, "nope")}); err != nil {
		t.Fatal(err)
	}
	frame := text(Watches(o))
	for _, w := range []string{"offsite", "usb", "It is not there", "Look at them all now", "Stop watching one"} {
		if !strings.Contains(frame, w) {
			t.Errorf("lacks %q:\n%s", w, frame)
		}
	}
	page := text(Evidence(o, "offsite"))
	if !strings.Contains(page, "Newest: backup.tar") || !strings.Contains(page, "Looked at") {
		t.Errorf("the watch's page does not say what it saw:\n%s", page)
	}
	if gone := text(Evidence(o, "usb")); !strings.Contains(gone, "unreachable") || !strings.Contains(gone, "not plugged in") {
		t.Errorf("the missing drive's page:\n%s", gone)
	}
	if len(Entries(o)) != 11 {
		t.Error("Watch is not on the home list")
	}
}
