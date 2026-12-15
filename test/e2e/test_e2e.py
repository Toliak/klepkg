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

    checked = run(root, [str(klepkg_bin), "check"])
    assert "6 build node(s)" in checked.stdout, checked.stdout

    generated = root / "generated" / "Makefile"
    run(root, [str(klepkg_bin), "generate"])
    first = generated.read_bytes()
    run(root, [str(klepkg_bin), "generate"])
    second = generated.read_bytes()
    assert first == second, "generation is not deterministic"

    make(root, "-j", "2")

    assert read_text(root / "out/target-a/local/base/seed/seed.txt") == "seed\n"
    assert read_text(root / "out/target-a/local/middle/note/note.txt") == "note\n"

    target_a_dir = root / "extracted" / "target-a-app"
    target_b_dir = root / "extracted" / "target-b-app"
    extract_archive(root / "out/target-a/local/app/data.tar.zst", target_a_dir)
    extract_archive(root / "out/target-b/local/app/data.tar.zst", target_b_dir)

    for name, want in {
        "base.txt": "base\n",
        "middle.txt": "middle\n",
        "app.txt": "app\n",
        "note.txt": "note\n",
        "target.txt": "target-a\n",
    }.items():
        assert read_text(target_a_dir / name) == want, f"target-a {name}"
    assert read_text(target_b_dir / "target.txt") == "target-b\n"

    stamps = stamp_times(root)
    time.sleep(0.05)
    make(root)
    assert stamp_times(root) == stamps, "no-op build modified one or more stamps"

    middle_a = root / "packages/middle/target-a.Containerfile"
    changed_ns = stamps["target-a/local/middle"] + 1_000_000
    os.utime(middle_a, ns=(changed_ns, changed_ns))
    make(root, "-j", "2")
    after = stamp_times(root)
    assert_changed(stamps, after, "target-a/local/middle", "target-a/local/app")
    assert_unchanged(
        stamps,
        after,
        "target-b/local/base",
        "target-b/local/middle",
        "target-b/local/app",
    )

    before_failure = stamp_times(root)
    app_a = root / "packages/app/target-a.Containerfile"
    original = app_a.read_text()
    app_a.write_text(original + "\nRUN false\n")
    failed = make(root, "build/target-a/local/app/.stamp", check=False)
    assert failed.returncode != 0, (
        "failing build unexpectedly succeeded\n"
        f"stdout:\n{failed.stdout}\nstderr:\n{failed.stderr}"
    )
    assert not (root / "build/target-a/local/app/.stamp").exists(), (
        "failed build left a successful stamp behind"
    )
    after_failure = stamp_times(root)
    assert_times_equal_subset(
        before_failure,
        after_failure,
        "failed build must not update other stamps",
        "target-a/local/base",
        "target-a/local/middle",
    )
    assert_unchanged(
        before_failure,
        after_failure,
        "target-b/local/base",
        "target-b/local/middle",
        "target-b/local/app",
    )

    app_a.write_text(original)
    make(root, "build/target-a/local/app/.stamp")
