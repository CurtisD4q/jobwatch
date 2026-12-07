package screens

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CurtisD4q/jobwatch/internal/jw"
	loom "github.com/CurtisD4q/min-loom"
	"github.com/CurtisD4q/min-tools/action"
)

// timersExec answers systemctl list-timers, for the system and the user.
type timersExec struct{ system, user string }

func (e timersExec) Run(_ context.Context, p action.Pipeline) action.Result {
	argv := p[0].Argv
	if argv[0] != "systemctl" {
		return action.Result{}
	}
	if len(argv) > 1 && argv[1] == "--user" {
		return action.Result{Stdout: []byte(e.user)}
	}
	return action.Result{Stdout: []byte(e.system)}
}

const systemTimers = `Sun 2026-11-22 03:00:00 GMT 1h 40min left Sat 2026-11-21 03:00:02 GMT 22h ago backup.timer backup.service
Sun 2026-11-22 00:00:00 GMT 59min left  Sat 2026-11-21 00:00:01 GMT 1h ago  logrotate.timer logrotate.service
`
const userTimers = `Sun 2026-11-22 04:30:00 GMT 3h left Sat 2026-11-21 04:30:00 GMT 20h ago photos.timer photos.service
`

func TestTimerServices(t *testing.T) {
	got := timerServices(timersExec{system: systemTimers, user: userTimers})
	want := []timerService{{"backup.service", false}, {"logrotate.service", false}, {"photos.service", true}}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%+v", got)
		}
	}
	if len(timerServices(timersExec{})) != 0 {
		t.Fatal("services from nothing")
	}
}

func TestImportScreen(t *testing.T) {
	o := Options{Book: &loom.Book{Dir: t.TempDir(), Exec: timersExec{system: systemTimers, user: userTimers}}}
	frame := text(Import(o))
	for _, w := range []string{"follow from the journal", "backup", "system", "photos", "yours", "A service by name", "rsync log", "cron log", "lower confidence"} {
		if !strings.Contains(frame, w) {
			t.Errorf("lacks %q:\n%s", w, frame)
		}
	}
	empty := text(Import(Options{Book: &loom.Book{Dir: t.TempDir(), Exec: timersExec{}}}))
	if !strings.Contains(empty, "No timers found here") {
		t.Fatal(empty)
	}
	// Where lines break depends on the width, so compare the words.
	if g := strings.Join(strings.Fields(text(Guide(o))), " "); !strings.Contains(g, "① Add your jobs") || !strings.Contains(g, "It never changes a") {
		t.Fatal(g)
	}
}

// A followed timer is marked on the Import page, and the system's cron
// lines are listed on Add job, each with where it stands.
func TestFollowedShowsOnTheScreens(t *testing.T) {
	o := Options{Book: &loom.Book{Dir: t.TempDir(), Exec: timersExec{system: systemTimers, user: userTimers}}}
	if _, err := jw.Follow(o.jwOpts(), jw.Followed{Kind: "timer", Unit: "backup.service"}); err != nil {
		var nr jw.NotRead
		if !errors.As(err, &nr) {
			t.Fatal(err)
		}
	}
	frame := text(Import(o))
	for _, w := range []string{"✓ followed · system", "Read the followed jobs again"} {
		if !strings.Contains(frame, w) {
			t.Errorf("lacks %q:\n%s", w, frame)
		}
	}

	etc := t.TempDir()
	old := etcDir
	etcDir = etc
	t.Cleanup(func() { etcDir = old })
	if err := os.MkdirAll(filepath.Join(etc, "cron.d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(etc, "cron.d", "timeshift-hourly"), []byte("0 * * * * root timeshift --check --scripted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(etc, "crontab"), []byte("25 6 * * * root test -x /usr/sbin/anacron || run-parts /etc/cron.daily\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(etc, "anacrontab"), []byte("1\t5\tcron.daily\trun-parts --report /etc/cron.daily\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := jw.Follow(o.jwOpts(), jw.Followed{Name: "timeshift", Kind: "cron", As: "root", Command: "timeshift --check --scripted"}); err != nil {
		t.Fatal(err)
	}
	frame = text(AddJobs(o))
	for _, w := range []string{"System cron", "timeshift --check --scripted", "followed as timeshift", "handed to anacron", "every day", "anacron's cron.daily"} {
		if !strings.Contains(frame, w) {
			t.Errorf("lacks %q:\n%s", w, frame)
		}
	}
}
