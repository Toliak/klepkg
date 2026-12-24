import hashlib
import http.server
import os
import platform
import shutil
import subprocess
import threading
from collections.abc import Iterator
from contextlib import contextmanager
from functools import partial
from pathlib import Path

import pytest

WRAPPER = Path(__file__).resolve().parents[2] / "wrapper" / "klepkgw"

FAKE_TOOL = b"""#!/bin/sh
printf 'cwd=%s\\n' "$PWD"
for arg in "$@"; do
  printf 'arg=%s\\n' "$arg"
done
"""


class QuietHandler(http.server.SimpleHTTPRequestHandler):
    def log_message(self, format: str, *args: object) -> None:
        pass


@contextmanager
def serve(directory: Path) -> Iterator[str]:
    handler = partial(QuietHandler, directory=str(directory))
    server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        yield f"http://127.0.0.1:{server.server_address[1]}"
    finally:
        server.shutdown()
        server.server_close()
        thread.join()


def host_arch() -> str:
    machine = platform.machine()
    arch = {
        "x86_64": "amd64",
        "aarch64": "arm64",
        "arm64": "arm64",
    }.get(machine)
    if arch is None:
        pytest.skip(f"unsupported test architecture: {machine}")
    return arch


def write_wrapper_config(bundle: Path, base_url: str, digest: str) -> None:
    (bundle / "klepkgw.conf").write_text(
        "KLEPKG_VERSION=${KLEPKG_VERSION:-test}\n"
        f"KLEPKG_BASE_URL=${{KLEPKG_BASE_URL:-{base_url}}}\n"
        f"KLEPKG_SHA256_AMD64=${{KLEPKG_SHA256_AMD64:-{digest}}}\n"
        f"KLEPKG_SHA256_ARM64=${{KLEPKG_SHA256_ARM64:-{digest}}}\n"
    )


def make_bundle(tmp_path: Path, base_url: str, digest: str) -> Path:
    bundle = tmp_path / "bundle"
    bundle.mkdir()
    shutil.copy2(WRAPPER, bundle / "klepkgw")
    (bundle / "klepkgw").chmod(0o755)
    write_wrapper_config(bundle, base_url, digest)
    return bundle


def run_wrapper(
    bundle: Path,
    *args: str,
    cwd: Path | None = None,
    env: dict[str, str] | None = None,
) -> subprocess.CompletedProcess[str]:
    merged = os.environ.copy()
    for key in (
        "KLEPKG_VERSION",
        "KLEPKG_BASE_URL",
        "KLEPKG_SHA256_AMD64",
        "KLEPKG_SHA256_ARM64",
        "KLEPKG_FILE",
    ):
        merged.pop(key, None)
    if env is not None:
        merged.update(env)
    return subprocess.run(
        [str(bundle / "klepkgw"), *args],
        cwd=cwd or bundle,
        env=merged,
        capture_output=True,
        text=True,
        check=False,
    )


def make_bin_dir(tmp_path: Path, names: tuple[str, ...]) -> Path:
    bin_dir = tmp_path / "bin"
    bin_dir.mkdir()
    for name in names:
        source = shutil.which(name)
        assert source is not None, f"missing host tool: {name}"
        (bin_dir / name).symlink_to(source)
    return bin_dir


def install_fake_downloader(bin_dir: Path, name: str) -> None:
    path = bin_dir / name
    path.write_text(
        f"""#!/bin/sh
printf '%s\\n' {name} >> "$DOWNLOADER_LOG"
out=
while [ "$#" -gt 0 ]; do
  case $1 in
    -o|-O) out=$2; shift 2 ;;
    -*) shift ;;
    *) shift ;;
  esac
done
cp "$FAKE_SOURCE" "$out"
"""
    )
    path.chmod(0o755)


