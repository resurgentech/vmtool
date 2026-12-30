// Package buildinfo reports which build of vmtool is running.
package buildinfo

import (
	"runtime/debug"
	"strings"
)

// Unknown is what a part of Info reads when the binary does not carry it.
const Unknown = "unknown"

// Info is what the binary knows about its own build. A part it does not carry
// is Unknown (Modified: nil).
type Info struct {
	Commit     string
	CommitTime string // RFC 3339, as Go stamps it
	Modified   *bool  // the tree had uncommitted changes when it was built
	GoVersion  string
}

// Read reads the running binary's Info.
func Read() Info {
	bi, ok := debug.ReadBuildInfo()
	return infoFrom(bi, ok, stamped)
}

// infoFrom takes the commit from the VCS stamps, else from stamp (which has no
// time). Unlike Version it never answers with the module version: that is not
// a commit to compare with a checkout.
func infoFrom(bi *debug.BuildInfo, ok bool, stamp string) Info {
	in := Info{Commit: Unknown, CommitTime: Unknown, GoVersion: Unknown}
	if ok && bi != nil {
		if bi.GoVersion != "" {
			in.GoVersion = bi.GoVersion
		}
		for _, s := range bi.Settings {
			if s.Value == "" {
				continue
			}
			switch s.Key {
			case "vcs.revision":
				in.Commit = s.Value
			case "vcs.time":
				in.CommitTime = s.Value
			case "vcs.modified":
				dirty := s.Value == "true"
				in.Modified = &dirty
			}
		}
	}
	if in.Commit == Unknown && stamp != "" {
		rev, dirty := strings.CutSuffix(stamp, "+dirty")
		in.Commit, in.Modified = rev, &dirty
	}
	return in
}

// stamped is the revision a build was told about with
// -ldflags "-X github.com/resurgentech/vmtool/internal/buildinfo.stamped=<rev>".
// Nothing else sets it. It stands for a build that has no VCS information of
// its own, such as `just deploy`'s, which builds from a copy without .git.
var stamped string

// Version is the module version, else the VCS revision (with +dirty for a
// modified tree), else the stamped revision, else "unknown".
func Version() string {
	bi, ok := debug.ReadBuildInfo()
	return from(bi, ok, stamped)
}

func from(bi *debug.BuildInfo, ok bool, stamp string) string {
	unknown := "unknown"
	if stamp != "" {
		unknown = stamp
	}
	if !ok || bi == nil {
		return unknown
	}
	if v := bi.Main.Version; v != "" && v != "(devel)" {
		return v
	}
	rev, dirty := "", false
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if rev == "" {
		return unknown
	}
	if dirty {
		rev += "+dirty"
	}
	return rev
}
