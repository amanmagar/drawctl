package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/amanmagar/drawctl/pkg/extract"
)

func init() {
	RegisterCommand(Command{
		Name:    "extract",
		Summary: "Extract deterministic repository structural facts into RepoFacts JSON",
		Usage:   "drawctl extract [path|url] [--ref <ref>] [--detail compact|full] [--exclude <glob,...>] [-o facts.json]",
		Run:     runExtract,
	})
}

func runExtract(ctx context.Context, app *App, args []string) error {
	fs := flag.NewFlagSet("extract", flag.ContinueOnError)
	var refFlag string
	var detailFlag string
	var excludeFlag string
	var outFlag string
	fs.StringVar(&refFlag, "ref", "", "branch, tag, or commit SHA for remote repositories")
	fs.StringVar(&detailFlag, "detail", "", "extraction detail level (compact|full)")
	fs.StringVar(&excludeFlag, "exclude", "", "comma-separated exclude glob patterns")
	fs.StringVar(&outFlag, "o", "", "output JSON file path (defaults to stdout)")

	pos, err := ParseCommandFlags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return NewUsageError("extract accepts at most 1 [path|url] argument, got %d", len(pos))
	}

	source := "."
	if len(pos) == 1 {
		source = pos[0]
	}

	var detailSet, excludeSet bool
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "detail":
			detailSet = true
		case "exclude":
			excludeSet = true
		}
	})

	detail := "compact"
	var exclude []string
	if app != nil && app.GlobalCfg != nil {
		if app.GlobalCfg.Extract.TerraformDetail != "" {
			detail = app.GlobalCfg.Extract.TerraformDetail
		}
		if app.GlobalCfg.Extract.Exclude != nil {
			exclude = app.GlobalCfg.Extract.Exclude
		}
	}
	if detailSet {
		detail = strings.TrimSpace(detailFlag)
	}
	if detail != "compact" && detail != "full" {
		return NewUsageError("invalid --detail %q; allowed: compact, full", detail)
	}

	if excludeSet {
		exclude = parseCSVGlobs(excludeFlag)
	}

	rf, err := extract.Extract(ctx, source, extract.ExtractOptions{
		Ref:     strings.TrimSpace(refFlag),
		Detail:  detail,
		Exclude: exclude,
	})
	if err != nil {
		return fmt.Errorf("extract failed: %w", err)
	}

	data, err := json.MarshalIndent(rf, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal facts JSON: %w", err)
	}
	data = append(data, '\n')

	outPath := strings.TrimSpace(outFlag)
	if outPath != "" && outPath != "-" {
		dir := filepath.Dir(outPath)
		if dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return fmt.Errorf("create output directory %q: %w", dir, err)
			}
		}
		if err := os.WriteFile(outPath, data, 0o644); err != nil {
			return fmt.Errorf("write facts file %q: %w", outPath, err)
		}
		return nil
	}

	if _, err := app.Stdout.Write(data); err != nil {
		return fmt.Errorf("write facts stdout: %w", err)
	}
	return nil
}

func parseCSVGlobs(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
