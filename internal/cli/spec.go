package cli

import (
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/toliak/klepkg/internal/build"
	"github.com/toliak/klepkg/internal/diag"
)

type flagKind int

const (
	flagString flagKind = iota
	flagBool
	flagInt
	flagStrings
	flagLevel
)

type valueKind int

const (
	valueNone valueKind = iota
	valueDirectory
	valueFile
	valuePackage
	valueTarget
	valueEnvironment
	valueLogLevel
)

type flagSpec struct {
	Name       string
	Kind       flagKind
	Default    any
	Usage      string
	Value      valueKind
	Repeatable bool
}

type argumentSpec struct {
	Name   string
	Values []string
}

type commandSpec struct {
	Name     string
	Synopsis string
	Summary  string
	Flags    []flagSpec
	Args     []argumentSpec
	Run      func(Runner, []string) int
}

func logLevelFlag() flagSpec {
	return flagSpec{
		Name:    "log-level",
		Kind:    flagLevel,
		Default: diag.LevelInfo,
		Usage:   "diagnostic log level: error, warn, info, or debug",
		Value:   valueLogLevel,
	}
}

func rootFlag() flagSpec {
	return flagSpec{
		Name:    "root",
		Kind:    flagString,
		Default: ".",
		Usage:   "bundle root",
		Value:   valueDirectory,
	}
}

func selectionFlags(withPackage bool) []flagSpec {
	flags := []flagSpec{rootFlag()}
	if withPackage {
		flags = append(flags, flagSpec{
			Name:    "package",
			Kind:    flagString,
			Default: "",
			Usage:   "local package name (default all packages)",
			Value:   valuePackage,
		})
	}
	flags = append(flags,
		flagSpec{
			Name:    "target",
			Kind:    flagString,
			Default: "",
			Usage:   "artifact target (default bundle default_target; all for every target)",
			Value:   valueTarget,
		},
		flagSpec{
			Name:    "build-environment",
			Kind:    flagString,
			Default: "",
			Usage:   "explicit build environment",
			Value:   valueEnvironment,
		},
		flagSpec{
			Name:       "accept-stale-cache",
			Kind:       flagStrings,
			Usage:      "reuse existing cached result for PACKAGE even if its build key changed (repeatable)",
			Value:      valuePackage,
			Repeatable: true,
		},
		flagSpec{
			Name:    "jobs",
			Kind:    flagInt,
			Default: 0,
			Usage:   "maximum parallel builds (default available CPUs)",
		},
	)
	return flags
}

func planFlags() []flagSpec {
	return append(selectionFlags(true), flagSpec{
		Name:    "graph",
		Kind:    flagString,
		Default: "",
		Usage:   "write the selected plan as an SVG graph to FILE",
		Value:   valueFile,
	})
}

func commandSpecs() []commandSpec {
	specs := []commandSpec{
		{
			Name:     "init",
			Synopsis: "init",
			Summary:  "Materialize repositories and write the lock",
			Flags: []flagSpec{
				rootFlag(),
				{
					Name:    "update",
					Kind:    flagBool,
					Default: false,
					Usage:   "refresh locked repository revisions",
				},
			},
			Run: Runner.runInit,
		},
		{
			Name:     "configure",
			Synopsis: "configure",
			Summary:  "Collect environment values",
			Flags: []flagSpec{
				rootFlag(),
				{
					Name:    "defaults",
					Kind:    flagBool,
					Default: false,
					Usage:   "use defaults without prompting",
				},
				{
					Name:    "answers",
					Kind:    flagString,
					Default: "",
					Usage:   "YAML answers file",
					Value:   valueFile,
				},
			},
			Run: Runner.runConfigure,
		},
		{
			Name:     "check",
			Synopsis: "check",
			Summary:  "Validate the bundle without writing",
			Flags:    []flagSpec{rootFlag()},
			Run:      Runner.runCheck,
		},
		{
			Name:     "plan",
			Synopsis: "plan",
			Summary:  "Show the resolved build plan without executing it",
			Flags:    planFlags(),
			Run:      Runner.runPlan,
		},
		{
			Name:     "build",
			Synopsis: "build",
			Summary:  "Build selected packages and publish structured artifacts",
			Flags:    selectionFlags(true),
			Run:      Runner.runBuild,
		},
		{
			Name:     "dist",
			Synopsis: "dist",
			Summary:  "Build, export flat artifacts, and load/tag OCI images",
			Flags:    selectionFlags(false),
			Run:      Runner.runDist,
		},
		{
			Name:     "clean",
			Synopsis: "clean",
			Summary:  "Remove build, output, distribution, and legacy generated files",
			Flags:    []flagSpec{rootFlag()},
			Run:      Runner.runClean,
		},
		{
			Name:     "completion",
			Synopsis: "completion zsh",
			Summary:  "Print zsh completion code",
			Args: []argumentSpec{
				{Name: "shell", Values: []string{"zsh"}},
			},
			Run: Runner.runCompletion,
		},
		{
			Name:     "schema",
			Synopsis: "schema [bundle|info|arg|bundle-config]",
			Summary:  "Print an embedded JSON Schema to stdout",
			Args: []argumentSpec{
				{Name: "document", Values: []string{"bundle", "info", "arg", "bundle-config"}},
			},
			Run: Runner.runSchema,
		},
	}
	for i := range specs {
		specs[i].Flags = append(specs[i].Flags, logLevelFlag())
	}
	return specs
}

