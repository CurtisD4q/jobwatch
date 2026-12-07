package jw

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A drive of Clonezilla images, laid out as Clonezilla documents them.
func TestDiskImagesAndADrivePutAway(t *testing.T) {
	o := watchOpts(t, nil)
	drive := filepath.Join(t.TempDir(), "usb")
	d, h := 24*time.Hour, time.Hour
	tree(t, drive, map[string]time.Duration{
		"2026-11-01-img/clonezilla-img": 36 * d, "2026-11-01-img/parts": 36 * d, "2026-11-01-img/disk": 36 * d,
		"2026-11-01-img/sda1.ext4-ptcl-img.gz.aa": 36 * d, "2026-11-01-img/Clonezilla-checksum.sha256sum.txt": 36 * d,
		"2026-12-01-img/clonezilla-img": 6 * d, "2026-12-01-img/parts": 6 * d, "2026-12-01-img/blkdev.list": 6 * d,
		"2026-12-01-img/sda1.ext4-ptcl-img.gz.aa": 6 * d, "2026-12-01-img/sda2.ntfs-ptcl-img.gz.aa": 6 * d, "2026-12-01-img/Info-lshw.txt": 6 * d,
		"notes.txt": h,
	})
	if err := os.Truncate(filepath.Join(drive, "2026-12-01-img", "sda2.ntfs-ptcl-img.gz.aa"), 0); err != nil {
		t.Fatal(err)
	}
	at := watchNow.Add(-6 * d)
	_ = os.Chtimes(filepath.Join(drive, "2026-12-01-img", "sda2.ntfs-ptcl-img.gz.aa"), at, at)
	w := Watch{Name: "images", Kind: "path", Target: drive, MaxAge: "30d", Removable: true}
	r, err := AddWatch(o, w)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(facts(r), "2 disk images, the newest 6 days ago (2026-12-01-img") || !strings.Contains(facts(r), "without checksums") {
		t.Errorf("images: %s", facts(r))
	}
	if kinds(r) != "unhealthy:problem" || !strings.Contains(r.Findings[0].Evidence[0], "sda2.ntfs-ptcl-img.gz.aa") {
		t.Errorf("the empty part: %+v", r.Findings)
	}
	// The drive is put away: no alarm, and the image's age is still judged.
	if err := os.Rename(drive, drive+"-away"); err != nil {
		t.Fatal(err)
	}
	o.Now = func() time.Time { return watchNow.Add(40 * d) }
	rs, err := LookAll(o)
	if err != nil || len(rs) != 1 {
		t.Fatal(err, rs)
	}
	away := rs[0]
	if strings.Contains(kinds(away), "unreachable") || !strings.Contains(kinds(away), "stale:warning") || !strings.Contains(kinds(away), "unhealthy:problem") {
		t.Errorf("put away: %s", kinds(away))
	}
	if !strings.Contains(facts(away), "The drive is put away. It was last attached 40 days ago") || !strings.Contains(facts(away), "The newest on it was made 46 days ago") {
		t.Errorf("put away: %s", facts(away))
	}
	// And again: what it remembers does not pile up.
	rs, _ = LookAll(o)
	if n := len(rs[0].Facts); n != 2 || !strings.Contains(kinds(rs[0]), "unhealthy:problem") {
		t.Errorf("%d facts, want 2:\n%s\n%s", n, facts(rs[0]), kinds(rs[0]))
	}
	// A drive that should always be there says when it last was.
	w.Removable, w.Name = false, "fixed"
	if err := os.Rename(drive+"-away", drive); err != nil {
		t.Fatal(err)
	}
	if _, err := AddWatch(o, w); err != nil {
		t.Fatal(err)
	}
	_ = os.Rename(drive, drive+"-away")
	o.Now = func() time.Time { return watchNow.Add(42 * d) }
	gone := Look(o, w)
	if !strings.Contains(kinds(gone), "unreachable:problem") || !strings.Contains(strings.Join(gone.Findings[0].Evidence, "\n"), "It was last there 48 hours ago") {
		t.Errorf("always there: %+v", gone.Findings)
	}
}

// As ddrescue 1.27 writes it.
func TestRescueMapAndEmptyFiles(t *testing.T) {
	o := watchOpts(t, nil)
	dir := t.TempDir()
	head := "# Mapfile. Created by GNU ddrescue version 1.27\n# Command line: ddrescue /dev/sdb image.img rescue.map\n# Start time:   2026-12-07 01:30:59\n# Current time: 2026-12-07 01:30:59\n"
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	whole := write("ok.map", head+"# Finished\n# current_pos  current_status  current_pass\n0x002D0000     +               1\n#      pos        size  status\n0x00000000  0x002DC6C0  +\n")
	if r := Look(o, Watch{Kind: "path", Target: whole}); kinds(r) != "" || !strings.Contains(facts(r), "A ddrescue map: 3.0 MB of 3.0 MB read") {
		t.Errorf("whole: %s / %s", facts(r), kinds(r))
	}
	holes := write("holes.map", head+"# Finished\n# current_pos  current_status  current_pass\n0x002D0000     +               1\n#      pos        size  status\n0x00000000  0x00200000  +\n0x00200000  0x00001000  -\n0x00201000  0x000DB6C0  +\n")
	if r := Look(o, Watch{Kind: "path", Target: holes}); kinds(r) != "unhealthy:warning" || !strings.Contains(r.Findings[0].Says, "4.1 KB of the disk could not be read") {
		t.Errorf("holes: %+v", r.Findings)
	}
	going := write("going.map", head+"# Copying non-tried blocks... Pass 1 (forwards)\n# current_pos  current_status  current_pass\n0x00100000     ?               1\n#      pos        size  status\n0x00000000  0x00100000  +\n0x00100000  0x001DC6C0  ?\n")
	if r := Look(o, Watch{Kind: "path", Target: going}); kinds(r) != "unhealthy:warning" || r.Findings[0].Says != "The rescue has not finished" {
		t.Errorf("unfinished: %+v", r.Findings)
	}
	// A dump that came out empty.
	dumps := t.TempDir()
	tree(t, dumps, map[string]time.Duration{"db-mon.sql": 48 * time.Hour, "db-tue.sql": 24 * time.Hour})
	if err := os.Truncate(filepath.Join(dumps, "db-tue.sql"), 0); err != nil {
		t.Fatal(err)
	}
	at := watchNow.Add(-24 * time.Hour)
	_ = os.Chtimes(filepath.Join(dumps, "db-tue.sql"), at, at)
	_ = os.Chtimes(dumps, at, at)
	if r := Look(o, Watch{Kind: "path", Target: dumps}); kinds(r) != "unhealthy:warning" || !strings.Contains(r.Findings[0].Says, "db-tue.sql") {
		t.Errorf("empty dump: %s / %+v", facts(r), r.Findings)
	}
}
