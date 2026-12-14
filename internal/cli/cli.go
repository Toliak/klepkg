package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/toliak/klepkg/internal/configure"
	"github.com/toliak/klepkg/internal/generate"
	"github.com/toliak/klepkg/internal/initpkg"
	"github.com/toliak/klepkg/internal/loader"
	"github.com/toliak/klepkg/internal/resolve"
)

const (
	ExitOK    = 0
	ExitError = 1
	ExitUsage = 2
)

type Runner struct {
	Stdout io.Writer
	Stderr io.Writer
	Stdin  io.Reader
	// Version is set by the main package through -ldflags.
	Version string
}

func (r Runner) Run(args []string) int {
	if r.Stdout == nil {
		r.Stdout = os.Stdout
	}
	if r.Stderr == nil {
		r.Stderr = os.Stderr
	}
	if r.Stdin == nil {
		r.Stdin = os.Stdin
	}
	if len(args) == 0 {
		r.usage()
		return ExitUsage
	}

	switch args[0] {
	case "init":
		return r.runInit(args[1:])
	case "configure":
		return r.runConfigure(args[1:])
	case "check":
		return r.runCheck(args[1:])
	case "generate":
		return r.runGenerate(args[1:])
	case "--version", "version":
		fmt.Fprintln(r.Stdout, r.Version)
		return ExitOK
	case "--help", "-h", "help":
		r.usage()
		return ExitOK
	default:
		fmt.Fprintf(r.Stderr, "klepkg: unknown command %q\n", args[0])
		r.usage()
		return ExitUsage
	}
}

func (r Runner) usage() {
	fmt.Fprintln(r.Stdout, `Usage: klepkg <command> [options]

Commands:
  init        Materialize repositories and write the lock
  configure   Collect environment values
  check       Validate the bundle without writing
  generate    Validate and write generated/Makefile`)
}

func (r Runner) runInit(args []string) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(r.Stderr)
	root := fs.String("root", ".", "bundle root")
	update := fs.Bool("update", false, "refresh locked repository revisions")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if err := r.ensureConfigured(*root); err != nil {
		return r.fail(err)
	}
	if err := initpkg.Run(*root, *update, r.Stdout); err != nil {
		return r.fail(err)
	}
	return ExitOK
}

func (r Runner) runConfigure(args []string) int {
	fs := flag.NewFlagSet("configure", flag.ContinueOnError)
	fs.SetOutput(r.Stderr)
	root := fs.String("root", ".", "bundle root")
	defaults := fs.Bool("defaults", false, "use defaults without prompting")
	answers := fs.String("answers", "", "YAML answers file")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if err := configure.Run(configure.Options{
		Root:      *root,
		Defaults:  *defaults,
		Answers:   *answers,
		Input:     r.Stdin,
		Output:    r.Stdout,
		ErrOutput: r.Stderr,
	}); err != nil {
		return r.fail(err)
	}
	return ExitOK
}

func (r Runner) runCheck(args []string) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(r.Stderr)
	root := fs.String("root", ".", "bundle root")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	plan, err := resolve.LoadPlan(*root)
	if err != nil {
		return r.fail(err)
	}
	fmt.Fprintf(r.Stdout, "ok: %d build node(s), default target %s\n", len(plan.Nodes), plan.DefaultTarget)
	return ExitOK
}

func (r Runner) runGenerate(args []string) int {
	fs := flag.NewFlagSet("generate", flag.ContinueOnError)
	fs.SetOutput(r.Stderr)
	root := fs.String("root", ".", "bundle root")
	output := fs.String("output", "", "output path (default generated/Makefile)")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	plan, err := resolve.LoadPlan(*root)
	if err != nil {
		return r.fail(err)
	}
	path := *output
	if path == "" {
		path = filepath.Join(*root, "generated", "Makefile")
	}
	if err := generate.Generate(plan, path); err != nil {
		return r.fail(err)
	}
	fmt.Fprintf(r.Stdout, "generated %s\n", path)
	return ExitOK
}

func (r Runner) ensureConfigured(root string) error {
	if _, err := os.Stat(filepath.Join(root, loader.BundleStateDir, loader.ConfigValuesFileName)); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return configure.Run(configure.Options{
		Root:      root,
		Defaults:  true,
		Input:     r.Stdin,
		Output:    r.Stdout,
		ErrOutput: r.Stderr,
	})
}

func (r Runner) fail(err error) int {
	fmt.Fprintf(r.Stderr, "klepkg: %v\n", err)
	return ExitError
}
