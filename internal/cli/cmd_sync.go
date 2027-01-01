package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/render"
	"github.com/amanmagar/drawctl/pkg/syncer"
)

func init() {
	RegisterCommand(Command{
		Name:    "sync",
		Summary: "Reconcile an existing .drawio / .drawio.svg diagram with updated IR while preserving layout",
		Usage:   "drawctl sync <existing.drawio|.drawio.svg> <ir.json> [-o out] [--prune]",
		Run:     runSync,
	})
}

func runSync(_ context.Context, app *App, args []string) error {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	var outFlag string
	var pruneFlag bool
	fs.StringVar(&outFlag, "o", "", "output file prefix (defaults to existing diagram prefix)")
	fs.BoolVar(&pruneFlag, "prune", false, "delete removed elements instead of marking them stale")

	pos, err := ParseCommandFlags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return NewUsageError("sync requires <existing.drawio|.drawio.svg> <ir.json>, got %d argument(s)", len(pos))
	}

	var outSet, pruneSet bool
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "o":
			outSet = true
		case "prune":
			pruneSet = true
		}
	})

	existingPath := pos[0]
	irPath := pos[1]

	existing, err := render.ReadDiagramFile(existingPath)
	if err != nil {
		return NewUsageError("read existing diagram %q: %v", existingPath, err)
	}

	irBytes, err := os.ReadFile(irPath)
	if err != nil {
		return NewUsageError("read IR file %q: %v", irPath, err)
	}

	doc, err := ir.DecodeJSON(irBytes)
	if err != nil {
		return NewUsageError("parse IR file %q: %v", irPath, err)
	}

	detail := "compact"
	prune := false
	if app != nil && app.GlobalCfg != nil {
		if app.GlobalCfg.Extract.TerraformDetail != "" {
			detail = app.GlobalCfg.Extract.TerraformDetail
		}
		prune = app.GlobalCfg.Sync.Prune
	}
	if pruneSet {
		prune = pruneFlag
	}

	if err := ir.Validate(doc, ir.ValidateOptions{Detail: detail}); err != nil {
		return &UsageError{Err: err}
	}

	res, err := syncer.Sync(existing, doc, syncer.Options{
		Prune:  prune,
		Repo:   doc.Metadata.Repo,
		Commit: doc.Metadata.Commit,
		Detail: detail,
	})
	if err != nil {
		return fmt.Errorf("sync failed: %w", err)
	}

	outPrefix := render.NormalizeOutputPrefix(existingPath)
	if outSet {
		if strings.TrimSpace(outFlag) == "" {
			return NewUsageError("-o requires a non-empty output prefix")
		}
		outPrefix = render.NormalizeOutputPrefix(outFlag)
	}

	written, err := render.RenderDecodedToPrefix(res.Workbook, outPrefix)
	if err != nil {
		return fmt.Errorf("render synced output: %w", err)
	}

	for _, c := range res.Conflicts {
		fmt.Fprintf(
			app.Stderr,
			"conflict: view=%q element=%q manual_label=%q source_label=%q new_label=%q\n",
			c.View,
			c.ElementID,
			c.ManualLabel,
			c.SourceLabel,
			c.NewLabel,
		)
	}

	for _, p := range written {
		fmt.Fprintln(app.Stdout, p)
	}
	return nil
}
