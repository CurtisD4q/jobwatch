package jw

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	jobhealth "github.com/CurtisD4q/min-jobhealth"
)

// What a backup tool's exit code means.
//
// "Exit 3" says little. The tools that back up and sync give their codes
// meanings, and some of the commonest are not failures of the backup at
// all: files that vanished while rsync copied a live system, a file Borg
// could not read. A failing job's evidence says what its tool's code
// means, in the tool's own terms.

var exitMeanings = map[string]map[int]string{
	"restic": {
		1:   "the command failed",
		3:   "the snapshot was made, but some files could not be read",
		10:  "the repository does not exist",
		11:  "the repository is locked by another restic, or a lock was left behind",
		12:  "the password is wrong",
		130: "it was interrupted",
	},
	"borg": {
		1: "it finished with warnings, and the archive was made: often a file changed or vanished while it was read",
		2: "it stopped on an error",
	},
	"rsync": {
		1:   "its options were wrong",
		10:  "it could not connect",
		11:  "a file could not be read or written: often the disk is full",
		12:  "the connection broke mid-copy: often the other end ran out of space",
		20:  "it was interrupted",
		23:  "some files could not be copied; the rest were",
		24:  "some files vanished before they could be copied, which is usual on a system in use; the rest were copied",
		30:  "it timed out",
		35:  "it timed out waiting to connect",
		255: "ssh could not connect",
	},
	"rclone": {
		1:  "an error it has no closer word for",
		2:  "its options were wrong",
		3:  "a folder was not found",
		4:  "a file was not found",
		5:  "a passing error: trying again may work",
		6:  "some files failed for smaller reasons; the rest were copied",
		7:  "an error trying again will not fix, such as a closed account",
		8:  "it reached its transfer limit",
		9:  "it ran, and had nothing to copy",
		10: "it reached its time limit",
	},
	"tar": {
		1: "some files changed while they were read; the archive was made",
		2: "it stopped on an error",
	},
	"duplicity": {
		23: "its options were wrong",
		30: "the backend could not be reached",
		31: "the passphrase is wrong",
		44: "the space on the target ran out",
	},
}

// The wrappers that run one of those tools and pass its exit code on.
var toolOf = map[string]string{"borgmatic": "borg", "resticprofile": "restic", "autorestic": "restic", "duply": "duplicity"}

// ExitMeaning says what code means from the program a command runs, or ""
// when the program is not one jobwatch knows or the code has no meaning
// of its own.
func ExitMeaning(command string, code int) string {
	words := strings.Fields(command)
	if len(words) > 6 {
		words = words[:6] // the program is near the front, after nice, sudo and the like
	}
	for _, w := range words {
		name := filepath.Base(w)
		if t, ok := toolOf[name]; ok {
			name = t
		}
		codes, ok := exitMeanings[name]
		if !ok {
			continue
		}
		if m, ok := codes[code]; ok {
			return name + " exit " + strconv.Itoa(code) + ": " + m
		}
		switch {
		case name == "borg" && code >= 100 && code <= 127:
			return "borg exit " + strconv.Itoa(code) + ": a warning, and the archive was made"
		case name == "borg" && code >= 3 && code <= 99:
			return "borg exit " + strconv.Itoa(code) + ": it stopped on an error"
		case code > 128 && code < 160:
			return name + " was stopped by signal " + strconv.Itoa(code-128)
		}
		return ""
	}
	return ""
}

var exitIn = regexp.MustCompile(`\(exit (\d+)\)`)

// ExplainExits adds to each failing job's evidence what its tool's exit
// code means.
func ExplainExits(rep jobhealth.Report) jobhealth.Report {
	for i, f := range rep.Findings {
		if f.Kind != jobhealth.Failing {
			continue
		}
		code, command := -1, ""
		for _, e := range f.Evidence {
			if m := exitIn.FindStringSubmatch(e); m != nil {
				code, _ = strconv.Atoi(m[1])
			}
			if c, ok := strings.CutPrefix(e, "Command: "); ok {
				command = c
			}
		}
		if m := ExitMeaning(command, code); m != "" && code >= 0 {
			ev := append(append([]string{}, f.Evidence...), capitalFirst(m))
			rep.Findings[i].Evidence = ev
		}
	}
	return rep
}

func capitalFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
