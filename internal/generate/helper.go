package generate

import "strings"

const HelperFileName = "klepkg-build.sh"

func RenderHelper(buildDir, outDir, distDir string) []byte {
	header := "#!/bin/sh\nset -eu\n\nconfigured_build_dir=" + shellQuote(buildDir) +
		"\nconfigured_out_dir=" + shellQuote(outDir) +
		"\nconfigured_dist_dir=" + shellQuote(distDir) + "\n"
	return []byte(header + strings.TrimPrefix(helperScript, "#!/bin/sh\nset -eu\n"))
}

const helperScript = `#!/bin/sh
set -eu

work=''
out=''
dist=''
tmp=''
done=''
art_count=0
dep_count=0
context_count=0
arg_count=0
secret_count=0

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
	if [ -n "${dist:-}" ]; then
		rm -rf "${dist}.tmp"
		if [ -e "${dist}.old" ]; then
			if [ ! -e "$dist" ]; then
				mv "${dist}.old" "$dist" || true
			else
				rm -rf "${dist}.old"
			fi
		fi
	fi
	if [ -n "${image_tag:-}" ]; then
		podman image rm "$image_tag" >/dev/null 2>&1 || true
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

select_environment() {
	[ "$#" -ge 1 ] || die "select-environment requires an explicit environment argument"
	requested=$1
	shift
	[ "$#" -gt 0 ] || die "select-environment requires at least one environment"
	if [ -n "$requested" ]; then
		for spec in "$@"; do
			env_name=${spec%%=*}
			if [ "$env_name" = "$requested" ]; then
				printf '%s\n' "$requested"
				return 0
			fi
		done
		die "build environment $requested is not allowed for this package/target"
	fi
	uname_s=$(uname -s)
	case "$uname_s" in
		Linux) host_os=linux ;;
		Darwin) host_os=darwin ;;
		*) die "unsupported host operating system: $uname_s" ;;
	esac
	uname_m=$(uname -m)
	case "$uname_m" in
		x86_64|amd64) host_arch=amd64 ;;
		aarch64|arm64) host_arch=arm64 ;;
		*) die "unsupported host architecture: $uname_m" ;;
	esac
	host_platform="$host_os/$host_arch"
	match=''
	match_count=0
	for spec in "$@"; do
		env_name=${spec%%=*}
		env_platform=${spec#*=}
		if [ "$env_platform" = "$host_platform" ]; then
			match=$env_name
			match_count=$((match_count + 1))
		fi
	done
	if [ "$match_count" -eq 0 ]; then
		die "no allowed build environment matches host platform $host_platform; set BUILD_ENVIRONMENT explicitly"
	fi
	if [ "$match_count" -gt 1 ]; then
		die "multiple allowed build environments match host platform $host_platform; set BUILD_ENVIRONMENT explicitly"
	fi
	printf '%s\n' "$match"
}

[ "$#" -gt 0 ] || die "usage: klepkg-build.sh build ..."
command_name=$1
shift
if [ "$command_name" = "select-environment" ]; then
	select_environment "$@"
	exit 0
fi
if [ "$command_name" = "clean" ]; then
	[ "$#" -eq 0 ] || die "clean does not accept arguments"
	[ -n "$configured_build_dir" ] || die "internal error: missing configured build directory"
	[ -n "$configured_out_dir" ] || die "internal error: missing configured output directory"
	[ -n "$configured_dist_dir" ] || die "internal error: missing configured dist directory"
	rm -rf "$configured_build_dir" "$configured_out_dir" "$configured_dist_dir"
	exit 0
fi
if [ "$command_name" = "dist" ]; then
	dist=''
	while [ "$#" -gt 0 ]; do
		case "$1" in
		--dest)
			[ "$#" -ge 2 ] || die "--dest requires a value"
			[ -z "$dist" ] || die "--dest may only be specified once"
			dist=$2
			[ -n "$dist" ] || die "dist destination must not be empty"
			case "$dist" in
			.|..|/*|../*|*/../*|*/..|*\\*)
				die "invalid dist destination: $dist"
				;;
			esac
			if [ -e "${dist}.old" ]; then
				die "stale dist backup exists: ${dist}.old"
			fi
			mkdir -p "$(dirname "$dist")"
			rm -rf "${dist}.tmp"
			shift 2
			;;
		--export)
			[ "$#" -ge 3 ] || die "--export requires two values"
			[ -n "$dist" ] || die "--dest must precede --export"
			export_source=$2
			export_name=$3
			shift 3
			case "$export_name" in
			''|.|..|*/*|*\\*)
				die "invalid export filename: $export_name"
				;;
			esac
			[ -f "$export_source" ] || die "missing export artifact: $export_source"
			if [ ! -d "${dist}.tmp" ]; then
				rm -rf "${dist}.tmp"
				mkdir -p "${dist}.tmp"
			fi
			[ ! -e "${dist}.tmp/$export_name" ] || die "duplicate export filename: $export_name"
			cp "$export_source" "${dist}.tmp/$export_name"
			;;
		*)
			die "unknown dist option: $1"
			;;
		esac
	done
	[ -n "$dist" ] || die "dist requires --dest"
	if [ ! -d "${dist}.tmp" ]; then
		rm -rf "${dist}.tmp"
		mkdir -p "${dist}.tmp"
	fi
	rm -rf "${dist}.old"
	if [ -e "$dist" ]; then
		mv "$dist" "${dist}.old"
	fi
	if ! mv "${dist}.tmp" "$dist"; then
		rm -rf "$dist"
		if [ -e "${dist}.old" ]; then
			mv "${dist}.old" "$dist"
		fi
		exit 1
	fi
	rm -rf "${dist}.old"
	dist=''
	exit 0
fi
if [ "$command_name" = "oci-export" ]; then
	while [ "$#" -gt 0 ]; do
		[ "$1" = "--oci" ] || die "unknown oci-export option: $1"
		[ "$#" -ge 4 ] || die "--oci requires three values"
		archive=$2
		export_tag=$3
		final_ref=$4
		shift 4
		[ -n "$archive" ] || die "OCI archive path must not be empty"
		[ -n "$export_tag" ] || die "temporary image tag must not be empty"
		[ -n "$final_ref" ] || die "final image reference must not be empty"
		[ -f "$archive" ] || die "missing OCI archive: $archive"
		podman load -i "$archive" >/dev/null
		image_tag=$export_tag
		podman tag "$image_tag" "$final_ref"
		if [ "$final_ref" != "$export_tag" ]; then
			podman image rm "$image_tag" >/dev/null 2>&1 || true
		fi
		image_tag=''
	done
	exit 0
fi
[ "$command_name" = "build" ] || die "unsupported helper command: $command_name"

target=''
package_name=''
manifest_target=''
manifest_package=''
manifest_repository=''
manifest_source_package=''
manifest_build_environment=''
manifest_version=''
manifest_revision=''
build_platform=''
artifact_platform=''
base_image=''
base_image_archive=''
base_image_tag=''
image_tag=''
output_type=''
containerfile=''
overlay=''

while [ "$#" -gt 0 ]; do
	case "$1" in
	--work)
		[ "$#" -ge 2 ] || die "--work requires a value"
		work=$2
		tmp="$work/.tmp"
		rm -rf "$tmp"
		mkdir -p "$tmp/artifacts" "$tmp/dependencies" "$tmp/contexts" "$tmp/args" "$tmp/secrets"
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
	--manifest-build-environment)
		[ "$#" -ge 2 ] || die "--manifest-build-environment requires a value"
		manifest_build_environment=$2
		shift 2
		;;
	--manifest-version)
		[ "$#" -ge 2 ] || die "--manifest-version requires a value"
		manifest_version=$2
		shift 2
		;;
	--manifest-revision)
		[ "$#" -ge 2 ] || die "--manifest-revision requires a value"
		manifest_revision=$2
		shift 2
		;;
	--build-platform)
		[ "$#" -ge 2 ] || die "--build-platform requires a value"
		build_platform=$2
		shift 2
		;;
	--artifact-platform)
		[ "$#" -ge 2 ] || die "--artifact-platform requires a value"
		artifact_platform=$2
		shift 2
		;;
	--base-image)
		[ "$#" -ge 2 ] || die "--base-image requires a value"
		base_image=$2
		shift 2
		;;
	--base-image-archive)
		[ "$#" -ge 2 ] || die "--base-image-archive requires a value"
		base_image_archive=$2
		shift 2
		;;
	--base-image-tag)
		[ "$#" -ge 2 ] || die "--base-image-tag requires a value"
		base_image_tag=$2
		shift 2
		;;
	--image-tag)
		[ "$#" -ge 2 ] || die "--image-tag requires a value"
		image_tag=$2
		shift 2
		;;
	--output-type)
		[ "$#" -ge 2 ] || die "--output-type requires a value"
		output_type=$2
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
	--secret)
		[ "$#" -ge 4 ] || die "--secret requires three values"
		need_tmp
		secret_count=$((secret_count + 1))
		printf '%s\n' "$2" "$3" "$4" > "$tmp/secrets/$secret_count"
		shift 4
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
[ -n "$manifest_build_environment" ] || die "missing --manifest-build-environment"
[ -n "$build_platform" ] || die "missing --build-platform"
[ -n "$artifact_platform" ] || die "missing --artifact-platform"
[ -n "$output_type" ] || output_type=rootfs
case "$output_type" in
	rootfs|image) ;;
	*) die "unsupported output type: $output_type" ;;
esac
if [ -n "$base_image" ] && [ -n "$base_image_archive" ]; then
	die "specify only one of --base-image or --base-image-archive"
fi
[ -n "$base_image" ] || [ -n "$base_image_archive" ] || die "missing --base-image or --base-image-archive"
if [ -n "$base_image_archive" ] && [ -z "$base_image_tag" ]; then
	die "missing --base-image-tag"
fi
if [ "$output_type" = image ] && [ -z "$image_tag" ]; then
	die "missing --image-tag"
fi
[ -f "$containerfile" ] || die "missing Containerfile: $containerfile"
[ -d "$work" ] || die "missing work directory: $work"

secret_context="$tmp/secret-context"
if [ "$secret_count" -gt 0 ]; then
	mkdir -p "$secret_context"
	chmod 700 "$secret_context"
	i=1
	while [ "$i" -le "$secret_count" ]; do
		{
			IFS= read -r secret_name
			IFS= read -r secret_src
			IFS= read -r secret_required
		} < "$tmp/secrets/$i"
		case "$secret_name" in
		''|.*|*[!A-Za-z0-9._-]*) die "invalid secret name: $secret_name" ;;
		esac
		case "$secret_required" in
		true|false) ;;
		*) die "invalid secret required flag for $secret_name" ;;
		esac
		dest="$secret_context/$secret_name"
		if [ -f "$secret_src" ]; then
			cp "$secret_src" "$dest" || die "unable to stage secret: $secret_name"
			chmod 600 "$dest"
		elif [ "$secret_required" = true ]; then
			die "missing required secret: $secret_name"
		else
			: > "$dest"
			chmod 600 "$dest"
		fi
		i=$((i + 1))
	done
fi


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

if [ -n "$base_image_archive" ]; then
	[ -f "$base_image_archive" ] || die "missing base image artifact: $base_image_archive"
	podman load -i "$base_image_archive" >/dev/null
	base_image="$base_image_tag"
fi
set -- podman build --platform "$build_platform" --build-arg "BASE_IMAGE=$base_image"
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
if [ "$secret_count" -gt 0 ]; then
	set -- "$@" --build-context "klepkg_secrets=$secret_context"
fi
if [ "$output_type" = image ]; then
	set -- "$@" -t "$image_tag" -f "$containerfile" "$context"
else
	set -- "$@" --output "type=local,dest=$export_dir" -f "$containerfile" "$context"
fi
if [ "$output_type" = image ] && [ "$secret_count" -gt 0 ]; then
	printf 'warning: image package %s target %s build environment %s uses build secrets; klepkg cannot verify that the published OCI archive does not contain secret material\n' \
		"$manifest_package" "$manifest_target" "$manifest_build_environment" >&2
fi
"$@"
if [ "$output_type" = image ]; then
	podman save --quiet --format oci-archive -o "$tmp/image.tar" "$image_tag"
fi

if [ "$output_type" = image ] && [ "$art_count" -ne 1 ]; then
	die "image output type requires exactly one artifact"
fi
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
	if [ "$artifact_mode" = image ]; then
		[ "$output_type" = image ] || die "image artifact requires output_type image"
		src="$tmp/image.tar"
	else
		if [ "$output_type" = image ]; then
			die "image output type only accepts image artifacts"
		fi
		src="$export_dir/${artifact_path#/}"
	fi
	case "$artifact_mode" in
	image)
		[ -f "$src" ] || die "missing declared image output: $artifact_name"
		mkdir -p "$pubtmp/$(dirname "$artifact_rel")"
		cp "$src" "$pubtmp/$artifact_rel"
		hash=$(sha256sum "$pubtmp/$artifact_rel")
		hash=${hash%% *}
		;;
	raw)
		[ -e "$src" ] || die "missing declared output: $artifact_name"
		[ -f "$src" ] || die "declared output is not a file: $artifact_name"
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
	printf '  "version": "%s",\n' "$manifest_version"
	printf '  "revision": "%s",\n' "$manifest_revision"
	printf '  "target": "%s",\n' "$manifest_target"
	printf '  "artifact_platform": "%s",\n' "$artifact_platform"
	printf '  "build_platform": "%s",\n' "$build_platform"
	printf '  "build_environment": "%s",\n' "$manifest_build_environment"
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
