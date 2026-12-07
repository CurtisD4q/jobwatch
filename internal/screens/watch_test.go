package screens

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CurtisD4q/jobwatch/internal/jw"
	loom "github.com/CurtisD4q/min-loom"
)

// A watch is listed on the Watch page with what it saw, counts on the
// overview as a job does, and its own page says what it saw.
func TestWatchPage(t *testing.T) {
	// Nothing of the machine the test runs on: no timers, and an empty home.
	t.Setenv("HOME", t.TempDir())
	o := Options{Book: &loom.Book{Dir: t.TempDir(), Exec: timersExec{}}}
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
	// What is set up on the machine is offered, and adding it is one press.
	etc := t.TempDir()
	old := etcDir
	etcDir = etc
	t.Cleanup(func() { etcDir = old })
	if err := os.MkdirAll(filepath.Join(etc, "snapper", "configs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(etc, "snapper", "configs", "root"), []byte("SUBVOLUME=\"/\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if found := text(Watches(o)); !strings.Contains(found, "Found on this machine") || !strings.Contains(found, "+ Snapper's snapshots of root") || !strings.Contains(found, "2 watches") {
		t.Errorf("what was found is not offered:\n%s", found)
	}
	if len(Entries(o)) != 11 {
		t.Error("Watch is not on the home list")
	}
}
