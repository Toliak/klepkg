import os
import subprocess
import time
from collections.abc import Sequence
from pathlib import Path

import pytest

TIMEOUT_SECONDS = 1800
MAKE = "make"


def _format_command(argv: Sequence[str], cwd: Path) -> str:
    return f"(cd {cwd} && {' '.join(argv)})"


def run(
    root: Path, argv: Sequence[str], *, check: bool = True
) -> subprocess.CompletedProcess[str]:
    env = os.environ.copy()
    env.pop("KLEPKG_BIN", None)
    command = _format_command(argv, root)
    try:
        completed = subprocess.run(
            list(argv),
            cwd=root,
            env=env,
            capture_output=True,
            text=True,
            timeout=TIMEOUT_SECONDS,
            check=False,
        )
    except subprocess.TimeoutExpired as exc:
        stdout = exc.stdout or ""
        stderr = exc.stderr or ""
        pytest.fail(
            f"command exceeded {TIMEOUT_SECONDS}s: {command}\n"
            f"stdout:\n{stdout}\nstderr:\n{stderr}"
        )
    if check and completed.returncode != 0:
        pytest.fail(
            f"command failed with exit {completed.returncode}: {command}\n"
            f"stdout:\n{completed.stdout}\nstderr:\n{completed.stderr}"
        )
    return completed


def make(
    root: Path, *args: str, check: bool = True
) -> subprocess.CompletedProcess[str]:
    return run(root, [MAKE, "-f", "generated/Makefile", *args], check=check)


def read_text(path: Path) -> str:
    assert path.is_file(), f"missing expected file: {path}"
    return path.read_text()


def extract_archive(archive: Path, destination: Path) -> None:
    assert archive.is_file(), f"missing expected archive: {archive}"
    destination.mkdir(parents=True, exist_ok=True)
    run(destination, ["tar", "--zstd", "-xf", str(archive), "-C", str(destination)])


def stamp_times(root: Path) -> dict[str, int]:
    build = root / "build"
    stamps: dict[str, int] = {}
    if not build.exists():
        return stamps
    for stamp in build.rglob(".stamp"):
        if stamp.is_file():
            key = stamp.parent.relative_to(build).as_posix()
            stamps[key] = stamp.stat().st_mtime_ns
    return stamps


def assert_changed(before: dict[str, int], after: dict[str, int], *names: str) -> None:
    for name in names:
        assert name in after, f"missing stamp {name!r} after rebuild"
        assert after[name] > before[name], f"stamp {name!r} did not rebuild"


def assert_unchanged(
    before: dict[str, int], after: dict[str, int], *names: str
) -> None:
    for name in names:
        assert after.get(name) == before.get(name), (
            f"stamp {name!r} rebuilt unexpectedly"
        )


def assert_times_equal_subset(
    want: dict[str, int], got: dict[str, int], label: str, *names: str
) -> None:
    for name in names:
        assert got.get(name) == want.get(name), f"{label}: stamp {name!r} changed"


