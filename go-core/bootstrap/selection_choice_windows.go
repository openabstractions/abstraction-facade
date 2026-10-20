package bootstrap

import (
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
)

// Two registered installations happen when a person installs OpenAbstractions
// for one scope while the other scope's install is still registered, such as a
// per-user install beside a per-machine one. Both are registered by Windows
// Installer for this user, so either is as trusted as a single one would be.
// The install scope ruling of 2026-11-22 (decisions/RULINGS-2026-11-22-
// owner-designs.md, design C) installs OA once per machine and keeps a
// per-user install only as the fallback: selection prefers the per-machine
// install and writes a log line. An install whose runtime program is gone
// loses to one whose program is present, and of two in the same scope the
// newest version wins.
func chooseInstallation(found []installedRuntime, q installationQueries) (installedRuntime, string) {
	candidates := found
	if q.present != nil {
		var present []installedRuntime
		for _, r := range found {
			if q.present(r.program()) {
				present = append(present, r)
			}
		}
		if len(present) == 1 {
			return present[0], "the other install has no runtime program"
		}
		if len(present) > 1 {
			candidates = present
		}
	}
	best := candidates[0]
	for _, r := range candidates[1:] {
		switch {
		case !r.perUser() && best.perUser():
			best = r
		case r.perUser() == best.perUser() && compareVersions(r.version, best.version) > 0:
			best = r
		}
	}
	if !best.perUser() {
		return best, "OpenAbstractions installed for everyone takes precedence over a per-user install"
	}
	return best, "it is the newest"
}

// compareVersions orders dotted numeric versions; a missing or non-numeric
// part reads as zero.
func compareVersions(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < max(len(as), len(bs)); i++ {
		var x, y int
		if i < len(as) {
			x, _ = strconv.Atoi(strings.TrimSpace(as[i]))
		}
		if i < len(bs) {
			y, _ = strconv.Atoi(strings.TrimSpace(bs[i]))
		}
		if x != y {
			if x > y {
				return 1
			}
			return -1
		}
	}
	return 0
}

var notedInstallations sync.Map

// noteChosenInstallation writes one log line per process for each choice.
func noteChosenInstallation(chosen installedRuntime, found []installedRuntime, why string) {
	dirs := make([]string, 0, len(found))
	for _, r := range found {
		dirs = append(dirs, r.dir)
	}
	line := "OpenAbstractions is installed in " + strings.Join(dirs, " and ") + "; using " + chosen.dir + " because " + why + "."
	if _, seen := notedInstallations.LoadOrStore(line, true); !seen {
		slog.Info(line)
	}
}

func programPresent(program string) bool {
	info, err := os.Stat(program)
	return err == nil && info.Mode().IsRegular()
}
