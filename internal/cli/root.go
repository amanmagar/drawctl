package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/amanmagar/drawctl/pkg/config"
)

// Command defines a registered CLI subcommand.
type Command struct {
	Name    string
	Summary string
	Usage   string
	Run     func(ctx context.Context, app *App, args []string) error
}

// App provides injected I/O, environment access, and loaded configuration to commands.
type App struct {
	Stdout     io.Writer
	Stderr     io.Writer
	Getenv     func(string) string
	ConfigPath string
	GlobalCfg  *config.Config
}

var (
	cmdMu    sync.RWMutex
	commands = map[string]Command{}
)

// RegisterCommand registers a CLI subcommand by name.
func RegisterCommand(cmd Command) {
	cmdMu.Lock()
	defer cmdMu.Unlock()
	commands[cmd.Name] = cmd
}

// Main is the primary CLI entrypoint returning a Unix exit code (0, 1, or 2).
func Main(args []string, stdout, stderr io.Writer) int {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}

	app := &App{
		Stdout: stdout,
		Stderr: stderr,
		Getenv: os.Getenv,
	}

	cfgPath, remaining, err := extractGlobalConfigFlag(args)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return ExitUsage
	}
	app.ConfigPath = cfgPath

	if len(remaining) == 0 || isHelpToken(remaining[0]) {
		printRootUsage(stdout)
		return ExitOK
	}

	if isVersionToken(remaining[0]) {
		printVersionLine(stdout)
		return ExitOK
	}

	if remaining[0] == "help" {
		if len(remaining) > 1 {
			if cmd, ok := lookupCommand(remaining[1]); ok {
				printCommandHelp(stdout, cmd)
				return ExitOK
			}
			fmt.Fprintf(stderr, "error: unknown command %q\n", remaining[1])
			printRootUsage(stderr)
			return ExitUsage
		}
		printRootUsage(stdout)
		return ExitOK
	}

	subName := remaining[0]
	cmd, ok := lookupCommand(subName)
	if !ok {
		fmt.Fprintf(stderr, "error: unknown command %q\n", subName)
		printRootUsage(stderr)
		return ExitUsage
	}

	subArgs := remaining[1:]
	if hasHelpFlag(subArgs) {
		printCommandHelp(stdout, cmd)
		return ExitOK
	}

	wd, _ := os.Getwd()
	userCfgDir, _ := os.UserConfigDir()
	cfg, err := config.Load(config.LoadOptions{
		ConfigPath:    app.ConfigPath,
		WorkDir:       wd,
		UserConfigDir: userCfgDir,
		Getenv:        app.Getenv,
	})
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return ExitCode(err)
	}
	app.GlobalCfg = cfg

	if err := cmd.Run(context.Background(), app, subArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printCommandHelp(stdout, cmd)
			return ExitOK
		}
		fmt.Fprintf(stderr, "error: %v\n", err)
		return ExitCode(err)
	}
	return ExitOK
}

// ParseCommandFlags parses flags appearing either before or after positional
// arguments while preserving "--" end-of-flags semantics.
func ParseCommandFlags(fs *flag.FlagSet, args []string) ([]string, error) {
	fs.SetOutput(io.Discard)
	remaining := slices.Clone(args)
	positional := make([]string, 0, len(args))

	for len(remaining) > 0 {
		if err := fs.Parse(remaining); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, flag.ErrHelp
			}
			return nil, &UsageError{Err: err}
		}

		rest := fs.Args()
		if len(rest) == 0 {
			break
		}

		consumed := len(remaining) - len(rest)
		if consumed > 0 && remaining[consumed-1] == "--" {
			positional = append(positional, rest...)
			break
		}

		positional = append(positional, rest[0])
		remaining = rest[1:]
	}

	return positional, nil
}

func extractGlobalConfigFlag(args []string) (string, []string, error) {
	var cfgPath string
	filtered := make([]string, 0, len(args))

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			filtered = append(filtered, args[i:]...)
			break
		}
		if arg == "--config" || arg == "-config" {
			if i+1 >= len(args) {
				return "", nil, NewUsageError("%s requires a file path", arg)
			}
			cfgPath = args[i+1]
			if strings.TrimSpace(cfgPath) == "" {
				return "", nil, NewUsageError("%s requires a non-empty file path", arg)
			}
			i++
			continue
		}
		if strings.HasPrefix(arg, "--config=") {
			cfgPath = strings.TrimPrefix(arg, "--config=")
			if strings.TrimSpace(cfgPath) == "" {
				return "", nil, NewUsageError("--config requires a non-empty file path")
			}
			continue
		}
		if strings.HasPrefix(arg, "-config=") {
			cfgPath = strings.TrimPrefix(arg, "-config=")
			if strings.TrimSpace(cfgPath) == "" {
				return "", nil, NewUsageError("-config requires a non-empty file path")
			}
			continue
		}
		filtered = append(filtered, arg)
	}
	return cfgPath, filtered, nil
}

func lookupCommand(name string) (Command, bool) {
	cmdMu.RLock()
	defer cmdMu.RUnlock()
	cmd, ok := commands[name]
	return cmd, ok
}

func isHelpToken(arg string) bool {
	return arg == "-h" || arg == "--help" || arg == "-help"
}

func hasHelpFlag(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if isHelpToken(a) {
			return true
		}
	}
	return false
}

func printRootUsage(w io.Writer) {
	cmdMu.RLock()
	names := make([]string, 0, len(commands))
	snapshot := make(map[string]Command, len(commands))
	for k, v := range commands {
		names = append(names, k)
		snapshot[k] = v
	}
	cmdMu.RUnlock()
	sort.Strings(names)

	fmt.Fprintln(w, "drawctl - pure-Go systems & infrastructure architecture diagram toolkit")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  drawctl [--config <path>] [--version] <command> [args...]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Commands:")
	for _, name := range names {
		cmd := snapshot[name]
		fmt.Fprintf(w, "  %-10s %s\n", cmd.Name, cmd.Summary)
	}
}

func printCommandHelp(w io.Writer, cmd Command) {
	if cmd.Usage != "" {
		fmt.Fprintf(w, "Usage: %s\n", cmd.Usage)
	} else {
		fmt.Fprintf(w, "Usage: drawctl %s\n", cmd.Name)
	}
	if cmd.Summary != "" {
		fmt.Fprintf(w, "\n%s\n", cmd.Summary)
	}
}
