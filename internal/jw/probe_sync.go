package jw

import (
	"context"
	"strconv"

	"crypto/tls"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"github.com/CurtisD4q/min-tools/action"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	jobhealth "github.com/CurtisD4q/min-jobhealth"
)

// Sync that never finishes.
//
// A sync program that runs all the time has no run to record: Syncthing,
// a desktop client for a cloud drive, lsyncd. What can be asked is
// whether it is running, whether it is in step, and whether it has
// anything it could not do.

func init() {
	watchKinds["syncthing"] = watchKind{Target: "optional: its config.xml, when not in the usual place", What: "Syncthing: each folder in step or not, files it could not sync, conflicted copies, and devices not seen", probe: probeSyncthing}
	watchKinds["service"] = watchKind{Target: "a systemd unit, such as lsyncd.service (add --user before it for one of your own)", What: "a service that should always be running", probe: probeService}
	watchKinds["process"] = watchKind{Target: "a program's name, such as dropbox or nextcloud", What: "a program that should always be running, such as a desktop sync client or a backup app that only works while open", probe: probeProcess}
}

// What a sync watch's findings are about.
const (
	OutOfSync = "out of sync" // there is something it has not synced
	Conflict  = "conflict"    // two devices changed a file, and both copies were kept
	Stopped   = "stopped"     // it is not running
)

// httpGet fetches a page from a program on this machine. Tests replace it.
type httpGetter func(rawURL string, header map[string]string) ([]byte, error)

func (o Options) get() httpGetter {
	if o.HTTPGet != nil {
		return o.HTTPGet
	}
	return localGet
}

// localGet asks a program on this machine, and nowhere else: a watch is
// given an API key, and that is not sent off the machine.
func localGet(rawURL string, header map[string]string) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, fmt.Errorf("%s is not on this machine: jobwatch asks only programs running here", host)
	}
	// A program's own page on this machine has a certificate it made itself.
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("it answered %s", resp.Status)
	}
	return b, nil
}

type syncthingConfig struct {
	Folders []struct {
		ID     string `xml:"id,attr"`
		Label  string `xml:"label,attr"`
		Path   string `xml:"path,attr"`
		Paused bool   `xml:"paused"`
	} `xml:"folder"`
	Devices []struct {
		ID   string `xml:"id,attr"`
		Name string `xml:"name,attr"`
	} `xml:"device"`
	GUI struct {
		TLS     bool   `xml:"tls,attr"`
		Address string `xml:"address"`
		APIKey  string `xml:"apikey"`
	} `xml:"gui"`
}