def test_klepkg_command_lazily_downloads_and_forwards(tmp_path: Path) -> None:
    arch = host_arch()
    http_root = tmp_path / "http"
    http_root.mkdir()
    asset = http_root / f"klepkg-test-linux-{arch}"
    asset.write_bytes(FAKE_TOOL)
    digest = hashlib.sha256(FAKE_TOOL).hexdigest()

    with serve(http_root) as base_url:
        bundle = make_bundle(tmp_path, base_url, digest)
        assert not (bundle / ".klepkg" / "tool").exists()

        first = run_wrapper(bundle, "klepkg:check", "arg with space", "--flag")
        assert first.returncode == 0, first.stderr
        assert "arg=arg with space" in first.stdout
        assert "arg=--flag" in first.stdout
        assert f"cwd={bundle}" in first.stdout

        installed = bundle / ".klepkg" / "tool" / "klepkg"
        assert installed.is_file()
        assert hashlib.sha256(installed.read_bytes()).hexdigest() == digest

        asset.unlink()
        second = run_wrapper(bundle, "klepkg:check", "arg with space", "--flag")
        assert second.returncode == 0, second.stderr
        assert "Downloading" not in second.stdout
        assert "arg=arg with space" in second.stdout
        assert "arg=--flag" in second.stdout

        nested = bundle / "nested"
        nested.mkdir()
        from_subdirectory = run_wrapper(bundle, "klepkg:check", cwd=nested)
        assert from_subdirectory.returncode == 0, from_subdirectory.stderr
        assert f"cwd={bundle}" in from_subdirectory.stdout


@pytest.mark.parametrize(
    ("available", "expected"),
    [
        (("curl", "wget"), "curl"),
        (("wget",), "wget"),
    ],
)
def test_downloader_preference(
    tmp_path: Path, available: tuple[str, ...], expected: str
) -> None:
    arch = host_arch()
    asset = tmp_path / f"klepkg-test-linux-{arch}"
    asset.write_bytes(FAKE_TOOL)
    digest = hashlib.sha256(FAKE_TOOL).hexdigest()

    bin_dir = make_bin_dir(
        tmp_path,
        ("sha256sum", "uname", "mkdir", "rm", "chmod", "mv", "cp"),
    )
    for name in available:
        install_fake_downloader(bin_dir, name)

    log = tmp_path / "download.log"
    bundle = make_bundle(tmp_path, "http://127.0.0.1:1", digest)
    result = run_wrapper(
        bundle,
        "klepkg:check",
        env={
            "PATH": str(bin_dir),
            "FAKE_SOURCE": str(asset),
            "DOWNLOADER_LOG": str(log),
        },
    )

    assert result.returncode == 0, result.stderr
    assert log.read_text().splitlines() == [expected]


def test_missing_downloader_fails(tmp_path: Path) -> None:
    arch = host_arch()
    asset = tmp_path / f"klepkg-test-linux-{arch}"
    asset.write_bytes(FAKE_TOOL)
    digest = hashlib.sha256(FAKE_TOOL).hexdigest()

    bin_dir = make_bin_dir(tmp_path, ("sha256sum", "uname"))
    bundle = make_bundle(tmp_path, "http://127.0.0.1:1", digest)
    result = run_wrapper(
        bundle,
        "klepkg:check",
        env={"PATH": str(bin_dir)},
    )

    assert result.returncode != 0
    assert "curl or wget is required" in result.stderr
    assert not (bundle / ".klepkg" / "tool").exists()


def test_missing_asset_fails_without_installing(tmp_path: Path) -> None:
    http_root = tmp_path / "http"
    http_root.mkdir()

    with serve(http_root) as base_url:
        bundle = make_bundle(tmp_path, base_url, "0" * 64)
        result = run_wrapper(bundle, "klepkg:check")

    assert result.returncode != 0
    assert "failed to download" in result.stderr
    tool_dir = bundle / ".klepkg" / "tool"
    assert not (tool_dir / "klepkg").exists()
    assert not tool_dir.exists() or list(tool_dir.iterdir()) == []


def test_environment_overrides_wrapper_config(tmp_path: Path) -> None:
    arch = host_arch()
    http_root = tmp_path / "http"
    http_root.mkdir()
    asset = http_root / f"klepkg-test-linux-{arch}"
    asset.write_bytes(FAKE_TOOL)
    digest = hashlib.sha256(FAKE_TOOL).hexdigest()

    with serve(http_root) as base_url:
        bundle = make_bundle(tmp_path, "http://127.0.0.1:1", "0" * 64)
        result = run_wrapper(
            bundle,
            "klepkg:check",
            env={
                "KLEPKG_BASE_URL": base_url,
                "KLEPKG_SHA256_AMD64": digest,
                "KLEPKG_SHA256_ARM64": digest,
            },
        )

    assert result.returncode == 0, result.stderr
    installed = bundle / ".klepkg" / "tool" / "klepkg"
    assert hashlib.sha256(installed.read_bytes()).hexdigest() == digest


