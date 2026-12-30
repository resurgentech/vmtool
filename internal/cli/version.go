package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/resurgentech/vmtool/internal/buildinfo"
	"github.com/spf13/cobra"
)

// readBuildInfo reads the running binary's build information. Tests replace
// it: what a test binary carries depends on how it was built.
var readBuildInfo = buildinfo.Read

// versionJSON is `version --json`. Every field is always there: a part the
// binary does not carry is "unknown", and modified is then null.
type versionJSON struct {
	Commit     string `json:"commit"`
	CommitTime string `json:"commit_time"`
	Modified   *bool  `json:"modified"`
	GoVersion  string `json:"go_version"`
}

func versionObject(in buildinfo.Info) versionJSON {
	return versionJSON{Commit: in.Commit, CommitTime: in.CommitTime, Modified: in.Modified, GoVersion: in.GoVersion}
}

func writeVersion(w io.Writer, in buildinfo.Info) error {
	modified := buildinfo.Unknown
	if in.Modified != nil {
		modified = "no"
		if *in.Modified {
			modified = "yes (uncommitted changes at build time)"
		}
	}
	_, err := fmt.Fprintf(w, "commit: %s\ncommit time: %s\nmodified: %s\ngo: %s\n", in.Commit, in.CommitTime, modified, in.GoVersion)
	return err
}

func versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Show the commit this vmtool binary was built from",
		Long: `Show the commit this vmtool binary was built from, the commit's time, whether
the checkout had uncommitted changes (untracked files count) when it was built,
and the Go version. It describes this binary only, not a daemon or the store,
and needs no config.yml, key or network. What the binary does not carry (built
with 'go run' or -buildvcs=false) is "unknown", and the exit code is still 0.
'vmtool --version' prints the same.

A binary is stale when its commit is not the one 'git log -1' shows in the
checkout; 'just build' makes a new one.`,
		Example: `  vmtool version
  vmtool version --json

  Tip: with --json stdout is {"commit", "commit_time", "modified",
  "go_version"}; modified is true, false, or null when it is unknown.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if jsonMode(cmd) {
				return emit(cmd, versionObject(readBuildInfo()))
			}
			return writeVersion(cmd.OutOrStdout(), readBuildInfo())
		},
	}
}

// versionJSONAnnotation holds, on the root command, what --version prints with
// --json.
const versionJSONAnnotation = "version-json"

// addVersionFlag gives root cobra's own --version, printing what the version
// command prints. Cobra answers it from a template before any hook runs, so
// both forms are made here and the template picks one by --json.
func addVersionFlag(root *cobra.Command) {
	in := readBuildInfo()
	var text strings.Builder
	_ = writeVersion(&text, in)
	obj, err := json.MarshalIndent(versionObject(in), "", "  ")
	if err != nil {
		return // cannot happen: strings and a bool
	}
	root.Version = text.String()
	root.Annotations = map[string]string{versionJSONAnnotation: string(obj) + "\n"}
	root.SetVersionTemplate(`{{if eq (.Flag "` + jsonFlagName + `").Value.String "true"}}{{index .Annotations "` + versionJSONAnnotation + `"}}{{else}}{{.Version}}{{end}}`)
	root.Flags().Bool("version", false, "print what 'vmtool version' prints")
}
