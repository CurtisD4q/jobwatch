package jw

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSuggestFindsWhatIsSetUp(t *testing.T) {
	root := t.TempDir()
	etc, home := filepath.Join(root, "etc"), filepath.Join(root, "home")
	h := time.Hour
	tree(t, root, map[string]time.Duration{
		"etc/cron.d/timeshift-hourly": h, "etc/cron.d/timeshift-boot": h, "etc/cron.d/php": h,
		"etc/snapper/configs/root": h, "etc/snapper/configs/home": h,
		"etc/timeshift/timeshift.json": h, "etc/sanoid/sanoid.conf": h, "etc/.git/HEAD": h, "etc/etckeeper/etckeeper.conf": h,
		"var/spool/anacron/cron.daily":      30 * h,
		"home/.config/syncthing/config.xml": h, "home/.local/share/yadm/repo.git/HEAD": h, "home/.config/pika-backup/backup.json": h, "home/.config/kopia/repository.config": h,
		"mounts": h,
	})
	write := func(rel, body string) {
		if err := os.WriteFile(filepath.Join(root, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("etc/cron.d/timeshift-hourly", "0 * * * * root timeshift --check --scripted\n")
	write("etc/cron.d/timeshift-boot", "@reboot root sleep 10m && timeshift --create --scripted --tags B\n")
	write("etc/cron.d/php", "09,39 * * * * root [ -x /usr/lib/php/sessionclean ] && /usr/lib/php/sessionclean\n")
	write("mounts", "/dev/sda2 / btrfs rw,relatime 0 0\n/dev/sda2 /.snapshots btrfs rw 0 0\ntmpfs /tmp tmpfs rw 0 0\n")
	t.Setenv("HOME", home)
	timers := "Mon 2026-12-07 13:00:00 UTC 1h left Mon 2026-12-07 12:00:00 UTC 2min ago snapper-timeline.timer snapper-timeline.service\n" +
		"Tue 2026-12-08 00:00:00 UTC 11h left Mon 2026-12-07 00:00:00 UTC 12h ago logrotate.timer logrotate.service\n" +
		"Tue 2026-12-08 03:00:00 UTC 14h left Mon 2026-12-07 03:00:00 UTC 9h ago borgmatic.timer borgmatic.service\n"
	o := watchOpts(t, toolExec{"systemctl list-timers --all --no-legend": out(timers), "systemctl": {Exit: 1}})
	o.Etc, o.Mounts = etc, filepath.Join(root, "mounts")
	var buf strings.Builder
	o.Stdout, o.Stderr = &buf, &buf

	found := Suggest(o)
	names := map[string]string{}
	for _, s := range found {
		kind := "follow"
		if s.Watch != nil {
			kind = s.Watch.Kind
		}
		if s.Name() == "timeshift" { // the cron line and the watch share the name, so the job has both
			names["timeshift/"+kind] = kind
			continue
		}
		names[s.Name()] = kind
	}
	want := map[string]string{"snapper-timeline": "follow", "borgmatic": "follow", "timeshift/follow": "follow", "timeshift/timeshift": "timeshift", "timeshift-boot": "follow",
		"anacron-daily": "path", "snapper-root": "snapper", "snapper-home": "snapper", "sanoid": "plugin", "btrfs-root": "btrfs",
		"pika-backup": "process", "kopia": "kopia", "syncthing": "syncthing", "yadm": "yadm", "etckeeper": "etckeeper"}
	for n, k := range want {
		if names[n] != k {
			t.Errorf("%s: %q, want %s", n, names[n], k)
		}
	}
	for _, n := range []string{"logrotate", "php"} {
		if _, ok := names[n]; ok {
			t.Errorf("%s was suggested", n)
		}
	}
	if len(names) != len(want) {
		t.Errorf("%d suggestions, want %d: %v", len(names), len(want), names)
	}
	// Adding them all leaves nothing more to suggest, and the anacron
	// stamp, 30 hours old against 2 days, is fine.
	if code := Main([]string{"suggest", "--add"}, o); code != 0 && !strings.Contains(buf.String(), "added as") {
		t.Fatalf("suggest --add: %d\n%s", code, buf.String())
	}
	if again := Suggest(o); len(again) != 0 {
		t.Errorf("still suggested: %+v", again)
	}
	if r, ok := WatchResultOf(o, "anacron-daily"); !ok || kinds(r) != "" {
		t.Errorf("anacron: %+v", r)
	}
}

func TestCheckAsAPlugin(t *testing.T) {
	o := watchOpts(t, toolExec{"crit": {Exit: 2, Stdout: []byte("CRIT: pool is DEGRADED\n")}, "warn": {Exit: 1, Stdout: []byte("WARN: old\n")}, "fine": out("OK\n")})
	var buf strings.Builder
	o.Stdout, o.Stderr = &buf, &buf
	run := func() (int, string) {
		buf.Reset()
		code := Main([]string{"check", "--plugin"}, o)
		return code, strings.TrimSpace(buf.String())
	}
	if code, line := run(); code != 0 || !strings.HasPrefix(line, "OK - nothing to check yet") {
		t.Errorf("%d %s", code, line)
	}
	Main([]string{"watch", "plugin", "fine", "--name", "a"}, o)
	if code, line := run(); code != 0 || !strings.HasPrefix(line, "OK - all 1 fine | jobs=1 problems=0 warnings=0") {
		t.Errorf("%d %s", code, line)
	}
	Main([]string{"watch", "plugin", "warn", "--name", "b"}, o)
	if code, line := run(); code != 1 || !strings.HasPrefix(line, "WARNING - b unhealthy") {
		t.Errorf("%d %s", code, line)
	}
	Main([]string{"watch", "plugin", "crit", "--name", "c"}, o)
	if code, line := run(); code != 2 || !strings.HasPrefix(line, "CRITICAL - c unhealthy, b unhealthy | jobs=3 problems=1 warnings=1") {
		t.Errorf("%d %s", code, line)
	}
}
