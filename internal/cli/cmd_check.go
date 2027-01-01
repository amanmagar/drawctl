package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/amanmagar/drawctl/pkg/check"
)

func init() {
	RegisterCommand(Command{
		Name:    "check",
		Summary: "Verify embedded diagram provenance and detect repository drift offline (zero LLM)",
		Usage:   "drawctl check <diagram.drawio|.drawio.svg> [--repo .] [--strict]",
		Run:     runCheck,
	})
}

func runCheck(ctx context.Context, app *App, args []string) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	var repoFlag string
	var strictFlag bool
	fs.StringVar(&repoFlag, "repo", ".", "path to target repository root")
	fs.BoolVar(&strictFlag, "strict", false, "fail on uncovered entrypoint/service/workload drift warnings")

	pos, err := ParseCommandFlags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return NewUsageError("check requires exactly 1 <diagram.drawio|.drawio.svg> argument, got %d", len(pos))
	}

	strictSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "strict" {
			strictSet = true
		}
	})

	strict := false
	var exclude []string
	if app != nil && app.GlobalCfg != nil {
		strict = app.GlobalCfg.Check.Strict
		exclude = app.GlobalCfg.Extract.Exclude
	}
	if strictSet {
		strict = strictFlag
	}

	repoDir := strings.TrimSpace(repoFlag)
	if repoDir == "" {
		repoDir = "."
	}

	report, err := check.Check(ctx, check.Options{
		DiagramPath: pos[0],
		RepoDir:     repoDir,
		Strict:      strict,
		Exclude:     exclude,
	})
	if err != nil {
		if errors.Is(err, check.ErrMalformedDiagram) || errors.Is(err, check.ErrInvalidRepo) {
			return &UsageError{Err: err}
		}
		return err
	}

	printCheckReport(app, report, strict)

	if !report.Passed(strict) {
		return &DriftError{
			Err: fmt.Errorf(
				"check failed: %d broken provenance error(s), %d uncovered component(s) (strict=%t)",
				len(report.BrokenProvenance),
				len(report.UncoveredComponents),
				strict,
			),
		}
	}
	return nil
}

func printCheckReport(app *App, report *check.Report, strict bool) {
	if app == nil || report == nil {
		return
	}

	for _, bp := range report.BrokenProvenance {
		nodeRef := bp.CellID
		if bp.ModelID != "" && bp.ModelID != bp.CellID {
			nodeRef = fmt.Sprintf("%s (%s)", bp.CellID, bp.ModelID)
		}
		fmt.Fprintf(
			app.Stderr,
			"ERROR broken-provenance tab=%q cell=%q path=%q: %s\n",
			bp.DiagramID,
			nodeRef,
			bp.Provenance,
			bp.Reason,
		)
	}

	driftLevel := "WARN"
	if strict {
		driftLevel = "ERROR"
	}
	for _, uc := range report.UncoveredComponents {
		detail := uc.Kind
		if uc.Subkind != "" {
			detail += "/" + uc.Subkind
		}
		fmt.Fprintf(
			app.Stderr,
			"%s uncovered-component kind=%s name=%q path=%q\n",
			driftLevel,
			detail,
			uc.Name,
			uc.Path,
		)
	}

	status := "PASS"
	if !report.Passed(strict) {
		status = "FAIL"
	} else if len(report.UncoveredComponents) > 0 {
		status = "PASS (with warnings)"
	}

	fmt.Fprintf(
		app.Stdout,
		"check %s: diagram=%s repo=%s checked_provenances=%d broken_provenance=%d uncovered_components=%d strict=%t\n",
		status,
		report.DiagramPath,
		report.RepoDir,
		report.CheckedProvenances,
		len(report.BrokenProvenance),
		len(report.UncoveredComponents),
		strict,
	)

	if report.GitChurn != nil && report.GitChurn.Available {
		switch {
		case report.GitChurn.DiagramCommit == "":
			fmt.Fprintf(app.Stdout, "git-churn: head=%s diagram_commit=<none>\n", shortSHA(report.GitChurn.HeadCommit))
		case report.GitChurn.UpToDate:
			fmt.Fprintf(app.Stdout, "git-churn: up-to-date at %s\n", shortSHA(report.GitChurn.HeadCommit))
		case report.GitChurn.CommitsBehind >= 0:
			fmt.Fprintf(
				app.Stdout,
				"git-churn: diagram_commit=%s head=%s commits_behind=%d\n",
				shortSHA(report.GitChurn.DiagramCommit),
				shortSHA(report.GitChurn.HeadCommit),
				report.GitChurn.CommitsBehind,
			)
		default:
			fmt.Fprintf(
				app.Stdout,
				"git-churn: diagram_commit=%s head=%s commits_behind=unknown\n",
				shortSHA(report.GitChurn.DiagramCommit),
				shortSHA(report.GitChurn.HeadCommit),
			)
		}
	}
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