// probeSyncthing asks Syncthing, on this machine, how each folder stands.
// The key it needs is read from Syncthing's own configuration, which
// belongs to the account that runs it.
func probeSyncthing(o Options, w Watch, r *WatchResult) {
	paths := []string{expandHome(w.Target)}
	if w.Target == "" {
		home, _ := os.UserHomeDir()
		state := os.Getenv("XDG_STATE_HOME")
		if state == "" {
			state = filepath.Join(home, ".local", "state")
		}
		paths = []string{filepath.Join(state, "syncthing", "config.xml"), filepath.Join(home, ".config", "syncthing", "config.xml")}
	}
	var conf syncthingConfig
	found := ""
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if err := xml.Unmarshal(b, &conf); err != nil {
			r.find(Unchecked, jobhealth.Warn, "Syncthing's configuration could not be read", p, err.Error())
			return
		}
		found = p
		break
	}
	if found == "" {
		r.find(Unchecked, jobhealth.Warn, "Syncthing's configuration was not found", "Looked in "+strings.Join(paths, " and "), "It belongs to the account that runs Syncthing: run the check as that account, or give the watch the file")
		return
	}
	scheme := "http"
	if conf.GUI.TLS {
		scheme = "https"
	}
	addr := conf.GUI.Address
	if strings.HasPrefix(addr, "0.0.0.0:") || strings.HasPrefix(addr, "[::]:") || strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1:" + addr[strings.LastIndexByte(addr, ':')+1:]
	}
	base := scheme + "://" + addr
	ask := func(path string, into any) error {
		b, err := o.get()(base+path, map[string]string{"X-API-Key": conf.GUI.APIKey})
		if err != nil {
			return err
		}
		return json.Unmarshal(b, into)
	}
	var me struct {
		MyID string `json:"myID"`
	}
	if err := ask("/rest/system/status", &me); err != nil {
		r.find(Stopped, jobhealth.Problem, "Syncthing is not answering", err.Error(), "Asked "+base, "It syncs only while it runs")
		return
	}
	inStep := 0
	for _, f := range conf.Folders {
		name := f.Label
		if name == "" {
			name = f.ID
		}
		if f.Paused {
			r.find(Stopped, jobhealth.Warn, "Folder "+name+" is paused", "Nothing in it is synced until it is resumed")
			continue
		}
		var st struct {
			State        string    `json:"state"`
			StateChanged time.Time `json:"stateChanged"`
			NeedFiles    int       `json:"needFiles"`
			NeedDeletes  int       `json:"needDeletes"`
			PullErrors   int       `json:"pullErrors"`
			Error        string    `json:"error"`
		}
		if err := ask("/rest/db/status?folder="+url.QueryEscape(f.ID), &st); err != nil {
			r.find(Unchecked, jobhealth.Warn, "Folder "+name+" could not be asked about", err.Error())
			continue
		}
		waiting := st.NeedFiles + st.NeedDeletes
		switch {
		case st.State == "error" || st.Error != "":
			why := st.Error
			if why == "" {
				why = "Syncthing gives no reason"
			}
			r.find(Unhealthy, jobhealth.Problem, "Folder "+name+" has stopped on an error", why)
		case st.PullErrors > 0:
			r.find(OutOfSync, jobhealth.Warn, fmt.Sprintf("Folder %s has %d file%s it could not sync", name, st.PullErrors, plural(st.PullErrors)), "Syncthing's own page lists them and says why")
		case waiting > 0 && st.State == "idle" && o.now().Sub(st.StateChanged) > time.Hour:
			r.find(OutOfSync, jobhealth.Warn, fmt.Sprintf("Folder %s is waiting for %d change%s and not syncing", name, waiting, plural(waiting)),
				"It has been idle "+ageText(o.now().Sub(st.StateChanged)), "The device that has them is likely not connected")
		case waiting > 0:
			r.fact("Folder %s is syncing: %d change%s to go", name, waiting, plural(waiting))
		default:
			inStep++
		}
		if n, first := conflictsIn(expandHome(f.Path)); n > 0 {
			r.find(Conflict, jobhealth.Warn, fmt.Sprintf("Folder %s has %d conflicted cop%s", name, n, map[bool]string{true: "y", false: "ies"}[n == 1]),
				"Two devices changed the same file, and Syncthing kept both", "Such as "+first)
		}
	}
	r.Facts = append([]string{fmt.Sprintf("%d of %d folder%s in step", inStep, len(conf.Folders), plural(len(conf.Folders)))}, r.Facts...)

	var conns struct {
		Connections map[string]struct {
			Connected bool `json:"connected"`
			Paused    bool `json:"paused"`
		} `json:"connections"`
	}
	var seen map[string]struct {
		LastSeen time.Time `json:"lastSeen"`
	}
	if ask("/rest/system/connections", &conns) != nil || ask("/rest/stats/device", &seen) != nil {
		return
	}
	others, connected := 0, 0
	var away []string
	for _, d := range conf.Devices {
		if d.ID == me.MyID {
			continue
		}
		others++
		name := d.Name
		if name == "" && len(d.ID) >= 7 {
			name = d.ID[:7]
		}
		if conns.Connections[d.ID].Connected {
			connected++
			r.saw(o.now())
			continue
		}
		last := seen[d.ID].LastSeen
		if last.Year() < 2000 {
			away = append(away, name+", never seen")
			continue
		}
		r.saw(last)
		away = append(away, name+", last seen "+agoText(o.now().Sub(last)))
	}
	if others == 0 {
		r.fact("No other device is set up, so nothing is synced anywhere")
		return
	}
	r.fact("%d of %d other device%s connected", connected, others, plural(others))
	sort.Strings(away)
	for _, a := range away {
		r.fact("Away: %s", a)
	}
}

