package buildinfo

import (
	"runtime/debug"
	"testing"
)

func TestInfoFrom(t *testing.T) {
	const rev, when = "0123456789abcdef0123456789abcdef01234567", "2026-12-23T10:11:12Z"
	yes, no := true, false
	build := func(settings ...string) *debug.BuildInfo {
		// A module version (Go writes a pseudo-version into a VCS build) must
		// not stand in for the commit.
		bi := &debug.BuildInfo{GoVersion: "go1.99.0", Main: debug.Module{Version: "v0.0.0-20261223101112-0123456789ab"}}
		for i := 0; i < len(settings); i += 2 {
			bi.Settings = append(bi.Settings, debug.BuildSetting{Key: settings[i], Value: settings[i+1]})
		}
		return bi
	}
	for _, tc := range []struct {
		name         string
		bi           *debug.BuildInfo
		ok           bool
		stamp        string
		commit, time string
		modified     *bool
		goVersion    string
	}{
		{"stamps present", build("vcs.revision", rev, "vcs.time", when, "vcs.modified", "false"), true, "", rev, when, &no, "go1.99.0"},
		{"modified tree", build("vcs.revision", rev, "vcs.time", when, "vcs.modified", "true"), true, "", rev, when, &yes, "go1.99.0"},
		{"stamps missing", build("-buildmode", "exe"), true, "", "unknown", "unknown", nil, "go1.99.0"},
		{"no modified stamp", build("vcs.revision", rev), true, "", rev, "unknown", nil, "go1.99.0"},
		{"no build info", nil, false, "", "unknown", "unknown", nil, "unknown"},
		{"deploy's stamp", build(), true, rev, rev, "unknown", &no, "go1.99.0"},
		{"deploy's stamp, modified", build(), true, rev + "+dirty", rev, "unknown", &yes, "go1.99.0"},
		{"vcs wins over the stamp", build("vcs.revision", rev, "vcs.modified", "false"), true, "deadbeef+dirty", rev, "unknown", &no, "go1.99.0"},
	} {
		got := infoFrom(tc.bi, tc.ok, tc.stamp)
		if got.Commit != tc.commit || got.CommitTime != tc.time || got.GoVersion != tc.goVersion {
			t.Errorf("%s: %+v, want commit %q, time %q, go %q", tc.name, got, tc.commit, tc.time, tc.goVersion)
		}
		if (got.Modified == nil) != (tc.modified == nil) || (got.Modified != nil && *got.Modified != *tc.modified) {
			t.Errorf("%s: modified %v, want %v", tc.name, got.Modified, tc.modified)
		}
	}
}
