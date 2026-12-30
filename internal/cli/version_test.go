package cli

import (
	"testing"

	"github.com/resurgentech/vmtool/internal/buildinfo"
	"github.com/resurgentech/vmtool/internal/config"
)

func init() {
	jsonCases["vmtool version"] = jsonCase{setup: func(t *testing.T) (string, []string) {
		return writeWorkdir(t, "", ""), []string{"version"}
	}}
}

const versionRev = "0123456789abcdef0123456789abcdef01234567"

// versionCases are the builds a binary can come from: what each prints for a
// person and with --json.
func versionCases() []versionCase {
	yes, no := true, false
	return []versionCase{
		{"stamps present",
			buildinfo.Info{Commit: versionRev, CommitTime: "2026-12-23T10:11:12Z", Modified: &no, GoVersion: "go1.99.0"},
			"commit: " + versionRev + "\ncommit time: 2026-12-23T10:11:12Z\nmodified: no\ngo: go1.99.0\n",
			map[string]any{"commit": versionRev, "commit_time": "2026-12-23T10:11:12Z", "modified": false, "go_version": "go1.99.0"}},
		{"modified tree",
			buildinfo.Info{Commit: versionRev, CommitTime: "2026-12-23T10:11:12Z", Modified: &yes, GoVersion: "go1.99.0"},
			"commit: " + versionRev + "\ncommit time: 2026-12-23T10:11:12Z\nmodified: yes (uncommitted changes at build time)\ngo: go1.99.0\n",
			map[string]any{"commit": versionRev, "commit_time": "2026-12-23T10:11:12Z", "modified": true, "go_version": "go1.99.0"}},
		{"stamps missing",
			buildinfo.Info{Commit: "unknown", CommitTime: "unknown", GoVersion: "go1.99.0"},
			"commit: unknown\ncommit time: unknown\nmodified: unknown\ngo: go1.99.0\n",
			map[string]any{"commit": "unknown", "commit_time": "unknown", "modified": nil, "go_version": "go1.99.0"}},
	}
}

type versionCase struct {
	name string
	info buildinfo.Info
	text string
	obj  map[string]any
}

// version and --version print the same thing, with no config.yml, no key and
// no host: the working directory is empty.
func TestVersion(t *testing.T) {
	t.Setenv(config.TokenEnv, "")
	old := readBuildInfo
	t.Cleanup(func() { readBuildInfo = old })
	for _, tc := range versionCases() {
		readBuildInfo = func() buildinfo.Info { return tc.info }
		for _, word := range []string{"version", "--version"} {
			t.Run(tc.name+"/"+word, func(t *testing.T) {
				dir := writeWorkdir(t, "", "")
				r := runContract(t, dir, "vmtool version", word)
				if r.code != 0 || r.err != nil || r.out != tc.text || r.errOut != "" || r.leak != "" {
					t.Errorf("exit %d, err %v, stderr %q, stdout:\n%s\nwant:\n%s", r.code, r.err, r.errOut, r.out, tc.text)
				}

				r, o := runJSON(t, dir, "vmtool version", word)
				if r.code != 0 || r.errOut != "" || r.leak != "" || oneObject(r.out) != nil {
					t.Fatalf("--json: exit %d, stderr %q, stdout %q", r.code, r.errOut, r.out)
				}
				if len(o) != len(tc.obj) {
					t.Errorf("--json: %v, want %v", o, tc.obj)
				}
				for k, want := range tc.obj {
					if got, ok := o[k]; !ok || got != want {
						t.Errorf("--json %s: %v (present %v), want %v", k, got, ok, want)
					}
				}
			})
		}
	}
}