// conflictsIn counts Syncthing's conflicted copies under a folder, within
// the same bounds as any search of a folder.
func conflictsIn(root string) (n int, first string) {
	seen := 0
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if seen++; seen > walkEntries {
			return fs.SkipAll
		}
		if d.IsDir() && (d.Name() == ".stversions" || d.Name() == ".stfolder") {
			return fs.SkipDir
		}
		if !d.IsDir() && strings.Contains(d.Name(), ".sync-conflict-") {
			if n++; n == 1 {
				first = strings.TrimPrefix(strings.TrimPrefix(p, root), string(filepath.Separator))
			}
		}
		return nil
	})
	return n, first
}

// probeService asks systemd whether a unit is running: for a sync or
// snapshot program that runs all the time (lsyncd, zrepl, znapzend,
// grub-btrfsd, an rclone mount).
func probeService(o Options, w Watch, r *WatchResult) {
	words := strings.Fields(w.Target)
	if len(words) == 0 {
		r.find(Unchecked, jobhealth.Warn, "The watch names no service")
		return
	}
	unit := words[len(words)-1]
	argv := []string{"systemctl"}
	if len(words) > 1 && words[0] == "--user" {
		argv = append(argv, "--user")
	}
	// is-active exits non-zero for anything but active, and says which.
	res := runPlugin(o, append(argv, "is-active", unit))
	switch {
	case res.err != nil:
		r.find(Unchecked, jobhealth.Warn, "systemd could not be asked", res.err.Error())
	case res.says == "active" || res.says == "activating" || res.says == "reloading":
		r.fact("%s is running", unit)
	case res.says == "failed":
		r.find(Stopped, jobhealth.Problem, unit+" has failed", "systemctl status "+unit+" says why")
	case res.says == "inactive" || res.says == "deactivating" || res.says == "unknown" || res.says == "":
		state := map[string]string{"inactive": "not running", "deactivating": "stopping", "unknown": "not known to systemd", "": "not running"}[res.says]
		r.find(Stopped, jobhealth.Problem, unit+" is "+state, "It does its work only while it runs")
	default:
		r.find(Unchecked, jobhealth.Warn, "systemd could not be asked", res.says)
	}
}

// probeProcess looks for a running program by name: for a desktop sync
// client, or a backup app that backs up only while it is open (Vorta,
// Pika Backup's monitor, Déjà Dup's monitor, KopiaUI).
func probeProcess(o Options, w Watch, r *WatchResult) {
	name := strings.TrimSpace(w.Target)
	if name == "" {
		r.find(Unchecked, jobhealth.Warn, "The watch names no program")
		return
	}
	// -f matches the whole command line, as many of these run under
	// python or electron; the name alone is tried first.
	for _, argv := range [][]string{{"pgrep", "-x", name}, {"pgrep", "-f", name}} {
		res := o.book().Exec.Run(context.Background(), action.Pipeline{{Argv: argv, Timeout: 10 * time.Second}})
		if res.Err != nil {
			r.find(Unchecked, jobhealth.Warn, "Running programs could not be listed", res.Err.Error())
			return
		}
		// jobwatch's own command line can name the program it looks for.
		for _, pid := range strings.Fields(string(res.Stdout)) {
			if pid != strconv.Itoa(os.Getpid()) && pid != strconv.Itoa(os.Getppid()) {
				r.fact("%s is running", name)
				return
			}
		}
	}
	r.find(Stopped, jobhealth.Problem, name+" is not running", "It does its work only while it runs", "For a desktop program, that is while you are logged in")
}