func lookupCommand(name string) commandSpec {
	for _, spec := range commandSpecs() {
		if spec.Name == name {
			return spec
		}
	}
	panic("unknown command spec: " + name)
}

type stringListFlag struct {
	values []string
}

func (f *stringListFlag) String() string {
	return strings.Join(f.values, ",")
}

func (f *stringListFlag) Set(value string) error {
	f.values = append(f.values, value)
	return nil
}

type flagParser struct {
	fs      *flag.FlagSet
	strings map[string]*string
	bools   map[string]*bool
	ints    map[string]*int
	lists   map[string]*stringListFlag
	levels  map[string]*levelFlag
}

func newFlagParser(command string, stderr io.Writer) *flagParser {
	spec := lookupCommand(command)
	fs := flag.NewFlagSet(spec.Name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	parser := &flagParser{
		fs:      fs,
		strings: map[string]*string{},
		bools:   map[string]*bool{},
		ints:    map[string]*int{},
		lists:   map[string]*stringListFlag{},
		levels:  map[string]*levelFlag{},
	}
	for _, f := range spec.Flags {
		switch f.Kind {
		case flagString:
			parser.strings[f.Name] = fs.String(f.Name, f.Default.(string), f.Usage)
		case flagBool:
			parser.bools[f.Name] = fs.Bool(f.Name, f.Default.(bool), f.Usage)
		case flagInt:
			parser.ints[f.Name] = fs.Int(f.Name, f.Default.(int), f.Usage)
		case flagStrings:
			list := &stringListFlag{}
			parser.lists[f.Name] = list
			fs.Var(list, f.Name, f.Usage)
		case flagLevel:
			value := &levelFlag{value: f.Default.(diag.Level)}
			parser.levels[f.Name] = value
			fs.Var(value, f.Name, f.Usage)
		default:
			panic(fmt.Sprintf("unknown flag kind for %q", f.Name))
		}
	}
	return parser
}

func (p *flagParser) parse(args []string) error {
	return p.fs.Parse(args)
}

func (p *flagParser) args() []string {
	return p.fs.Args()
}

func (p *flagParser) string(name string) string {
	return *p.strings[name]
}

func (p *flagParser) boolean(name string) bool {
	return *p.bools[name]
}

func (p *flagParser) integer(name string) int {
	return *p.ints[name]
}

func (p *flagParser) stringsList(name string) []string {
	list := p.lists[name]
	if list == nil || len(list.values) == 0 {
		return nil
	}
	return append([]string(nil), list.values...)
}

func (p *flagParser) logLevel() (diag.Level, bool) {
	value := p.levels["log-level"]
	if value == nil || !value.set {
		return diag.LevelInfo, false
	}
	return value.value, true
}

func (p *flagParser) buildOptions() build.Options {
	opts := build.Options{
		Target:           p.string("target"),
		BuildEnvironment: p.string("build-environment"),
		Jobs:             p.integer("jobs"),
		AcceptStaleCache: p.stringsList("accept-stale-cache"),
	}
	if _, ok := p.strings["package"]; ok {
		opts.Package = p.string("package")
	}
	return opts
}

type levelFlag struct {
	value diag.Level
	set   bool
}

func (f *levelFlag) String() string {
	return f.value.String()
}

func (f *levelFlag) Set(value string) error {
	level, err := diag.ParseLevel(value)
	if err != nil {
		return err
	}
	f.value = level
	f.set = true
	return nil
}
