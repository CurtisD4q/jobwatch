package jw

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

)

// The configuration and answers are as Syncthing 1.27 gives them.
func TestSyncthingWatch(t *testing.T) {
	dir := t.TempDir()
	docs, photos := filepath.Join(dir, "docs"), filepath.Join(dir, "photos")
	tree(t, dir, map[string]time.Duration{"docs/a.txt": time.Hour, "docs/sub/notes.sync-conflict-20261207-010203-ABCDEFG.txt": time.Hour, "docs/.stversions/old.sync-conflict-1.txt": time.Hour, "photos/p.jpg": time.Hour})
	conf := filepath.Join(dir, "config.xml")
	xml := `<configuration version="37">
    <folder id="docs" label="Documents" path="` + docs + `" type="sendreceive"><device id="ME"></device><device id="LAPTOP"></device><paused>false</paused></folder>
    <folder id="photos" label="" path="` + photos + `" type="sendreceive"><paused>false</paused></folder>
    <folder id="old" label="Old" path="/nowhere"><paused>true</paused></folder>
    <device id="ME" name="desk"><address>dynamic</address></device>
    <device id="LAPTOP" name="laptop"><address>dynamic</address></device>
    <device id="PHONEID" name="phone"><address>dynamic</address></device>
    <gui enabled="true" tls="false"><address>0.0.0.0:8384</address><apikey>secret</apikey></gui>
</configuration>`
	if err := os.WriteFile(conf, []byte(xml), 0o600); err != nil {
		t.Fatal(err)
	}
	ago := func(d time.Duration) string { return watchNow.Add(-d).Format(time.RFC3339) }
	pages := map[string]string{
		"/rest/system/status":           `{"myID":"ME","uptime":100}`,
		"/rest/db/status?folder=docs":   `{"state":"idle","stateChanged":"` + ago(5*time.Hour) + `","needFiles":3,"needDeletes":1,"pullErrors":0,"errors":0}`,
		"/rest/db/status?folder=photos": `{"state":"idle","stateChanged":"` + ago(time.Hour) + `","needFiles":0,"pullErrors":2,"errors":2}`,
		"/rest/system/connections":      `{"connections":{"LAPTOP":{"connected":false,"paused":false},"PHONEID":{"connected":false}},"total":{}}`,
		"/rest/stats/device":            `{"LAPTOP":{"lastSeen":"` + ago(50*time.Hour) + `","lastConnectionDurationS":10},"PHONEID":{"lastSeen":"1970-01-01T00:00:00Z"}}`,
	}
	var asked []string
	o := watchOpts(t, nil)
	o.HTTPGet = func(u string, h map[string]string) ([]byte, error) {
		asked = append(asked, u)
		if h["X-API-Key"] != "secret" {
			return nil, errors.New("no key")
		}
		page, ok := pages[strings.TrimPrefix(u, "http://127.0.0.1:8384")]
		if !ok {
			return nil, errors.New("404 " + u)
		}
		return []byte(page), nil
	}
	r := Look(o, Watch{Kind: "syncthing", Target: conf, MaxAge: "1d"})
	got := kinds(r)
	for _, want := range []string{"stopped:warning", "out of sync:warning", "conflict:warning", "stale:problem"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %s: %s", want, got)
		}
	}
	all := facts(r)
	for _, f := range r.Findings {
		all += "\n" + f.Says + "\n" + strings.Join(f.Evidence, "\n")
	}
	for _, want := range []string{"0 of 3 folders in step", "0 of 2 other devices connected", "Away: laptop, last seen 50 hours ago", "Away: phone, never seen",
		"Folder Documents is waiting for 4 changes", "Folder photos has 2 files it could not sync", "Folder Documents has 1 conflicted copy", "sub/notes.sync-conflict", "Folder Old is paused"} {
		if !strings.Contains(all, want) {
			t.Errorf("lacks %q:\n%s", want, all)
		}
	}
	// Not running: one finding, and no judgement of anything else.
	o.HTTPGet = func(string, map[string]string) ([]byte, error) { return nil, errors.New("connection refused") }
	if r := Look(o, Watch{Kind: "syncthing", Target: conf, MaxAge: "1d"}); kinds(r) != "stopped:problem" {
		t.Errorf("not running: %s", kinds(r))
	}
	// The real getter asks this machine only.
	if _, err := localGet("http://example.com:8384/rest/system/status", nil); err == nil || !strings.Contains(err.Error(), "not on this machine") {
		t.Errorf("asked another machine: %v", err)
	}
}

func TestServiceAndProcessWatches(t *testing.T) {
	o := watchOpts(t, toolExec{
		"systemctl is-active lsyncd.service":        out("active\n"),
		"systemctl is-active zrepl.service":         {Exit: 3, Stdout: []byte("failed\n")},
		"systemctl --user is-active rclone.service": {Exit: 3, Stdout: []byte("inactive\n")},
		"systemctl is-active x.service":             {Exit: 1, Stderr: []byte("System has not been booted with systemd as init system (PID 1). Can't operate.\n")},
		"pgrep -x dropbox":                          out("4242\n"),
		"pgrep -x vorta":                            {Exit: 1},
		"pgrep -f vorta":                            out("777\n"),
		"pgrep -x nextcloud":                        {Exit: 1},
		"pgrep -f nextcloud":                        out(itoa(os.Getpid()) + "\n"),
	})
	for target, want := range map[string]string{"lsyncd.service": "", "zrepl.service": "stopped:problem", "--user rclone.service": "stopped:problem", "x.service": "unchecked:warning"} {
		if r := Look(o, Watch{Kind: "service", Target: target}); kinds(r) != want {
			t.Errorf("service %s: %s, want %q", target, kinds(r), want)
		}
	}
	for target, want := range map[string]string{"dropbox": "", "vorta": "", "nextcloud": "stopped:problem"} {
		if r := Look(o, Watch{Kind: "process", Target: target}); kinds(r) != want {
			t.Errorf("process %s: %s, want %q", target, kinds(r), want)
		}
	}
}
