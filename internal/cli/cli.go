package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/toliak/klepkg/internal/build"
	"github.com/toliak/klepkg/internal/configure"
	"github.com/toliak/klepkg/internal/initpkg"
	"github.com/toliak/klepkg/internal/resolve"
	"github.com/toliak/klepkg/internal/schema"
)

const (
	ExitOK    = 0
	ExitError = 1
	ExitUsage = 2
)

type Runner struct {
	Context context.Context
	Stdout  io.Writer
	Stderr  io.Writer
	Stdin   io.Reader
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
	case "build":
		return r.runBuild(args[1:])
	case "dist":
		return r.runDist(args[1:])
	case "clean":
		return r.runClean(args[1:])
	case "plan":
		return r.runPlan(args[1:])
	case "schema":
		return r.runSchema(args[1:])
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
  plan        Show the resolved build plan without executing it
  build       Build selected packages
  dist        Build and export artifacts into the flat distribution directory
  clean       Remove build, output, distribution, and legacy generated files
  schema [bundle|info|arg|bundle-config]  Print an embedded JSON Schema to stdout`)
}

func (r Runner) runSchema(args []string) int {
	fs := flag.NewFlagSet("schema", flag.ContinueOnError)
	fs.SetOutput(r.Stderr)
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	document := "bundle"
	if fs.NArg() > 1 {
		fmt.Fprintf(r.Stderr, "klepkg schema: unexpected argument %q\n", fs.Arg(1))
		return ExitUsage
	}
	if fs.NArg() == 1 {
		document = fs.Arg(0)
	}
	var data []byte
	switch document {
	case "bundle":
		data = schema.BundleSchemaJSON()
	case "info":
		data = schema.InfoSchemaJSON()
	case "arg":
		data = schema.ArgSchemaJSON()
	case "bundle-config":
		data = schema.BundleConfigSchemaJSON()
	default:
		fmt.Fprintf(r.Stderr, "klepkg schema: unknown schema %q (want bundle, info, arg, or bundle-config)\n", document)
		return ExitUsage
	}
	if _, err := r.Stdout.Write(data); err != nil {
		return r.fail(err)
	}
	return ExitOK
}

func (r Runner) runInit(args []string) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(r.Stderr)
	root := fs.String("root", ".", "bundle root")
	update := fs.Bool("update", false, "refresh locked repository revisions")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if err := initpkg.Run(*root, *update, r.Stdin, r.Stdout); err != nil {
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
	r.printWarnings(plan.Warnings)
	fmt.Fprintf(r.Stdout, "ok: %d build node(s), default target %s\n", len(plan.Nodes), plan.DefaultTarget)
	return ExitOK
}

func (r Runner) buildContext() context.Context {
	if r.Context == nil {
		return context.Background()
	}
	return r.Context
}

func (r Runner) executor() build.Executor {
	return build.Executor{
		Context: r.buildContext(),
		Stdout:  r.Stdout,
		Stderr:  r.Stderr,
	}
}

type selectionFlags struct {
	root   *string
	pkg    *string
	target *string
	env    *string
	jobs   *int
}

func addSelectionFlags(fs *flag.FlagSet, withPackage bool) selectionFlags {
	flags := selectionFlags{
		root:   fs.String("root", ".", "bundle root"),
		target: fs.String("target", "", "artifact target (default bundle default_target; all for every target)"),
		env:    fs.String("build-environment", "", "explicit build environment"),
		jobs:   fs.Int("jobs", 0, "maximum parallel builds (default available CPUs)"),
	}
	if withPackage {
		flags.pkg = fs.String("package", "", "local package name (default all packages)")
	}
	return flags
}

func (f selectionFlags) options() build.Options {
	opts := build.Options{
		Target:           *f.target,
		BuildEnvironment: *f.env,
		Jobs:             *f.jobs,
	}
	if f.pkg != nil {
		opts.Package = *f.pkg
	}
	return opts
}

func (r Runner) runPlan(args []string) int {
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	fs.SetOutput(r.Stderr)
	flags := addSelectionFlags(fs, true)
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	plan, err := resolve.LoadPlan(*flags.root)
	if err != nil {
		return r.fail(err)
	}
	r.printWarnings(plan.Warnings)
	if err := r.executor().Plan(plan, flags.options()); err != nil {
		return r.fail(err)
	}
	return ExitOK
}

func (r Runner) runBuild(args []string) int {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	fs.SetOutput(r.Stderr)
	flags := addSelectionFlags(fs, true)
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	plan, err := resolve.LoadPlan(*flags.root)
	if err != nil {
		return r.fail(err)
	}
	r.printWarnings(plan.Warnings)
	if err := r.executor().Build(plan, flags.options()); err != nil {
		return r.fail(err)
	}
	return ExitOK
}

func (r Runner) runDist(args []string) int {
	fs := flag.NewFlagSet("dist", flag.ContinueOnError)
	fs.SetOutput(r.Stderr)
	flags := addSelectionFlags(fs, false)
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	plan, err := resolve.LoadPlan(*flags.root)
	if err != nil {
		return r.fail(err)
	}
	r.printWarnings(plan.Warnings)
	if err := r.executor().Dist(plan, flags.options()); err != nil {
		return r.fail(err)
	}
	return ExitOK
}

func (r Runner) runClean(args []string) int {
	fs := flag.NewFlagSet("clean", flag.ContinueOnError)
	fs.SetOutput(r.Stderr)
	root := fs.String("root", ".", "bundle root")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if err := build.Clean(*root); err != nil {
		return r.fail(err)
	}
	return ExitOK
}

func (r Runner) printWarnings(warnings []string) {
	for _, warning := range warnings {
		fmt.Fprintf(r.Stderr, "warning: %s\n", warning)
	}
}

func (r Runner) fail(err error) int {
	fmt.Fprintf(r.Stderr, "klepkg: %v\n", err)
	return ExitError
}
