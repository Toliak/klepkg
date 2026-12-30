package cli

import (
	"fmt"
	"strings"
)

const zshRuntime = `_klepkg_values() {
  local kind=$1
  local -a candidates
  local root helper cmd invocation
  invocation=$_klepkg_invocation
  cmd=${invocation:t}
  if [[ $cmd == klepkgw ]]; then
    local wrapper=$invocation
    if [[ $wrapper != */* ]]; then
      wrapper=$(whence -p -- "$wrapper" 2>/dev/null) || return 0
    fi
    local bundle_dir=${wrapper:a:h}
    helper=$bundle_dir/.klepkg/tool/klepkg
    [[ -x $helper ]] || return 0
    root=${opt_args[--root]-}
    if [[ -n $root ]]; then
      root=${(Q)root}
      if [[ $root == '~' ]]; then
        root=$HOME
      elif [[ $root == '~/'* ]]; then
        root=$HOME/${root#'~/'}
      fi
      [[ $root == /* ]] || root=$bundle_dir/$root
    else
      root=$bundle_dir
    fi
  else
    helper=$invocation
    if [[ $helper != */* ]]; then
      helper=$(whence -p -- "$helper" 2>/dev/null) || return 0
    fi
    root=${opt_args[--root]-}
    if [[ -n $root ]]; then
      root=${(Q)root}
      if [[ $root == '~' ]]; then
        root=$HOME
      elif [[ $root == '~/'* ]]; then
        root=$HOME/${root#'~/'}
      fi
    else
      root=.
    fi
  fi
  local output
  output=$("$helper" __complete --root "$root" "$kind" 2>/dev/null) || return 0
  [[ -n $output ]] || return 0
  candidates=("${(@f)output}")
  local label
  case $kind in
    package) label='local package' ;;
    target) label='artifact target' ;;
    environment) label='build environment' ;;
    *) label=$kind ;;
  esac
  _wanted "klepkg-$kind" expl "$label" compadd -a candidates
}
_klepkg_base() {
  local invocation=$_klepkg_invocation cmd
  cmd=${invocation:t}
  if [[ $cmd == klepkgw ]]; then
    local wrapper=$invocation
    if [[ $wrapper != */* ]]; then
      wrapper=$(whence -p -- "$wrapper" 2>/dev/null) || return 1
    fi
    print -r -- "${wrapper:a:h}"
    return 0
  fi
  print -r -- .
}
_klepkg_directory() {
  local base
  base=$(_klepkg_base) || return 1
  _files -W "$base" -/
}
_klepkg_file() {
  local base
  base=$(_klepkg_base) || return 1
  _files -W "$base"
}
_klepkg_package() { _klepkg_values package }
_klepkg_target() { _klepkg_values target }
_klepkg_environment() { _klepkg_values environment }
_klepkg_none() { return 1 }
`

func zshCompletionScript(specs []commandSpec) string {
	var b strings.Builder
	b.WriteString("#compdef klepkg klepkgw\n\n")
	b.WriteString(zshRuntime)
	b.WriteString("\nlocal -a _klepkg_commands\n_klepkg_commands=(\n")
	for _, spec := range specs {
		fmt.Fprintf(&b, "  %s\n", zshDescribeEntry(spec.Name, spec.Summary))
	}
	fmt.Fprintf(&b, "  %s\n", zshDescribeEntry("help", "Show help"))
	fmt.Fprintf(&b, "  %s\n", zshDescribeEntry("version", "Print version"))
	b.WriteString(")\n\n")
	b.WriteString("local _klepkg_invocation=${words[1]}\n")
	fmt.Fprintf(&b, "_arguments -C \\\n  '(-h --help)-h[Show help]' \\\n  '(-h --help)--help[Show help]' \\\n  '--version[Print version]' \\\n  %s \\\n  '1:command:->command' \\\n  '*::argument:->args'\n", zshFlagSpec(logLevelFlag()))
	b.WriteString(`case $state in
  command)
    _describe -t commands 'command' _klepkg_commands
    ;;
  args)
    case $words[1] in
`)
	for _, spec := range specs {
		fmt.Fprintf(&b, "      %s)\n", spec.Name)
		optionSpecs := zshCommandSpecs(spec)
		if len(optionSpecs) == 0 {
			b.WriteString("        ;;\n")
			continue
		}
		b.WriteString("        _arguments \\\n")
		for i, option := range optionSpecs {
			if i < len(optionSpecs)-1 {
				fmt.Fprintf(&b, "          %s \\\n", option)
			} else {
				fmt.Fprintf(&b, "          %s\n", option)
			}
		}
		b.WriteString("        ;;\n")
	}
	b.WriteString(`      *)
        ;;
    esac
    ;;
esac
`)
	return b.String()
}

func zshCommandSpecs(spec commandSpec) []string {
	specs := make([]string, 0, len(spec.Flags)+len(spec.Args))
	for _, flag := range spec.Flags {
		specs = append(specs, zshFlagSpec(flag))
	}
	for i, arg := range spec.Args {
		if len(arg.Values) == 0 {
			specs = append(specs, zshQuote(fmt.Sprintf("%d:%s:", i+1, arg.Name)))
			continue
		}
		specs = append(specs, zshQuote(fmt.Sprintf("%d:%s:(%s)", i+1, arg.Name, strings.Join(arg.Values, " "))))
	}
	return specs
}

func zshFlagSpec(flag flagSpec) string {
	name := "--" + flag.Name
	if flag.Repeatable {
		name = "*" + name
	}
	description := zshEscapeDescription(flag.Usage)
	if flag.Kind == flagBool {
		return zshQuote(fmt.Sprintf("%s[%s]", name, description))
	}
	action := zshValueAction(flag)
	return zshQuote(fmt.Sprintf("%s=[%s]:%s:%s", name, description, zshValueName(flag.Value), action))
}

func zshValueAction(flag flagSpec) string {
	if flag.Kind == flagInt {
		return "_numbers"
	}
	switch flag.Value {
	case valueDirectory:
		return "_klepkg_directory"
	case valueFile:
		return "_klepkg_file"
	case valuePackage:
		return "_klepkg_package"
	case valueTarget:
		return "_klepkg_target"
	case valueEnvironment:
		return "_klepkg_environment"
	case valueLogLevel:
		return "(error warn info debug)"
	default:
		return "_klepkg_none"
	}
}

func zshValueName(value valueKind) string {
	switch value {
	case valueDirectory:
		return "directory"
	case valueFile:
		return "file"
	case valuePackage:
		return "package"
	case valueTarget:
		return "target"
	case valueEnvironment:
		return "environment"
	case valueLogLevel:
		return "level"
	default:
		return "value"
	}
}

func zshDescribeEntry(name, summary string) string {
	summary = strings.NewReplacer(`\`, `\\`, `:`, `\:`).Replace(summary)
	return zshQuote(name + ":" + summary)
}

func zshEscapeDescription(description string) string {
	return strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`, `:`, `\:`).Replace(description)
}

func zshQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
