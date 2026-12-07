package jw

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	jobhealth "github.com/CurtisD4q/min-jobhealth"
)

func init() {
	watchKinds["zfs"] = watchKind{Target: "optional: a pool or dataset, such as tank/home (none is every pool)", What: "ZFS snapshots, and each pool's health and how full it is", probe: probeZFS}
	watchKinds["btrfs"] = watchKind{Target: "a mounted Btrfs filesystem, such as /", What: "Btrfs snapshots, whoever made them, and how full the filesystem is", probe: probeBtrfs}
	watchKinds["lvm"] = watchKind{Target: "optional: a volume group (none is every one)", What: "LVM snapshots and how full each is", probe: probeLVM}
}

// probeZFS reads the pools and the snapshots as ZFS lists them, which it
// does for any account. It serves every tool that makes ZFS snapshots
// (sanoid, zfs-auto-snapshot, zrepl, znapzend, pyznap, a script): they
// differ in how they name a snapshot, not in what a snapshot is.
func probeZFS(o Options, w Watch, r *WatchResult) {
	pool := w.Target
	if i := strings.IndexByte(pool, '/'); i >= 0 {
		pool = pool[:i]
	}
	argv := []string{"zpool", "list", "-H", "-p", "-o", "name,size,alloc,capacity,health"}
	if pool != "" {
		argv = append(argv, pool)
	}
	out, err := runProbe(o, argv...)
	if err != nil {
		r.find(Unchecked, jobhealth.Warn, "The pools could not be read", err.Error())
		return
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		name, health := f[0], f[4]
		full, _ := strconv.Atoi(strings.TrimSuffix(f[3], "%"))
		size, _ := strconv.ParseUint(f[1], 10, 64)
		alloc, _ := strconv.ParseUint(f[2], 10, 64)
		r.fact("Pool %s: %s, %d%% full", name, health, full)
		if health != "ONLINE" {
			r.find(Unhealthy, jobhealth.Problem, "Pool "+name+" is "+health, "zpool status "+name+" says which disk")
		}
		// A pool slows and fragments well before it is full.
		free := sizeText(size-min(alloc, size)) + " free of " + sizeText(size)
		switch {
		case full >= 90:
			r.find(Full, jobhealth.Problem, fmt.Sprintf("Pool %s is %d%% full", name, full), free)
		case full >= 80:
			r.find(Full, jobhealth.Warn, fmt.Sprintf("Pool %s is %d%% full", name, full), free, "ZFS slows down as a pool passes 80%")
		}
	}
	argv = []string{"zfs", "list", "-H", "-p", "-t", "snapshot", "-o", "name,creation", "-s", "creation"}
	if w.Target != "" {
		argv = append(argv, "-r", w.Target)
	}
	out, err = runProbe(o, argv...)
	if err != nil {
		r.find(Unchecked, jobhealth.Warn, "The snapshots could not be read", err.Error())
		return
	}
	n, newest := 0, ""
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		sec, err := strconv.ParseInt(f[len(f)-1], 10, 64)
		if err != nil {
			continue
		}
		n++
		if at := time.Unix(sec, 0); !at.Before(r.Newest) {
			r.saw(at)
			newest = f[0]
		}
	}
	if n == 0 {
		r.fact("No snapshots")
		return
	}
	r.fact("%d snapshot%s, the newest %s (%s)", n, plural(n), agoText(o.now().Sub(r.Newest)), newest)
}

// probeBtrfs lists the snapshots on a Btrfs filesystem, whoever made them
// (Snapper, Timeshift, btrbk, yabsnap, a package-manager hook), and says
// how full it is: snapshots that are never cleaned up fill it.
func probeBtrfs(o Options, w Watch, r *WatchResult) {
	path := expandHome(w.Target)
	spaceOf(path, r)
	out, err := runProbe(o, "btrfs", "subvolume", "list", "-s", path)
	if err != nil {
		r.find(Unchecked, jobhealth.Warn, "The snapshots could not be listed", err.Error())
		return
	}
	n := 0
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		// ID 260 gen 41 cgen 40 top level 5 otime 2026-12-06 23:00:01 path .snapshots/7/snapshot
		_, rest, ok := strings.Cut(line, " otime ")
		if !ok {
			continue
		}
		stamp, _, _ := strings.Cut(rest, " path ")
		at, err := time.ParseInLocation("2006-01-02 15:04:05", strings.TrimSpace(stamp), time.Local)
		if err != nil {
			continue
		}
		n++
		r.saw(at)
	}
	if n == 0 {
		r.fact("No snapshots")
		return
	}
	r.fact("%d snapshot%s, the newest %s", n, plural(n), agoText(o.now().Sub(r.Newest)))
}

// probeLVM reads LVM's snapshots. A classic snapshot has its own space,
// and is lost when that fills.
func probeLVM(o Options, w Watch, r *WatchResult) {
	argv := []string{"lvs", "--reportformat", "json", "-o", "lv_name,vg_name,origin,snap_percent,lv_time"}
	if w.Target != "" {
		argv = append(argv, w.Target)
	}
	out, err := runProbe(o, argv...)
	if err != nil {
		r.find(Unchecked, jobhealth.Warn, "LVM could not be read", err.Error())
		return
	}
	var rep struct {
		Report []struct {
			LV []struct {
				Name   string `json:"lv_name"`
				VG     string `json:"vg_name"`
				Origin string `json:"origin"`
				Snap   string `json:"snap_percent"`
				Time   string `json:"lv_time"`
			} `json:"lv"`
		} `json:"report"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		r.find(Unchecked, jobhealth.Warn, "What LVM said could not be read", err.Error())
		return
	}
	n := 0
	for _, rp := range rep.Report {
		for _, lv := range rp.LV {
			if lv.Origin == "" {
				continue
			}
			n++
			if at, err := time.Parse("2006-01-02 15:04:05 -0700", lv.Time); err == nil {
				r.saw(at)
			}
			pct, err := strconv.ParseFloat(strings.TrimSpace(lv.Snap), 64)
			if err != nil {
				continue // a thin snapshot shares its pool's space
			}
			name := lv.VG + "/" + lv.Name
			r.fact("Snapshot %s of %s: %.0f%% full", name, lv.Origin, pct)
			switch {
			case pct >= 95:
				r.find(Full, jobhealth.Problem, fmt.Sprintf("Snapshot %s is %.0f%% full", name, pct), "At 100% LVM drops the snapshot")
			case pct >= 80:
				r.find(Full, jobhealth.Warn, fmt.Sprintf("Snapshot %s is %.0f%% full", name, pct), "At 100% LVM drops the snapshot")
			}
		}
	}
	if n == 0 {
		r.fact("No snapshots")
		return
	}
	if !r.Newest.IsZero() {
		r.fact("%d snapshot%s, the newest %s", n, plural(n), agoText(o.now().Sub(r.Newest)))
	}
}
