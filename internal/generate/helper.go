package generate

const HelperFileName = "klepkg-build.sh"

func RenderHelper() []byte {
	return []byte(helperScript)
}

const helperScript = `#!/bin/sh
set -eu

work=''
out=''
tmp=''
done=''
art_count=0
dep_count=0
context_count=0
arg_count=0

cleanup() {
	if [ -n "${tmp:-}" ]; then
		rm -rf "$tmp"
	fi
	if [ -n "${out:-}" ]; then
		rm -rf "${out}.tmp"
		if [ -e "${out}.old" ]; then
			if [ ! -e "$out" ]; then
				mv "${out}.old" "$out" || true
			else
				rm -rf "${out}.old"
			fi
		fi
	fi
	if [ "${done:-}" != 1 ] && [ -n "${work:-}" ]; then
		rm -f "$work/.stamp" "$work/.stamp.tmp"
	fi
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

die() {
	printf '%s\n' "$*" >&2
	exit 1
}

need_tmp() {
	[ -n "$tmp" ] || die "internal error: build option before --work"
}

[ "$#" -gt 0 ] || die "usage: klepkg-build.sh build ..."
command_name=$1
shift
[ "$command_name" = "build" ] || die "unsupported helper command: $command_name"

target=''
package_name=''
manifest_target=''
manifest_package=''
manifest_repository=''
manifest_source_package=''
platform=''
base_image=''
containerfile=''
overlay=''

while [ "$#" -gt 0 ]; do
	case "$1" in
	--work)
		[ "$#" -ge 2 ] || die "--work requires a value"
		work=$2
		tmp="$work/.tmp"
		rm -rf "$tmp"
		mkdir -p "$tmp/artifacts" "$tmp/dependencies" "$tmp/contexts" "$tmp/args"
		shift 2
		;;
	--out)
		[ "$#" -ge 2 ] || die "--out requires a value"
		out=$2
		shift 2
		;;
	--manifest-target)
		[ "$#" -ge 2 ] || die "--manifest-target requires a value"
		manifest_target=$2
		shift 2
		;;
	--manifest-package)
		[ "$#" -ge 2 ] || die "--manifest-package requires a value"
		manifest_package=$2
		shift 2
		;;
	--manifest-repository)
		[ "$#" -ge 2 ] || die "--manifest-repository requires a value"
		manifest_repository=$2
		shift 2
		;;
	--manifest-source-package)
		[ "$#" -ge 2 ] || die "--manifest-source-package requires a value"
		manifest_source_package=$2
		shift 2
		;;
	--platform)
		[ "$#" -ge 2 ] || die "--platform requires a value"
		platform=$2
		shift 2
		;;
	--base-image)
		[ "$#" -ge 2 ] || die "--base-image requires a value"
		base_image=$2
		shift 2
		;;
	--containerfile)
		[ "$#" -ge 2 ] || die "--containerfile requires a value"
		containerfile=$2
		shift 2
		;;
	--overlay)
		[ "$#" -ge 2 ] || die "--overlay requires a value"
		overlay=$2
		shift 2
		;;
	--arg)
		[ "$#" -ge 2 ] || die "--arg requires a value"
		need_tmp
		arg_count=$((arg_count + 1))
		printf '%s\n' "$2" > "$tmp/args/$arg_count"
		shift 2
		;;
	--artifact)
		[ "$#" -ge 6 ] || die "--artifact requires five values"
		need_tmp
		art_count=$((art_count + 1))
		printf '%s\n' "$2" "$3" "$4" "$5" "$6" > "$tmp/artifacts/$art_count"
		shift 6
		;;
	--context)
		[ "$#" -ge 3 ] || die "--context requires two values"
		need_tmp
		context_count=$((context_count + 1))
		printf '%s\n' "$2" "$3" > "$tmp/contexts/$context_count"
		shift 3
		;;
	--dependency)
		[ "$#" -ge 5 ] || die "--dependency requires four values"
		need_tmp
		dep_count=$((dep_count + 1))
		printf '%s\n' "$2" "$3" "$4" "$5" > "$tmp/dependencies/$dep_count"
		shift 5
		;;
	*)
		die "unknown helper option: $1"
		;;
	esac
done

[ -n "$work" ] || die "missing --work"
[ -n "$out" ] || die "missing --out"
[ -n "$manifest_target" ] || die "missing --manifest-target"
[ -n "$manifest_package" ] || die "missing --manifest-package"
[ -n "$manifest_repository" ] || die "missing --manifest-repository"
[ -n "$manifest_source_package" ] || die "missing --manifest-source-package"
[ -n "$platform" ] || die "missing --platform"
[ -n "$base_image" ] || die "missing --base-image"
[ -n "$containerfile" ] || die "missing --containerfile"
[ -f "$containerfile" ] || die "missing Containerfile: $containerfile"
[ -d "$work" ] || die "missing work directory: $work"

export_dir="$tmp/export"
pubtmp="${out}.tmp"
pubold="${out}.old"

i=1
while [ "$i" -le "$dep_count" ]; do
	{
		IFS= read -r dep_name
		IFS= read -r dep_mode
		IFS= read -r dep_source
		IFS= read -r dep_prefix
	} < "$tmp/dependencies/$i"
	[ -f "$dep_source" ] || die "missing dependency artifact: $dep_name"
	i=$((i + 1))
done

i=1
while [ "$i" -le "$context_count" ]; do
	{
		IFS= read -r context_alias
		IFS= read -r context_dir
	} < "$tmp/contexts/$i"
	[ -d "$context_dir" ] || die "missing dependency context: $context_alias"
	i=$((i + 1))
done

rm -f "$work/.stamp" "$work/.stamp.tmp"
rm -rf "$export_dir" "$pubtmp" "$pubold"
mkdir -p "$export_dir" "$pubtmp" "$(dirname "$out")"

context=''
if [ -n "$overlay" ] && [ -d "$overlay" ]; then
	context=$overlay
else
	context="$tmp/context"
	mkdir -p "$context"
fi

set -- podman build --platform "$platform" --build-arg "BASE_IMAGE=$base_image"
i=1
while [ "$i" -le "$arg_count" ]; do
	IFS= read -r arg_value < "$tmp/args/$i"
	set -- "$@" --build-arg "$arg_value"
	i=$((i + 1))
done
i=1
while [ "$i" -le "$context_count" ]; do
	{
		IFS= read -r context_alias
		IFS= read -r context_dir
	} < "$tmp/contexts/$i"
	set -- "$@" --build-context "$context_alias=$context_dir"
	i=$((i + 1))
done
set -- "$@" --output "type=local,dest=$export_dir" -f "$containerfile" "$context"
"$@"

artifacts_json=''
artifacts_sep=''
i=1
while [ "$i" -le "$art_count" ]; do
	{
		IFS= read -r artifact_name
		IFS= read -r artifact_mode
		IFS= read -r artifact_path
		IFS= read -r artifact_rel
		IFS= read -r artifact_prefix
	} < "$tmp/artifacts/$i"
	src="$export_dir/${artifact_path#/}"
	case "$artifact_mode" in
	archive)
		[ -e "$src" ] || die "missing declared archive output: $artifact_name"
		tarball="$tmp/$artifact_name.tar"
		if [ -d "$src" ]; then
			tar --sort=name --mtime=@0 --owner=0 --group=0 --numeric-owner -C "$src" -cf "$tarball" .
		else
			tar --sort=name --mtime=@0 --owner=0 --group=0 --numeric-owner -C "$(dirname "$src")" -cf "$tarball" "$(basename "$src")"
		fi
		mkdir -p "$pubtmp/$(dirname "$artifact_rel")"
		zstd -q -19 -f -o "$pubtmp/$artifact_rel" "$tarball"
		hash=$(sha256sum "$pubtmp/$artifact_rel")
		hash=${hash%% *}
		;;
	raw)
		[ -f "$src" ] || die "missing declared raw output: $artifact_name"
		mkdir -p "$pubtmp/$(dirname "$artifact_rel")"
		cp "$src" "$pubtmp/$artifact_rel"
		hash=$(sha256sum "$pubtmp/$artifact_rel")
		hash=${hash%% *}
		;;
	*)
		die "unsupported artifact mode: $artifact_mode"
		;;
	esac
	artifacts_json="${artifacts_json}${artifacts_sep}${artifact_prefix}${hash}\"}"
	artifacts_sep=','
	i=$((i + 1))
done

dependencies_json=''
dependencies_sep=''
i=1
while [ "$i" -le "$dep_count" ]; do
	{
		IFS= read -r dep_name
		IFS= read -r dep_mode
		IFS= read -r dep_source
		IFS= read -r dep_prefix
	} < "$tmp/dependencies/$i"
	dep_hash=$(sha256sum "$dep_source")
	dep_hash=${dep_hash%% *}
	dependencies_json="${dependencies_json}${dependencies_sep}${dep_prefix}${dep_hash}\"}"
	dependencies_sep=','
	i=$((i + 1))
done

{
	printf '{\n'
	printf '  "schema": 1,\n'
	printf '  "package": "%s",\n' "$manifest_package"
	printf '  "target": "%s",\n' "$manifest_target"
	printf '  "repository": "%s",\n' "$manifest_repository"
	printf '  "source_package": "%s",\n' "$manifest_source_package"
	printf '  "artifacts": [%s],\n' "$artifacts_json"
	printf '  "dependencies": [%s]\n' "$dependencies_json"
	printf '}\n'
} > "$pubtmp/manifest.json"

rm -rf "$pubold"
if [ -e "$out" ]; then
	mv "$out" "$pubold"
fi
if ! mv "$pubtmp" "$out"; then
	rm -rf "$out"
	if [ -e "$pubold" ]; then
		mv "$pubold" "$out"
	fi
	exit 1
fi
rm -rf "$pubold"
printf 'ok\n' > "$work/.stamp.tmp"
mv -f "$work/.stamp.tmp" "$work/.stamp"
done=1
`