def test_klepkg_file_recopies_and_needs_no_download_prerequisites(
    tmp_path: Path,
) -> None:
    source = tmp_path / "klepkg-dev"
    source.write_text("#!/bin/sh\nprintf 'version=one\\n'\n")

    bin_dir = make_bin_dir(tmp_path, ("mkdir", "rm", "cp", "chmod", "mv"))
    bundle = make_bundle(tmp_path, "http://127.0.0.1:1", "0" * 64)
    env = {"KLEPKG_FILE": str(source), "PATH": str(bin_dir)}

    first = run_wrapper(bundle, "klepkg:check", env=env)
    assert first.returncode == 0, first.stderr
    assert "version=one\n" in first.stdout
    installed = bundle / ".klepkg" / "tool" / "klepkg"
    assert installed.stat().st_mode & 0o111

    source.write_text("#!/bin/sh\nprintf 'version=two\\n'\n")
    second = run_wrapper(bundle, "klepkg:check", env=env)
    assert second.returncode == 0, second.stderr
    assert "version=two\n" in second.stdout
    assert installed.read_text() == "#!/bin/sh\nprintf 'version=two\\n'\n"

    source.unlink()
    third = run_wrapper(bundle, "klepkg:check", env=env)
    assert third.returncode != 0
    assert "KLEPKG_FILE is not a regular file" in third.stderr
    assert "version=two" not in third.stdout
    assert installed.read_text() == "#!/bin/sh\nprintf 'version=two\\n'\n"


def test_klepkg_file_overrides_base_url(tmp_path: Path) -> None:
    source = tmp_path / "klepkg-dev"
    source.write_text("#!/bin/sh\nprintf 'from-file\\n'\n")

    bundle = make_bundle(tmp_path, "http://127.0.0.1:1", "0" * 64)
    result = run_wrapper(
        bundle,
        "klepkg:check",
        env={
            "KLEPKG_FILE": str(source),
            "KLEPKG_BASE_URL": "http://127.0.0.1:1",
        },
    )

    assert result.returncode == 0, result.stderr
    assert "from-file\n" in result.stdout


def test_missing_klepkg_file_fails_without_installing(tmp_path: Path) -> None:
    bundle = make_bundle(tmp_path, "http://127.0.0.1:1", "0" * 64)
    result = run_wrapper(
        bundle,
        "klepkg:check",
        env={"KLEPKG_FILE": str(tmp_path / "missing")},
    )

    assert result.returncode != 0
    assert "KLEPKG_FILE is not a regular file" in result.stderr
    assert not (bundle / ".klepkg" / "tool").exists()


def test_committed_klepkg_file_is_ignored(tmp_path: Path) -> None:
    arch = host_arch()
    http_root = tmp_path / "http"
    http_root.mkdir()
    asset = http_root / f"klepkg-test-linux-{arch}"
    asset.write_bytes(FAKE_TOOL)
    digest = hashlib.sha256(FAKE_TOOL).hexdigest()
    source = tmp_path / "klepkg-dev"
    source.write_text("#!/bin/sh\nprintf 'from-file\\n'\n")

    with serve(http_root) as base_url:
        bundle = make_bundle(tmp_path, base_url, digest)
        with (bundle / "klepkgw.conf").open("a") as conf:
            conf.write(f"KLEPKG_FILE=${{KLEPKG_FILE:-{source}}}\n")
        result = run_wrapper(bundle, "klepkg:check")

    assert result.returncode == 0, result.stderr
    assert "from-file" not in result.stdout
    installed = bundle / ".klepkg" / "tool" / "klepkg"
    assert hashlib.sha256(installed.read_bytes()).hexdigest() == digest


