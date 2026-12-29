package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/toliak/klepkg/internal/build"
	"github.com/toliak/klepkg/internal/complete"
	"github.com/toliak/klepkg/internal/configure"
	"github.com/toliak/klepkg/internal/initpkg"
	"github.com/toliak/klepkg/internal/resolve"
	"github.com/toliak/klepkg/internal/schema"
)

const (
	ExitOK          = 0
	ExitError       = 1
	ExitUsage       = 2
	ExitInterrupted = 130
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
	case "__complete":
		return r.runComplete(args[1:])
	case "--version", "version":
		fmt.Fprintln(r.Stdout, r.Version)
		return ExitOK
	case "--help", "-h", "help":
		r.usage()
		return ExitOK
	}
	for _, spec := range commandSpecs() {
		if args[0] == spec.Name {
			return spec.Run(r, args[1:])
		}
	}
	fmt.Fprintf(r.Stderr, "klepkg: unknown command %q\n", args[0])
	r.usage()
	return ExitUsage
}

func (r Runner) usage() {
	width := 0
	for _, spec := range commandSpecs() {
		if len(spec.Synopsis) > width {
			width = len(spec.Synopsis)
		}
	}
	fmt.Fprintln(r.Stdout, "Usage: klepkg <command> [options]\n\nCommands:")
	for _, spec := range commandSpecs() {
		fmt.Fprintf(r.Stdout, "  %-*s  %s\n", width, spec.Synopsis, spec.Summary)
	}
}

func (r Runner) runSchema(args []string) int {
	fs := newFlagParser("schema", r.Stderr)
	if err := fs.parse(args); err != nil {
		return ExitUsage
	}
	document := "bundle"
	if len(fs.args()) > 1 {
		fmt.Fprintf(r.Stderr, "klepkg schema: unexpected argument %q\n", fs.args()[1])
		return ExitUsage
	}
	if len(fs.args()) == 1 {
		document = fs.args()[0]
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
	fs := newFlagParser("init", r.Stderr)
	if err := fs.parse(args); err != nil {
		return ExitUsage
	}
	if err := initpkg.Run(fs.string("root"), fs.boolean("update"), r.Stdin, r.Stdout); err != nil {
		return r.fail(err)
	}
	return ExitOK
}

func (r Runner) runConfigure(args []string) int {
	fs := newFlagParser("configure", r.Stderr)
	if err := fs.parse(args); err != nil {
		return ExitUsage
	}
	if err := configure.Run(configure.Options{
		Context:   r.buildContext(),
		Root:      fs.string("root"),
		Defaults:  fs.boolean("defaults"),
		Answers:   fs.string("answers"),
		Input:     r.Stdin,
		Output:    r.Stdout,
		ErrOutput: r.Stderr,
	}); err != nil {
		if errors.Is(err, context.Canceled) {
			return ExitInterrupted
		}
		return r.fail(err)
	}
	return ExitOK
}

func (r Runner) runCheck(args []string) int {
	fs := newFlagParser("check", r.Stderr)
	if err := fs.parse(args); err != nil {
		return ExitUsage
	}
	plan, err := resolve.LoadPlan(fs.string("root"))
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

func (r Runner) runPlan(args []string) int {
	fs := newFlagParser("plan", r.Stderr)
	if err := fs.parse(args); err != nil {
		return ExitUsage
	}
	plan, err := resolve.LoadPlan(fs.string("root"))
	if err != nil {
		return r.fail(err)
	}
	r.printWarnings(plan.Warnings)
	opts := fs.buildOptions()
	opts.Graph = fs.string("graph")
	if err := r.executor().Plan(plan, opts); err != nil {
		return r.fail(err)
	}
	return ExitOK
}

func (r Runner) runBuild(args []string) int {
	fs := newFlagParser("build", r.Stderr)
	if err := fs.parse(args); err != nil {
		return ExitUsage
	}
	plan, err := resolve.LoadPlan(fs.string("root"))
	if err != nil {
		return r.fail(err)
	}
	r.printWarnings(plan.Warnings)
	if err := r.executor().Build(plan, fs.buildOptions()); err != nil {
		return r.fail(err)
	}
	return ExitOK
}

func (r Runner) runDist(args []string) int {
	fs := newFlagParser("dist", r.Stderr)
	if err := fs.parse(args); err != nil {
		return ExitUsage
	}
	plan, err := resolve.LoadPlan(fs.string("root"))
	if err != nil {
		return r.fail(err)
	}
	r.printWarnings(plan.Warnings)
	if err := r.executor().Dist(plan, fs.buildOptions()); err != nil {
		return r.fail(err)
	}
	return ExitOK
}

func (r Runner) runClean(args []string) int {
	fs := newFlagParser("clean", r.Stderr)
	if err := fs.parse(args); err != nil {
		return ExitUsage
	}
	if err := build.Clean(fs.string("root")); err != nil {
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

func (r Runner) runComplete(args []string) int {
	fs := flag.NewFlagSet("__complete", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	root := fs.String("root", ".", "bundle root")
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		return ExitOK
	}
	for _, value := range complete.Values(*root, fs.Arg(0)) {
		if _, err := fmt.Fprintln(r.Stdout, value); err != nil {
			return ExitError
		}
	}
	return ExitOK
}

func (r Runner) runCompletion(args []string) int {
	fs := newFlagParser("completion", r.Stderr)
	if err := fs.parse(args); err != nil {
		return ExitUsage
	}
	if len(fs.args()) != 1 {
		fmt.Fprintln(r.Stderr, "klepkg completion: expected shell (zsh)")
		return ExitUsage
	}
	if shell := fs.args()[0]; shell != "zsh" {
		fmt.Fprintf(r.Stderr, "klepkg completion: unsupported shell %q (want zsh)\n", shell)
		return ExitUsage
	}
	if _, err := io.WriteString(r.Stdout, zshCompletionScript(commandSpecs())); err != nil {
		return r.fail(err)
	}
	return ExitOK
}
