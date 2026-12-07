# jobwatch

Are my backup and sync jobs still working, and will they keep working? Without reading logs or checking cron.

Most backup failures are slow and predictable: data grows, runs take longer, the gap before the next job shrinks, and eventually one job runs into the next or is skipped. jobwatch reads how your jobs have been running and says, in a word, how each is doing, before that happens. **It never changes a schedule.**

A standalone terminal app built with [pmin](https://github.com/CurtisD4q/pmin), like [cairn](https://github.com/CurtisD4q/cairn) and [susynth](https://github.com/CurtisD4q/susynth): one program, no daemon, no database. The same program records your jobs, checks them in the background, and shows how they are doing.

**Install:** `curl -fsSL https://raw.githubusercontent.com/CurtisD4q/jobwatch/main/install.sh | sh` (Linux; there are macOS builds too, which are not tested; [more ways below](#install)).

> **Warning: do not put recording in front of a job you depend on yet.** A recorded command does not get most of your environment variables, and only the end of its output is passed on. See [Known problems](#known-problems).

![The launch menu: each page with a line on what it is for, the one thing most worth knowing above them, and how the jobs and the check stand below](screenshots/menu.png)

jobwatch opens on its launch menu. On the pages after that, an icon for each page runs down the left (`m` opens the list), and the top line says where you are and how things stand: the jobs, the check and the latest alert.

## Screenshots

| | |
|---|---|
| ![The overview: the jobs worst first, today's usual starts, and the background check with its latest alerts](screenshots/overview.png) | ![A job's evidence: why it is failing, what it said, and its recent runs](screenshots/job.png) |
| **The overview.** The jobs worst first, today's usual starts, and the background check with its latest alerts. | **The evidence.** Open a job for every finding, with the numbers behind it, what the command said when it failed, and its runs. |
| ![Day: each job's usual run across 24 hours, and where the next job starts](screenshots/day.png) | ![Add job: your crontab, each line marked recorded, not recorded, or needs the shell](screenshots/addjob.png) |
| **Day.** 24 hours across the terminal: the usual run, the slow tail, and how close it comes to the next job. | **Add job.** Your crontab, line by line, and whether each is recorded. |
| ![The one change to the crontab, shown before and after, waiting for Yes or No](screenshots/confirm.png) | ![The background check: on, in shadow mode, and where alerts are written](screenshots/check.png) |
| **One change, shown first.** The line before and after, before anything is written. | **The background check.** Runs on a schedule; in shadow it writes what it would send and sends nothing. |
| ![Guide: what jobwatch is for, and the first steps](screenshots/guide.png) | ![Phone Screenshot: ](screenshots/phone.png) |
| **Guide.** What jobwatch is for, how to start, and every key; `?` opens it from any page. The footer shows state and messages, not keys.| The launch menu at 52 columns, with each page's description wrapped under its name |

![The Watch page: a restic repository on a backup drive that nothing checks, a drive of Clonezilla images that is put away, and dotfiles in Git](screenshots/watch.png)

**Watch.** What leaves no run to record: here a restic repository that nothing checks, a drive of disk images that is put away (judged by what was on it when it was last attached), and dotfiles in Git.

![A job's run lengths over eight weeks as a line, green at its usual length and amber where a run took a third longer: a slow climb with two long nights](screenshots/chart.png)

**Chart the lengths.** On a job's page, each finished run's length as a line. Shown with seeded runs.

## What it does

- **One word a job.** `fine`, `overdue`, `failing`, `slowing`, `overrunning`, `new`, `running`, `changed`: worst first, with the one thing most worth doing in the amber line at the top.
- **Missed and failed runs at once.** A job that hasn't succeeded in 1.5 times its period (plus ten minutes), or whose last run failed, is flagged from the first day, with the step that failed and the last thing it printed.
- **Trouble before it happens.** Slowing down with the same data, the slow runs eating the gap before the next job, jobs piling up at the same minute, a step to a new level: tested statistically, with the numbers shown.
- **The evidence, not a verdict.** Every finding shows the runs used, the test, and a date range rather than a single date.
- **A background check, tried safely.** It runs from your crontab or a systemd timer. Start it in **shadow**, where it writes what it would have sent and sends nothing; switch it to sending when you trust it.
- **Jobs it did not start.** Follow a systemd timer's service, or a line of `/etc/crontab` or `/etc/cron.d` (where Timeshift and others put their schedule): jobwatch reads its runs from the journal again on every check, and changes nothing. A timer of any type is read, `oneshot` too.
- **What leaves no run to record.** Watch a folder of backups, a drive, Btrfs, ZFS or LVM snapshots, or anything a command or a monitoring plugin can answer for. On every check jobwatch looks at how old the newest backup is, whether the place is there (a drive not plugged in, not mounted or still locked), and how full it is. It only reads.
- **Backup tools, read in their own terms.** A watched folder that is a restic, Borg, Kopia, duplicity, rdiff-backup, rsnapshot or Timeshift repository is read as one, without its password: how many backups, the newest, a lock left behind. `restic`, `borg` and `kopia` watches ask the tool itself, for a repository anywhere; `snapper`, `timeshift` and `dejadup` watches read those. jobwatch keeps no password and writes to no repository. A failing job's evidence says what its tool's exit code means (rsync 24, restic 3, Borg 1 and the rest).
- **Repositories kept in order.** A restic or Borg repository warns when nothing checks it (the only way to know a backup can be restored), when nothing prunes it, when restic snapshots are forgotten without being pruned, and when Borg prunes without compacting. The last check or prune more than 45 days ago is a warning too. Kopia's own maintenance record is read: full maintenance off, never run, overdue, or failing.
- **Sync that never finishes.** A `syncthing` watch asks Syncthing on this machine how each folder stands: in step or not, files it could not sync, conflicted copies, paused folders, and devices not seen. `service` and `process` watches say when something that must keep running is not: lsyncd, zrepl, a desktop sync client, or a backup app that only works while it is open.
- **Disk images, and drives you put away.** A drive of Clonezilla or Rescuezilla images is read as that: how many, the newest, and an image with a part that came out empty. A ddrescue map says what could not be read. A watch marked removable does not complain while its drive is away: it goes by what it saw when the drive was last attached, so a monthly image that is three months old is still noticed.
- **Configuration kept in Git.** `git`, `yadm`, `chezmoi` and `etckeeper` watches say when changes have sat uncommitted for more than a day, when commits have sat unpushed, when a history is on this machine only, and when nothing commits `/etc` daily. A day's work in progress is not a finding.
- **It finds what you already have.** The Watch page, and `jobwatch suggest`, list the backups, snapshots and sync already set up on the machine (timers, system cron lines, Snapper, Timeshift, ZFS, Btrfs, Syncthing, Déjà Dup, Vorta, Pika Backup, Kopia, yadm, chezmoi, etckeeper), each one press to add. Nothing is added until you ask.
- **Your history from day one.** Import a timer's service from the journal, or an rsync, rclone or cron log, so there is something to go on before jobwatch has recorded a run. Imported runs are marked ◌, lower confidence.
- **Respace, suggested.** Start times that would overlap less, for you to change by hand.

## Install

One command downloads the latest release, checks it against its checksum and installs it:

```
curl -fsSL https://raw.githubusercontent.com/CurtisD4q/jobwatch/main/install.sh | sh
```

That is the whole job: no Go, no source checkout and no access to any other repository is needed. `jobwatch` goes into `~/.local/bin`, with `jobwatch.el` for Emacs beside its data. It is one static program with nothing else to install. If that folder is not on your PATH, the installer prints the line to add. After that, run `jobwatch` from anywhere. To install for everyone in `/usr/local` instead, add `-s -- --system` after `sh`.

The command makes two checks before it installs anything. The checksum shows the download arrived whole. The build attestation shows who built it: that the archive came out of this repository's release workflow. The second check needs the [GitHub CLI](https://cli.github.com), logged in; without it the script says so and goes by the checksum. Put `ATTEST=require` before `sh` to refuse the install unless both checks pass.

Or by hand, which also works on a machine with no internet: download the archive for your machine and `SHA256SUMS` from Releases, carry them over, and run `sha256sum -c --ignore-missing SHA256SUMS`. Where the GitHub CLI is available, `gh attestation verify jobwatch-*.tar.gz --repo CurtisD4q/jobwatch --signer-repo CurtisD4q/pmin` checks who built it. Then unpack it and run `./jobwatch install`. The download can be deleted afterwards.

Arch users can build the `jobwatch-bin` package from [`packaging/aur`](packaging/aur), and Gentoo users the ebuild in [`packaging/gentoo`](packaging/gentoo); both install the release archive.

jobwatch keeps a record of what it changes itself (turning its schedule on or off) in `~/.local/share/jobwatch/audit.jsonl`: one line before the change runs and one with how it ended. If that record cannot be written, the change is refused. Each line carries the hash of the line before it: `jobwatch audit verify` says whether the record has been changed and where, `jobwatch audit head` prints its line count and last hash to keep somewhere else, and `jobwatch audit export csv` or `export syslog` writes it out. A job's own runs are in its history.

To remove it: `jobwatch uninstall`. Your settings and data are kept.

### Build from source

Most people do not need this; the install command above is enough. Building needs Go and access to the private pmin libraries, which are not public:

```
git clone https://github.com/CurtisD4q/jobwatch
cd jobwatch
export GOPRIVATE='github.com/CurtisD4q/*'
make install        # builds, then installs into ~/.local/bin
```

After `make install` the cloned folder can be deleted. To clone and fetch the libraries over SSH instead of HTTPS, tell git once: `git config --global url."git@github.com:".insteadOf "https://github.com/"`, and clone `git@github.com:CurtisD4q/jobwatch.git`.

## Getting started

Run `jobwatch`. It opens on the menu; with no jobs yet, the amber line there says where to start. Choose **Overview** and press Enter to see the first steps. The letter keys below work from there, not on the launch menu.

Read [Known problems](#known-problems) before step 1.

1. **Add job** (`n`). Choose a line of your crontab. jobwatch shows the one change that records its runs, before and after, and makes it when you agree, with undo. The job keeps its schedule and its exit code still reaches cron. Its environment and output do **not** yet come through unchanged.
2. **Import** (`i`). Follow a timer's service from the journal (yours or the system's), or read an rsync, rclone or cron log once. The system's cron lines are on **Add job**, under your own.
3. **Turn on the background check, in shadow** (`c`). Leave it a week or two and compare what it would have sent with what really happened, then switch it to sending.
4. **Read the overview** (`o`). Missed and failed runs show at once. Slowing down, running into the next job and a step to a new level need some runs first, and say how sure they are.
5. **Open a job** (Enter) for the evidence. Mute a finding you already know about, or delete the job's history.

You can also record a job by hand: put `jobwatch record NAME --` in front of the command.

```
30 2 * * *  /usr/local/bin/jobwatch record nightly-backup -- restic backup /data
```

For now, this works only if the command needs no extra environment variables. This example would not get `RESTIC_REPOSITORY` or `RESTIC_PASSWORD_FILE`. Never redirect or pipe a recorded command's output to keep it as data, such as a database dump: it would be cut short.

Six weeks later the overview says *"Nightly backup takes 31% longer per GB than 6 weeks ago (p = 0.01). The data has hardly changed, so it is slowing down, not growing."* Open it and you see the runs, the trend, and its slowest runs ending four minutes before the 03:00 sync starts. You move the sync by hand.

## Keys

The same on every page after the launch menu (on the menu itself, use ↑↓ and Enter). Jobs and Respace have no letter of their own: open them from the menu or with `m`.

| Key | Opens |
|---|---|
| `m` | The list of pages, over the icons on the left: ↑↓ to choose, Enter to open, `m` or Esc to go back |
| `o` | Overview |
| `d` | Day |
| `a` | Alerts |
| `c` | Check |
| `n` | Add job |
| `i` | Import |
| `?` | Guide |
| `s` | Settings |
| `r` | Read the history and crontab again |

Arrows move, Enter opens or changes, Tab moves between panes, `[` `]` size them, `y` copies, `b` goes back, `q` quits. The mouse works too. `MIN_KEYS=emacs` or `vim` adds those key styles. Colours are jobwatch's own until you pick a theme on the Theme screen, or set `MIN_PALETTE`.

Screens update by themselves when a job records a run or the crontab changes.

## For scripts and cron

The same program has commands that run and exit. `jobwatch help` lists them:

```
jobwatch record NAME [--quiet] -- COMMAND...   run a job and record the run
jobwatch check [--shadow] [--notify] alert on problems: for a timer or cron
jobwatch schedule SPEC --on          run the check on a schedule (--undo turns it off)
jobwatch report | forecast | timeline [--json]
jobwatch import journal --unit UNIT [--user]   read history jobwatch did not record
jobwatch follow --unit UNIT [--user]           read a timer's service on every check
jobwatch follow --cron COMMAND --name JOB      the same for a line of /etc/crontab, /etc/cron.d or another account's crontab
jobwatch follow --anacron cron.daily           an anacron job: when it ran, and how it ended
jobwatch follow | unfollow JOB                 list them, or stop following one
jobwatch watch KIND [TARGET] [--max-age 26h]   look at a place or a tool on every check
jobwatch watch [--now] | unwatch NAME          list the watches (or the kinds), or stop one
jobwatch suggest [--add]                       what is set up here that it could follow or watch
jobwatch check --plugin                        one line and exit 0/1/2, for Nagios, Icinga, checkmk
jobwatch respace                     suggest start times; nothing is applied
```

`jobwatch --screen "Day"` opens one screen directly, and `jobwatch --version` says which version you have.

## Where things are kept

Everything is in `~/.local/share/min-loom/` (or `$XDG_DATA_HOME/min-loom`), private to you:

| | |
|---|---|
| `runs/` | one file a job: when each run started and ended, how it ended, and how much data it moved |
| `runs/imported/` | runs read from the journal or a log, kept apart from recorded ones |
| `recipes/` | each recorded job's command, and the background check's |
| `health/alerts.log` | alerts the check sent |
| `health/shadow.log` | what the check would have sent, in shadow |
| `health/mute.json` | findings you have muted |

Of what a command printed, the last 2,000 characters are kept, with passwords and tokens redacted; `jobwatch record NAME --quiet --` keeps none. What an imported log says is not kept, only the runs read from it. jobwatch sends nothing anywhere: alerts go to the log and standard output (so cron mails them and a timer puts them in the journal), and to a desktop notification if you turn that on.

`jobwatch --dir PATH` reads a history kept somewhere else, such as a copy of real runs to try jobwatch against. Cron runs jobwatch without `--dir`, so a history opened that way can be read but not scheduled from.

## What makes it trustworthy

- It says **"not enough runs yet"** rather than guessing. A trend needs 8 successful runs; a warning has to hold for three checks before it is sent, and a finding already sent is not sent again until it has gone away and come back.
- **Every finding shows its numbers**: the runs used, the test, and a date range rather than a single date.
- **Weekday and month-end cycles** are modelled before testing for a trend, so a heavy Monday is not reported as a slowdown.
- **False alarms are controlled across jobs**, so ten jobs tested at 5% do not produce a stream of spurious warnings.
- **Times are stored in UTC**, so daylight-saving changes do not create fake patterns in recorded runs. Times from rsync, rclone and cron logs are the exception: see [Known problems](#known-problems).
- **Jobs without end times** (a cron log) are marked lower confidence.
- **Contention between jobs is always worded as a hint.** Moving one job is the test.

The false-alarm rate and the detection of planted faults are measured against a simulator, with a scorecard every change has to hold or improve. It lives in [min-jobhealth](https://github.com/CurtisD4q/min-jobhealth/blob/main/SCORECARD.md).

## Safety, and what it does not do

- **It never changes a schedule** and never stops or moves a job. Respace is a suggestion.
- **The crontab is changed only when you agree**, one line at a time, with the line before and after shown first and an undo. A line that needs the shell (a redirect, a pipe) is not changed; jobwatch says to put it in a script.
- **Recorded commands run directly, never through a shell**, and their exit code is passed on. Their environment and output are not passed through unchanged yet.
- **Reading is read-only.** Import lists timers with `systemctl list-timers` and reads with `journalctl`; neither changes anything.

## What it works with

jobwatch reads the things backups have in common, so most tools need nothing written for them. How much it can tell depends on what the tool leaves behind.

| Kind of backup | Tools | What jobwatch can tell |
|---|---|---|
| Snapshots | Snapper, Timeshift, ZFS (sanoid, syncoid, zfs-auto-snapshot, zrepl, znapzend, pyznap), Btrfs (btrbk, yabsnap, snap-pac), LVM | Runs of their timers and cron lines; the snapshots themselves, the newest, and how full the pool or disk is; cleanup left off |
| Deduplicated, encrypted archives | Borg (borgmatic, Vorta, Pika Backup), restic (resticprofile, autorestic, Backrest), Kopia, duplicity (Déjà Dup, duply), rdiff-backup, rsnapshot, Back In Time | Runs, with what an exit code means; a repository's newest backup without its password; a lock left behind; the tool's own list when it has its password |
| Mirrors and sync | rsync, rclone, Unison, lsyncd, Syncthing, desktop cloud clients | Runs and their logs; Syncthing folder by folder; whether a sync program is running; the newest file in the synced folder |
| Disk images | Clonezilla, Rescuezilla, ddrescue, dd, partclone, fsarchiver, ReaR | The images afterwards: the newest, an empty part, an unfinished rescue; a drive that is put away |
| Configuration | Git, yadm, chezmoi, etckeeper, Stow, dotbot, rcm | The last commit; changes left uncommitted; commits left unpushed |
| Anything else | A script, a cloud service, a backup server | A `path` watch on what it writes, a `command` that prints when it last worked, or a `plugin` in the Nagios form |

What it cannot see: a backup made with the machine off (imaging from a USB stick) until its drive is attached; a backup another machine pulls from this one, or a backup server's own verdict (run jobwatch there, or use a `command` watch); a cloud service's own backups; and a run of a desktop app's scheduler as it happens (it sees the result, and whether the app is running).

## Known problems

Found on `main` at commit `7f594c8`.

**Recording** (reproduced)

- A recorded command gets only a few of your environment variables, such as `PATH` and `HOME`, and `LANG` and `LC_ALL` are set to `C`. Variables such as `RESTIC_REPOSITORY`, `BORG_REPO` and `SSH_AUTH_SOCK` are dropped, so a job that works on its own can fail when recorded.
- Only the end of what a command prints is passed on (about the last 2,000 characters in testing), and its errors come out on standard output. The app's own Add job, confirmation and Guide text still says output reaches cron.

**The background check** (reproduced)

- It exits 1 when any job has a problem, so its own run is recorded as failed. The next check then reports itself as failing, and carries on doing so after your jobs recover.
- The command-line report lists `jobwatch-check` as one of your jobs, and can warn that another job is nearing it. The screens leave it out.

**Imports and Respace** (reproduced with sample input)

- Backup tools: the restic, Borg and duplicity readers were run against real repositories (restic 0.16, Borg 1.2, duplicity 2); Kopia, Snapper, Timeshift, Déjà Dup, rdiff-backup and rsnapshot are read from saved output and layouts only. A Borg folder read without its key shows when it was last written, which may be a prune and not a backup. Borg 2 repositories are not recognised as folders. The `restic`, `borg` and `kopia` watches use the environment the check runs with, so a password given only in your own shell is not there for a check run from cron.
- Upkeep: restic and Borg write nothing readable without the key when they check or prune, so this is judged from the jobs jobwatch records or follows that run them, across all of that tool's jobs, not per repository. A check run some other way shows as missing until that job is recorded or followed, or the finding is muted. A recorded command does not get your environment, so give restic or Borg a password file in the command itself. Tested with real restic 0.16 (backup, check, forget --prune); Borg and borgmatic from their command lines; Kopia's maintenance from the JSON shape in Kopia's source, not a real repository.
- Sync: the Syncthing watch was run against a real Syncthing 1.27 with one device; out-of-step folders and absent devices are tested from saved answers. It reads Syncthing's API key from its `config.xml`, so the check must run as the account that runs Syncthing, and it asks only an address on this machine. Desktop cloud clients (Dropbox, Nextcloud and the like) are covered by a `process` watch and a `path` watch on the folder, not by reading the client's own state.
- Disk images: imaging from a USB stick happens with the system off, so jobwatch can only read the images afterwards, when their drive is attached and a check runs. The ddrescue reader was run against a real map (ddrescue 1.27); Clonezilla images are read from the layout its documentation gives, not from a real image. Nothing verifies that an image can be restored.
- Configuration: whether commits are pushed is what this machine last heard from the remote; jobwatch does not fetch. `/etc/.git` belongs to root, so an etckeeper watch needs the check run as root. The `git` and `etckeeper` watches were run with real git; `yadm` and `chezmoi` are tested from saved output. Nix and Home Manager generations have no watch of their own: use a `command` watch.
- Watches: listing Btrfs and LVM snapshots needs root, and a watch that cannot look says so. A folder is searched 4 folders deep and 50,000 entries at most for its newest file. ZFS, Btrfs and LVM are read from saved output in the tests, not from real pools.
- Followed jobs: reading the system's journal needs the `systemd-journal` group or root. Without it a timer still gives its last run, which systemd tells anyone, and a system cron line gives nothing and says so. A system cron line gives start times only, so it shows a missed run and not a failed one. Linux keeps no record of each program in `/etc/cron.daily` and the other folders, only of the folder: an anacron job (`/etc/anacrontab`, as most systems run those folders) says when it ran and whether it ended well, and a cron line says only when it started. A program in a folder that jobwatch knows (Snapper, etckeeper, sanoid, Timeshift, zfs-auto-snapshot) is suggested as a watch of what it makes. Other accounts' crontabs are listed when jobwatch runs as root.
- rsync and rclone: failed runs can count as successful. An rclone log with progress reports can turn one run into several, and an rsync run that stops early can be given the wrong length.
- Cron logs: lines are not filtered by job. ISO timestamps and `CROND` lines are not read.
- Respace misses overlaps across midnight, and can get the usual start wrong for a job that starts around midnight.

**From reading the code**

- A journal import that finds no runs still replaces that job's earlier import.
- Times in rsync, rclone and cron logs are read as UTC, even if the log uses local time.
- If a desktop notification fails, the check stops before sending the rest or printing its alerts.

## Not tested here

jobwatch was built in a container without systemd, a running cron daemon or a desktop. Systemd timers, the journal and desktop notifications are tested against saved output only; the crontab is read and written with the real `crontab` command. Screens are checked at 52 and 100 columns in a terminal emulator library, not yet in every real terminal.

## Accessibility: where it stands

Built in: plain words throughout, state always written out (never colour alone), the same keys on every page after the launch menu, keyboard and mouse, Emacs and vim key styles, and layouts that stack on a narrow terminal.

Not yet done: it has **not been tested with a screen reader or braille display**, or with people who have learning disabilities. A full-screen interface that redraws in place is hard for screen readers; until there is a plain mode, `jobwatch report` gives the same states as text. Two first steps exist: `MIN_ACCESSIBLE=1 jobwatch` puts the terminal's own cursor on the selected row and stops the screen changing on pointer movement, and `jobwatch --screen NAME --text` prints a page as plain text. Treat the above as groundwork, not a claim.

## In Emacs

`jobwatch.el` is the same list and day inside Emacs. `M-x jobwatch` lists the jobs; `t` opens the day.

```
emacs -batch -l jobwatch.el -l jobwatch-test.el -f ert-run-tests-batch-and-exit
```

## Built from

jobwatch is a program built with pmin (tier `example` in `pmin.json`). [min-loom](https://github.com/CurtisD4q/min-loom) records the jobs and reads their history, [min-jobhealth](https://github.com/CurtisD4q/min-jobhealth) (the engine behind Loom's health checks) judges them, and [min-kit](https://github.com/CurtisD4q/min-kit) draws the screens. Loom never imports the engine, so jobwatch uses min-jobhealth directly: its checks, alert tracking, mutes and the day picture. The checks, the simulator and the scorecard live in min-jobhealth; jobwatch's own commands (`internal/jw`) and screens (`internal/screens`) live here.

## Licence

Apache-2.0.
