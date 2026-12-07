package jw

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	jobhealth "github.com/CurtisD4q/min-jobhealth"
)

// Images of whole disks.
//
// A disk is imaged with the system shut down, from a USB stick
// (Clonezilla, Rescuezilla), so there is no run jobwatch could ever see.
// What it leaves is a folder per image, on a drive that is usually put
// away afterwards. A path watch on that drive reads the images as what
// they are, and a watch marked removable remembers what it saw when the
// drive was last attached, so the age of the newest image is judged
// whether or not the drive is there.

func init() {
	// Before the readers of plain folders: a drive of images is a folder
	// of folders.
	placeReaders = append([]func(Options, string, *WatchResult) bool{readDiskImages}, placeReaders...)
}

// isDiskImage reports whether dir is one Clonezilla image (Rescuezilla
// writes the same form): its marker file, or the lists of what it holds.
func isDiskImage(dir string) bool {
	return isFile(filepath.Join(dir, "clonezilla-img")) || isFile(filepath.Join(dir, "parts")) && (isFile(filepath.Join(dir, "disk")) || isFile(filepath.Join(dir, "blkdev.list")))
}

type diskImage struct {
	name      string
	at        time.Time
	size      int64
	empty     []string // parts with nothing in them
	checksums bool
}

func readDiskImage(dir string) diskImage {
	img := diskImage{name: filepath.Base(dir)}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || e.IsDir() {
			continue
		}
		name := e.Name()
		img.size += info.Size()
		if info.ModTime().After(img.at) {
			img.at = info.ModTime()
		}
		if strings.Contains(name, "-ptcl-img.") || strings.Contains(name, ".ntfs-img.") || strings.Contains(name, ".dd-img.") {
			if info.Size() == 0 {
				img.empty = append(img.empty, name)
			}
		}
		if strings.HasPrefix(strings.ToLower(name), "clonezilla-checksum") || strings.HasSuffix(name, "SUMS") || strings.HasSuffix(name, "SUMS.txt") {
			img.checksums = true
		}
	}
	return img
}

// readDiskImages reads a folder that is a disk image, or holds some.
func readDiskImages(o Options, path string, r *WatchResult) bool {
	var dirs []string
	if isDiskImage(path) {
		dirs = []string{path}
	} else {
		entries, _ := os.ReadDir(path)
		for _, e := range entries {
			if e.IsDir() && isDiskImage(filepath.Join(path, e.Name())) {
				dirs = append(dirs, filepath.Join(path, e.Name()))
			}
		}
	}
	if len(dirs) == 0 {
		return false
	}
	images := make([]diskImage, len(dirs))
	for i, d := range dirs {
		images[i] = readDiskImage(d)
	}
	sort.Slice(images, func(i, j int) bool { return images[i].at.After(images[j].at) })
	newest := images[0]
	r.saw(newest.at)
	r.fact("%d disk image%s, the newest %s (%s, %s)", len(images), plural(len(images)), agoText(o.now().Sub(newest.at)), newest.name, sizeText(uint64(newest.size)))
	if !newest.checksums {
		r.fact("It was saved without checksums, so it cannot be checked short of restoring it")
	}
	for _, img := range images {
		if len(img.empty) > 0 {
			r.find(Unhealthy, jobhealth.Problem, "Disk image "+img.name+" has a part with nothing in it", "Empty: "+strings.Join(img.empty, ", "), "The image was cut short, and that part cannot be restored")
		}
	}
	return true
}

// readRescueMap reads a ddrescue map file: what was read from a failing
// disk, and what could not be.
func readRescueMap(path string, r *WatchResult) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if !sc.Scan() || !strings.Contains(sc.Text(), "Mapfile") || !strings.Contains(sc.Text(), "ddrescue") {
		return false
	}
	var rescued, bad, untried uint64
	status := ""
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		f := strings.Fields(line)
		if status == "" { // the first line after the comments: where it is and what it is doing
			if len(f) >= 2 {
				status = f[1]
			}
			continue
		}
		if len(f) < 3 {
			continue
		}
		size, err := strconv.ParseUint(strings.TrimPrefix(f[1], "0x"), 16, 64)
		if err != nil {
			continue
		}
		switch f[2] {
		case "+":
			rescued += size
		case "?":
			untried += size
		default: // - bad sector, * and / tried and not yet read
			bad += size
		}
	}
	total := rescued + bad + untried
	if total == 0 {
		return false
	}
	r.fact("A ddrescue map: %s of %s read", sizeText(rescued), sizeText(total))
	switch {
	case status != "+":
		r.find(Unhealthy, jobhealth.Warn, "The rescue has not finished", fmt.Sprintf("%s not yet tried, %s tried and not read", sizeText(untried), sizeText(bad)))
	case bad+untried > 0:
		r.find(Unhealthy, jobhealth.Warn, sizeText(bad+untried)+" of the disk could not be read", "The image has holes there")
	}
	return true
}
