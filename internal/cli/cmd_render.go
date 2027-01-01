package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/layout"
	"github.com/amanmagar/drawctl/pkg/render"
)

func init() {
	RegisterCommand(Command{
		Name:    "render",
		Summary: "Validate Architecture IR JSON, solve layouts, and emit .drawio / .drawio.svg",
		Usage:   "drawctl render <ir.json> [-o prefix] [--types context,containers,sequence,deployment] [--detail compact|full]",
		Run:     runRender,
	})
}

func runRender(_ context.Context, app *App, args []string) error {
	fs := flag.NewFlagSet("render", flag.ContinueOnError)
	var outFlag string
	var typesFlag string
	var detailFlag string
	fs.StringVar(&outFlag, "o", "", "output file prefix (strips .drawio / .drawio.svg)")
	fs.StringVar(&typesFlag, "types", "", "comma-separated diagram view types to render")
	fs.StringVar(&detailFlag, "detail", "", "layout detail level (compact|full)")

	pos, err := ParseCommandFlags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return NewUsageError("render requires exactly 1 <ir.json> argument, got %d", len(pos))
	}

	typesSet := false
	detailSet := false
	outSet := false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "types":
			typesSet = true
		case "detail":
			detailSet = true
		case "o":
			outSet = true
		}
	})

	irBytes, err := os.ReadFile(pos[0])
	if err != nil {
		return NewUsageError("read IR file %q: %v", pos[0], err)
	}

	doc, err := ir.DecodeJSON(irBytes)
	if err != nil {
		return NewUsageError("parse IR file %q: %v", pos[0], err)
	}

	detail := "compact"
	if app.GlobalCfg != nil && app.GlobalCfg.Extract.TerraformDetail != "" {
		detail = app.GlobalCfg.Extract.TerraformDetail
	}
	if detailSet {
		detail = strings.TrimSpace(detailFlag)
	}
	if detail != "compact" && detail != "full" {
		return NewUsageError("invalid --detail %q; allowed: compact, full", detail)
	}

	if err := ir.Validate(doc, ir.ValidateOptions{Detail: detail}); err != nil {
		return &UsageError{Err: err}
	}

	var selectedTypes []string
	if typesSet {
		for _, part := range strings.Split(typesFlag, ",") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				selectedTypes = append(selectedTypes, trimmed)
			}
		}
		if len(selectedTypes) == 0 {
			return NewUsageError("--types must specify at least one view type when provided")
		}
		available := make(map[string]bool, len(doc.Views))
		for _, v := range doc.Views {
			available[v.Type] = true
		}
		for _, req := range selectedTypes {
			if !available[req] {
				return NewUsageError("requested view type %q is not present in %q", req, pos[0])
			}
		}
	}

	wb, err := layout.SolveWorkbook(doc, selectedTypes, layout.Options{Detail: detail})
	if err != nil {
		return fmt.Errorf("layout failed: %w", err)
	}

	outPrefix := "architecture"
	if app.GlobalCfg != nil && app.GlobalCfg.Output != "" {
		outPrefix = app.GlobalCfg.Output
	}
	if outSet {
		outPrefix = outFlag
	}

	written, err := render.RenderToPrefix(wb, outPrefix, render.RenderOptions{
		Repo:   doc.Metadata.Repo,
		Commit: doc.Metadata.Commit,
	})
	if err != nil {
		return fmt.Errorf("render failed: %w", err)
	}

	for _, p := range written {
		fmt.Fprintln(app.Stdout, p)
	}
	return nil
}