def test_bad_downloaded_hash_does_not_install(tmp_path: Path) -> None:
    arch = host_arch()
    asset = tmp_path / f"klepkg-test-linux-{arch}"
    asset.write_bytes(FAKE_TOOL)

    bin_dir = make_bin_dir(
        tmp_path,
        ("sha256sum", "uname", "mkdir", "rm", "chmod", "mv", "cp"),
    )
    install_fake_downloader(bin_dir, "curl")

    bundle = make_bundle(tmp_path, "http://127.0.0.1:1", "0" * 64)
    result = run_wrapper(
        bundle,
        "klepkg:check",
        env={
            "PATH": str(bin_dir),
            "FAKE_SOURCE": str(asset),
            "DOWNLOADER_LOG": str(tmp_path / "download.log"),
        },
    )

    assert result.returncode != 0
    assert "checksum verification failed" in result.stderr
    tool_dir = bundle / ".klepkg" / "tool"
    assert not (tool_dir / "klepkg").exists()
    assert not tool_dir.exists() or list(tool_dir.iterdir()) == []


def test_unsupported_architecture_fails(tmp_path: Path) -> None:
    bin_dir = make_bin_dir(tmp_path, ("sha256sum",))
    uname = bin_dir / "uname"
    uname.write_text("#!/bin/sh\nprintf 'riscv64\\n'\n")
    uname.chmod(0o755)

    bundle = make_bundle(tmp_path, "http://127.0.0.1:1", "0" * 64)
    result = run_wrapper(
        bundle,
        "klepkg:check",
        env={"PATH": str(bin_dir)},
    )

    assert result.returncode != 0
    assert 'unsupported host architecture "riscv64"' in result.stderr
    assert not (bundle / ".klepkg" / "tool").exists()


def test_existing_tool_mismatch_is_replaced(tmp_path: Path) -> None:
    arch = host_arch()
    http_root = tmp_path / "http"
    http_root.mkdir()
    asset = http_root / f"klepkg-test-linux-{arch}"
    asset.write_bytes(FAKE_TOOL)
    digest = hashlib.sha256(FAKE_TOOL).hexdigest()

    with serve(http_root) as base_url:
        bundle = make_bundle(tmp_path, base_url, digest)
        first = run_wrapper(bundle, "klepkg:check")
        assert first.returncode == 0, first.stderr

        installed = bundle / ".klepkg" / "tool" / "klepkg"
        installed.write_text("not the tool\n")
        installed.chmod(0o755)
        second = run_wrapper(bundle, "klepkg:check")
        assert second.returncode == 0, second.stderr
        assert hashlib.sha256(installed.read_bytes()).hexdigest() == digest


def test_bundle_build_delegates_without_tool(tmp_path: Path) -> None:
    bundle = make_bundle(tmp_path, "http://127.0.0.1:1", "0" * 64)
    (bundle / ".klepkg" / "generated").mkdir(parents=True)
    (bundle / ".klepkg" / "generated" / "Makefile").write_text("all:\n")

    bin_dir = tmp_path / "bin"
    bin_dir.mkdir()
    log = tmp_path / "make.log"
    fake_make = bin_dir / "make"
    fake_make.write_text('#!/bin/sh\nprintf \'%s\\n\' "$*" > "$MAKE_LOG"\n')
    fake_make.chmod(0o755)

    result = run_wrapper(
        bundle,
        "bundle:build",
        "PACKAGE=pinp",
        "TARGET=debian",
        env={"PATH": str(bin_dir), "MAKE_LOG": str(log)},
    )

    assert result.returncode == 0, result.stderr
    assert (
        log.read_text().strip()
        == "-f .klepkg/generated/Makefile build PACKAGE=pinp TARGET=debian"
    )
    assert not (bundle / ".klepkg" / "tool").exists()

    log.unlink()
    result = run_wrapper(
        bundle,
        "bundle:build",
        env={"PATH": str(bin_dir), "MAKE_LOG": str(log)},
    )
    assert result.returncode == 0, result.stderr
    assert log.read_text().strip() == "-f .klepkg/generated/Makefile build"
    assert not (bundle / ".klepkg" / "tool").exists()


def test_bundle_dist_delegates_without_tool(tmp_path: Path) -> None:
    bundle = make_bundle(tmp_path, "http://127.0.0.1:1", "0" * 64)
    (bundle / ".klepkg" / "generated").mkdir(parents=True)
    (bundle / ".klepkg" / "generated" / "Makefile").write_text("all:\n")

    bin_dir = tmp_path / "bin"
    bin_dir.mkdir()
    log = tmp_path / "make.log"
    fake_make = bin_dir / "make"
    fake_make.write_text('#!/bin/sh\nprintf \'%s\\n\' "$*" > "$MAKE_LOG"\n')
    fake_make.chmod(0o755)

    result = run_wrapper(
        bundle,
        "bundle:dist",
        "TARGET=linux/arm64",
        env={"PATH": str(bin_dir), "MAKE_LOG": str(log)},
    )

    assert result.returncode == 0, result.stderr
    assert (
        log.read_text().strip()
        == "-f .klepkg/generated/Makefile dist TARGET=linux/arm64"
    )
    assert not (bundle / ".klepkg" / "tool").exists()


