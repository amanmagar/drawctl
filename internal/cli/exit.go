package cli

import (
	"errors"
	"fmt"

	"github.com/amanmagar/drawctl/pkg/config"
	"github.com/amanmagar/drawctl/pkg/extract"
	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/synth"
)

// Standard CLI exit codes for drawctl.
const (
	ExitOK      = 0
	ExitRuntime = 1
	ExitUsage   = 2
)

// UsageError indicates invalid CLI usage, config errors, unreadable files, or malformed IR/XML (exit code 2).
type UsageError struct {
	Err error
}

func (e *UsageError) Error() string {
	if e == nil || e.Err == nil {
		return "invalid usage"
	}
	return e.Err.Error()
}

func (e *UsageError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// NewUsageError wraps a formatted message as a UsageError.
func NewUsageError(format string, args ...any) error {
	return &UsageError{Err: fmt.Errorf(format, args...)}
}

// DriftError indicates repository drift or broken provenance detected by drawctl check (exit code 1).
type DriftError struct {
	Err error
}

func (e *DriftError) Error() string {
	if e == nil || e.Err == nil {
		return "drift detected"
	}
	return e.Err.Error()
}

func (e *DriftError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// ExitCode maps an error returned by a CLI command to its process exit code.
func ExitCode(err error) int {
	if err == nil {
		return ExitOK
	}
	var usageErr *UsageError
	if errors.As(err, &usageErr) {
		return ExitUsage
	}
	if errors.Is(err, config.ErrInvalidConfig) {
		return ExitUsage
	}
	if errors.Is(err, extract.ErrInvalidRemoteURL) {
		return ExitUsage
	}
	if errors.Is(err, synth.ErrUnsupportedProvider) {
		return ExitUsage
	}
	var irErr *ir.ValidationError
	if errors.As(err, &irErr) {
		return ExitUsage
	}
	var driftErr *DriftError
	if errors.As(err, &driftErr) {
		return ExitRuntime
	}
	return ExitRuntime
}