@pytest.mark.e2e
def test_end_to_end(klepkg_bin: Path, bundle_root: Path) -> None:
    root = bundle_root

    answers = root / "answers.yaml"
    answers.write_text("app/CUSTOM_CHOICE: raw-custom\n")
    run(
        root,
        [
            str(klepkg_bin),
            "configure",
            "--defaults",
            "--answers",
            str(answers),
        ],
    )
    config_text = read_text(root / "bundle-config.yaml")
    assert "${RELEASE}" in config_text, config_text
    assert "app/LABEL" in config_text, config_text
    assert "raw-custom" in config_text, config_text

    checked = run(root, [str(klepkg_bin), "check"])
    assert "12 build node(s)" in checked.stdout, checked.stdout

    generated = root / "generated" / "Makefile"
    helper = root / "generated" / "klepkg-build.sh"
    run(root, [str(klepkg_bin), "generate"])
    first = generated.read_bytes()
    first_helper = helper.read_bytes()
    run(root, [str(klepkg_bin), "generate"])
    second = generated.read_bytes()
    second_helper = helper.read_bytes()
    assert first == second, "generation is not deterministic"
    assert first_helper == second_helper, "helper generation is not deterministic"
    assert b"--build-context" in first_helper
    assert b"--output" in first_helper
    assert b"--arg 'LABEL=fixture-label'" in first
    assert b"--arg 'LABEL=middle-label'" in first
    assert b"--arg 'FORMATTED=fixture-label-formatted'" in first
    assert b"--arg 'CUSTOM_CHOICE=raw-custom'" in first
    assert b"podman cp" not in first + first_helper
    assert not (root / "build").exists(), "generate created build state"

    make(root, "-j", "2")

    assert (
        read_text(root / "out/linux-amd64/alpine-amd64/base/seed/seed.txt") == "seed\n"
    )
    assert (
        read_text(root / "out/linux-amd64/alpine-amd64/middle/note/note.txt")
        == "note\n"
    )
    extra_note = root / "out/linux-amd64/alpine-amd64/extra-middle/note/extra-note.txt"
    assert read_text(extra_note) == "extra-note\n"
    aliased = root / "out/linux-arm64/alpine-amd64/aliased-app/result/result.txt"
    assert read_text(aliased) == "extra-note\n"
    assert (root / "out/linux-amd64/alpine-amd64/image-base/image.oci.tar").is_file()
    assert (
        read_text(root / "out/linux-amd64/derived-amd64/derived-app/data/derived.txt")
        == "derived\n"
    )

    target_a_dir = root / "extracted" / "target-a-app"
    target_b_dir = root / "extracted" / "target-b-app"
    extract_archive(
        root / "out/linux-amd64/alpine-amd64/app/data.tar.zst", target_a_dir
    )
    extract_archive(
        root / "out/linux-arm64/alpine-amd64/app/data.tar.zst", target_b_dir
    )

    for label, directory in (
        ("linux/amd64", target_a_dir),
        ("linux/arm64", target_b_dir),
    ):
        middle_dir = root / "extracted" / f"{label}-middle"
        base_dir = root / "extracted" / f"{label}-base"
        extract_archive(directory / "middle-data.tar.zst", middle_dir)
        extract_archive(middle_dir / "base-data.tar.zst", base_dir)
        assert read_text(base_dir / "base.txt") == "base\n", f"{label} base"
        assert read_text(middle_dir / "middle.txt") == "middle\n", f"{label} middle"
        assert read_text(directory / "note.txt") == "note\n", f"{label} note"
        assert read_text(directory / "app.txt") == "app\n", f"{label} app"
        assert read_text(directory / "target.txt") == f"{label}\n", f"{label} target"

    stamps = stamp_times(root)
    time.sleep(0.05)
    make(root)
    assert stamp_times(root) == stamps, "no-op build modified one or more stamps"
    make(root, "build")
    make(root, "build", "TARGET=all")
    make(
        root,
        "build",
        "PACKAGE=derived-app",
        "TARGET=linux/amd64",
        "BUILD_ENVIRONMENT=derived-amd64",
    )
    make(
        root,
        "build",
        "PACKAGE=derived-app",
        "TARGET=all",
        "BUILD_ENVIRONMENT=derived-amd64",
    )
    assert stamp_times(root) == stamps, "all-packages build modified stamps"
    unknown = make(root, "build", "PACKAGE=missing", "TARGET=linux/amd64", check=False)
    assert unknown.returncode != 0 and "unknown package/target" in unknown.stderr
    disallowed = make(
        root,
        "build",
        "PACKAGE=derived-app",
        "TARGET=linux/amd64",
        "BUILD_ENVIRONMENT=alpine-amd64",
        check=False,
    )
    assert disallowed.returncode != 0, disallowed.stderr
    assert "is not allowed for this package/target" in disallowed.stderr

    middle_a = root / "packages/middle/target-a.Containerfile"
    changed_ns = stamps["linux-amd64/alpine-amd64/middle"] + 1_000_000
    os.utime(middle_a, ns=(changed_ns, changed_ns))
    make(root, "-j", "2")
    after = stamp_times(root)
    assert_changed(
        stamps, after, "linux-amd64/alpine-amd64/middle", "linux-amd64/alpine-amd64/app"
    )
    assert_unchanged(
        stamps,
        after,
        "linux-arm64/alpine-amd64/base",
        "linux-arm64/alpine-amd64/middle",
        "linux-arm64/alpine-amd64/app",
        "linux-amd64/alpine-amd64/extra-middle",
        "linux-amd64/alpine-amd64/aliased-app",
    )

    base_containerfile = root / "packages/image-base/Containerfile"
    base_changed_ns = after["linux-amd64/alpine-amd64/image-base"] + 1_000_000
    os.utime(base_containerfile, ns=(base_changed_ns, base_changed_ns))
    make(root, "-j", "2")
    after_base = stamp_times(root)
    assert_changed(
        after,
        after_base,
        "linux-amd64/alpine-amd64/image-base",
        "linux-amd64/derived-amd64/derived-app",
    )
    assert_unchanged(
        after,
        after_base,
        "linux-amd64/alpine-amd64/base",
        "linux-amd64/alpine-amd64/middle",
        "linux-amd64/alpine-amd64/app",
        "linux-arm64/alpine-amd64/base",
        "linux-arm64/alpine-amd64/middle",
        "linux-arm64/alpine-amd64/app",
    )

    before_failure = stamp_times(root)
    app_a = root / "packages/app/target-a.Containerfile"
    original = app_a.read_text()
    app_a.write_text(original + "\nRUN false\n")
    failed = make(root, "build/linux-amd64/alpine-amd64/app/.stamp", check=False)
    assert failed.returncode != 0, (
        "failing build unexpectedly succeeded\n"
        f"stdout:\n{failed.stdout}\nstderr:\n{failed.stderr}"
    )
    assert not (root / "build/linux-amd64/alpine-amd64/app/.stamp").exists(), (
        "failed build left a successful stamp behind"
    )
    after_failure = stamp_times(root)
    assert_times_equal_subset(
        before_failure,
        after_failure,
        "failed build must not update other stamps",
        "linux-amd64/alpine-amd64/base",
        "linux-amd64/alpine-amd64/middle",
    )
    assert_unchanged(
        before_failure,
        after_failure,
        "linux-arm64/alpine-amd64/base",
        "linux-arm64/alpine-amd64/middle",
        "linux-arm64/alpine-amd64/app",
    )

    app_a.write_text(original)

    broken = original.replace(
        "FROM scratch AS artifact", "RUN rm -rf /out/data\nFROM scratch AS artifact"
    )
    app_a.write_text(broken)
    missing = make(root, "build/linux-amd64/alpine-amd64/app/.stamp", check=False)
    assert missing.returncode != 0, "missing declared output unexpectedly succeeded"
    assert "missing declared archive output: data" in missing.stderr, missing.stderr
    assert not (root / "build/linux-amd64/alpine-amd64/app/.stamp").exists(), (
        "missing output left a successful stamp behind"
    )
    assert (root / "out/linux-amd64/alpine-amd64/app/data.tar.zst").is_file(), (
        "failed missing-output build removed the previous artifact"
    )
    app_a.write_text(original)

    make(root, "build/linux-amd64/alpine-amd64/app/.stamp")