def test_bundle_build_requires_generated_makefile(tmp_path: Path) -> None:
    bundle = make_bundle(tmp_path, "http://127.0.0.1:1", "0" * 64)
    result = run_wrapper(bundle, "bundle:build", "PACKAGE=pinp")

    assert result.returncode != 0
    assert ".klepkg/generated/Makefile is missing" in result.stderr
    assert not (bundle / ".klepkg" / "tool").exists()


def test_bundle_clean_removes_outputs_without_tool(tmp_path: Path) -> None:
    bundle = make_bundle(tmp_path, "http://127.0.0.1:1", "0" * 64)
    state = bundle / ".klepkg"
    generated = state / "generated"
    generated.mkdir(parents=True)
    (generated / "Makefile").write_text("all:\n")
    helper = generated / "klepkg-build.sh"
    log = tmp_path / "clean.log"
    helper.write_text(
        "#!/bin/sh\n"
        'printf \'%s %s\\n\' "$PWD" "$*" > "$CLEAN_LOG"\n'
        "rm -rf custom-build custom-out\n"
    )
    (bundle / "custom-build").mkdir()
    (bundle / "custom-build" / "file").write_text("x")
    (bundle / "custom-out").mkdir()
    (bundle / "custom-out" / "file").write_text("x")
    (state / "tool").mkdir(parents=True)
    (state / "tool" / "marker").write_text("x")
    (state / "secrets").mkdir()
    (state / "secrets" / "marker").write_text("x")
    (state / "repos").mkdir()
    (state / "repos" / "marker").write_text("x")

    result = run_wrapper(bundle, "bundle:clean", env={"CLEAN_LOG": str(log)})

    assert result.returncode == 0, result.stderr
    assert log.read_text().strip() == f"{bundle} clean"
    assert not generated.exists()
    assert not (bundle / "custom-build").exists()
    assert not (bundle / "custom-out").exists()
    for name in ("tool", "secrets", "repos"):
        assert (state / name / "marker").is_file()


def test_bundle_clean_without_generated_warns_and_keeps_custom_dirs(
    tmp_path: Path,
) -> None:
    bundle = make_bundle(tmp_path, "http://127.0.0.1:1", "0" * 64)
    state = bundle / ".klepkg"
    generated = state / "generated"
    generated.mkdir(parents=True)
    (generated / "Makefile").write_text("all:\n")
    (bundle / "custom-build").mkdir()

    result = run_wrapper(bundle, "bundle:clean")

    assert result.returncode == 0, result.stderr
    assert "configured build/out/dist directories cannot be discovered" in result.stderr
    assert not generated.exists()
    assert (bundle / "custom-build").is_dir()


@pytest.mark.e2e
def test_real_klepkg_check_through_wrapper(
    bundle_root: Path, klepkg_bin: Path, tmp_path: Path
) -> None:
    arch = host_arch()
    http_root = tmp_path / "http"
    http_root.mkdir()
    asset = http_root / f"klepkg-test-linux-{arch}"
    shutil.copy2(klepkg_bin, asset)
    asset.chmod(0o755)
    digest = hashlib.sha256(asset.read_bytes()).hexdigest()

    shutil.copy2(WRAPPER, bundle_root / "klepkgw")
    (bundle_root / "klepkgw").chmod(0o755)

    with serve(http_root) as base_url:
        write_wrapper_config(bundle_root, base_url, digest)
        result = run_wrapper(bundle_root, "klepkg:check")

    assert result.returncode == 0, result.stderr
    assert "16 build node(s)" in result.stdout
    assert 'image package "secret-image"' in result.stderr
    installed = bundle_root / ".klepkg" / "tool" / "klepkg"
    assert hashlib.sha256(installed.read_bytes()).hexdigest() == digest
