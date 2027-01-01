package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"runtime"
	"runtime/debug"
)

// Build metadata injected at release time via -ldflags.
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

// BuildInfo describes the compiled drawctl binary identity.
type BuildInfo struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	Date      string `json:"date"`
	GoVersion string `json:"go_version"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
}

func init() {
	RegisterCommand(Command{
		Name:    "version",
		Summary: "Print drawctl version and build metadata",
		Usage:   "drawctl version [--json]",
		Run:     runVersion,
	})
}

// ResolveBuildInfo returns ldflags metadata, falling back to Go module/VCS
// build info when installed via `go install github.com/amanmagar/drawctl/cmd/drawctl@vX.Y.Z`.
func ResolveBuildInfo() BuildInfo {
	info := BuildInfo{
		Version:   Version,
		Commit:    Commit,
		Date:      Date,
		GoVersion: runtime.Version(),
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
	}

	bi, ok := debug.ReadBuildInfo()
	if !ok || bi == nil {
		return info
	}

	if info.Version == "dev" && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		info.Version = bi.Main.Version
	}
	for _, setting := range bi.Settings {
		switch setting.Key {
		case "vcs.revision":
			if info.Commit == "none" && setting.Value != "" {
				if len(setting.Value) > 12 {
					info.Commit = setting.Value[:12]
				} else {
					info.Commit = setting.Value
				}
			}
		case "vcs.time":
			if info.Date == "unknown" && setting.Value != "" {
				info.Date = setting.Value
			}
		}
	}
	return info
}

func runVersion(_ context.Context, app *App, args []string) error {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	var asJSON bool
	fs.BoolVar(&asJSON, "json", false, "output version metadata as JSON")

	pos, err := ParseCommandFlags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return NewUsageError("version accepts no positional arguments, got %d", len(pos))
	}

	info := ResolveBuildInfo()
	if asJSON {
		data, err := json.MarshalIndent(info, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal version JSON: %w", err)
		}
		data = append(data, '\n')
		if _, err := app.Stdout.Write(data); err != nil {
			return fmt.Errorf("write version JSON: %w", err)
		}
		return nil
	}

	printVersionLine(app.Stdout)
	return nil
}

func printVersionLine(w io.Writer) {
	info := ResolveBuildInfo()
	fmt.Fprintf(
		w,
		"drawctl %s (commit: %s, built: %s, go: %s, platform: %s/%s)\n",
		info.Version,
		info.Commit,
		info.Date,
		info.GoVersion,
		info.OS,
		info.Arch,
	)
}

func isVersionToken(arg string) bool {
	return arg == "--version" || arg == "-version" || arg == "-v"
}
