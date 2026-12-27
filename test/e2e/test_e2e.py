import os
import subprocess
import time
from collections.abc import Sequence
from pathlib import Path

import pytest

TIMEOUT_SECONDS = 1800
MAKE = "make"
GENERATED = ".klepkg/generated"
BUILD = "work/build"
OUT = "artifacts"
SECRETS = ".klepkg/secrets"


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
    return run(root, [MAKE, "-f", f"{GENERATED}/Makefile", *args], check=check)


def read_text(path: Path) -> str:
    assert path.is_file(), f"missing expected file: {path}"
    return path.read_text()


def stamp_times(root: Path) -> dict[str, int]:
    build = root / BUILD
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
    secret_value = "s3cr3t"
    image_secret_value = "image-token"
    secret_app_path = root / SECRETS / "secret-app/TOKEN"
    secret_image_path = root / SECRETS / "secret-image/TOKEN"
    for path, value in (
        (secret_app_path, secret_value),
        (secret_image_path, image_secret_value),
    ):
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(value)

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
    assert "16 build node(s)" in checked.stdout, checked.stdout
    assert 'image package "secret-image"' in checked.stderr, checked.stderr
    assert "OCI archive" in checked.stderr, checked.stderr
    assert "secret-app" not in checked.stderr, checked.stderr

    generated = root / GENERATED / "Makefile"
    helper = root / GENERATED / "klepkg-build.sh"
    generated_result = run(root, [str(klepkg_bin), "generate"])
    assert 'image package "secret-image"' in generated_result.stderr, (
        generated_result.stderr
    )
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
    assert b"--arg 'MARKER=composed-parent'" in first
    assert b"--arg 'LABEL=middle-label'" in first
    assert b"--arg 'FORMATTED=fixture-label-formatted'" in first
    assert b"--arg 'CUSTOM_CHOICE=raw-custom'" in first
    assert b"--secret 'TOKEN' '.klepkg/secrets/secret-app/TOKEN' 'false'" in first
    assert b"--secret 'TOKEN' '.klepkg/secrets/secret-image/TOKEN' 'false'" in first
    assert b".klepkg/secrets/secret-app/TOKEN" in first
    assert b"--arg 'TOKEN=" not in first
    assert b"--work 'work/build/linux-amd64/alpine-amd64/base'" in first
    assert b"--out 'artifacts/linux-amd64/alpine-amd64/base'" in first
    assert b"configured_build_dir='work/build'" in first_helper
    assert b"configured_out_dir='artifacts'" in first_helper
    assert b"configured_dist_dir='dist'" in first_helper
    assert b"--manifest-version '1.0.0'" in first
    assert b"--manifest-revision '1'" in first
    assert b"klepkg_secrets" in first_helper
    assert b"--no-cache" not in first + first_helper
    assert b"--omit-history" not in first + first_helper
    assert secret_value.encode() not in first + first_helper
    assert image_secret_value.encode() not in first + first_helper
    assert b"podman cp" not in first + first_helper
    assert b"zstd" not in first_helper
    assert b"tar --sort" not in first_helper
    assert not (root / BUILD).exists(), "generate created build state"

    initial_build = make(root, "-j", "2")
    assert "warning: image package secret-image" in initial_build.stderr, (
        initial_build.stderr
    )
    assert secret_value not in initial_build.stdout + initial_build.stderr
    assert image_secret_value not in initial_build.stdout + initial_build.stderr
    for stamp in (root / BUILD).rglob(".stamp"):
        stamp_text = read_text(stamp)
        assert "key=" in stamp_text, f"missing build key in {stamp}"
        assert secret_value not in stamp_text
        assert image_secret_value not in stamp_text

    secret_app_output = (
        root / OUT / "linux-amd64/alpine-amd64/secret-app/data/secret-app.txt"
    )
    initial_secret_lines = read_text(secret_app_output).splitlines()
    assert len(initial_secret_lines) == 2
    assert len(initial_secret_lines[0]) == 16
    assert initial_secret_lines[1] == str(len(secret_value))
    assert secret_value not in read_text(
        root / OUT / "linux-amd64/alpine-amd64/secret-app/manifest.json"
    )
    assert (
        root / OUT / "linux-amd64/alpine-amd64/secret-image/image.oci.tar"
    ).is_file()

    assert (
        read_text(root / OUT / "linux-amd64/alpine-amd64/base/seed/seed.txt")
        == "seed\n"
    )
    assert (
        read_text(root / OUT / "linux-amd64/alpine-amd64/middle/note/note.txt")
        == "note\n"
    )
    extra_note = (
        root / OUT / "linux-amd64/alpine-amd64/extra-middle/note/extra-note.txt"
    )
    assert read_text(extra_note) == "extra-note\n"
    aliased = root / OUT / "linux-arm64/alpine-amd64/aliased-app/result/result.txt"
    assert read_text(aliased) == "extra-note\n"
    assert (root / OUT / "linux-amd64/alpine-amd64/image-base/image.oci.tar").is_file()
    assert (
        read_text(root / OUT / "linux-amd64/derived-amd64/derived-app/data/derived.txt")
        == "derived\n"
    )
    assert (
        root / OUT / "linux-amd64/composed-env/composed-seed/image.oci.tar"
    ).is_file()
    composed = root / OUT / "linux-amd64/composed-amd64/composed-app/data/composed.txt"
    assert read_text(composed) == "composed-parent\n"

    assert (
        read_text(root / OUT / "linux-amd64/alpine-amd64/base/data/data.txt")
        == "base\n"
    )
    assert (
        read_text(root / OUT / "linux-amd64/alpine-amd64/middle/data/data.txt")
        == "middle\n"
    )
    for label, slug, arch in (
        ("linux/amd64", "linux-amd64", "amd64"),
        ("linux/arm64", "linux-arm64", "arm64"),
    ):
        app_file = root / OUT / f"{slug}/alpine-amd64/app/data/app-{arch}.txt"
        assert read_text(app_file) == f"app middle note {label}\n", f"{label} app"

    dist = make(root, "dist")
    assert dist.returncode == 0, dist.stderr
    for name, content in {
        "app-1.0.0-amd64.txt": "app middle note linux/amd64\n",
        "base-1.0.0-amd64-data.txt": "base\n",
        "image-base-1.0.0.oci.tar": None,
        "secret-app-1.0.0.txt": None,
    }.items():
        path = root / "dist" / name
        assert path.is_file(), f"missing dist export {name}"
        if content is not None:
            assert read_text(path) == content
    assert not (root / "dist" / "app-1.0.0-arm64.txt").exists()

    make(root, "dist", "TARGET=all")
    assert (root / "dist" / "app-1.0.0-amd64.txt").is_file()
    assert (root / "dist" / "app-1.0.0-arm64.txt").is_file()
    assert (root / "dist" / "base-1.0.0-arm64-seed.txt").is_file()
    assert (root / "dist" / "secret-image-1.0.0.oci.tar").is_file()
    unknown = make(root, "dist", "TARGET=linux/mips64", check=False)
    assert unknown.returncode != 0 and "unknown target" in unknown.stderr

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

    secret_change_before = stamp_times(root)
    new_secret = "longer-secret"
    secret_app_path.write_text(new_secret)
    secret_change_result = make(root, "-j", "2")
    assert new_secret not in secret_change_result.stdout + secret_change_result.stderr
    secret_change_after = stamp_times(root)
    assert_changed(
        secret_change_before,
        secret_change_after,
        "linux-amd64/alpine-amd64/secret-app",
    )
    assert_unchanged(
        secret_change_before,
        secret_change_after,
        "linux-amd64/alpine-amd64/secret-image",
        "linux-amd64/alpine-amd64/base",
        "linux-amd64/alpine-amd64/middle",
        "linux-amd64/alpine-amd64/app",
        "linux-arm64/alpine-amd64/base",
        "linux-arm64/alpine-amd64/middle",
        "linux-arm64/alpine-amd64/app",
    )
    changed_secret_lines = read_text(secret_app_output).splitlines()
    assert changed_secret_lines[0] == initial_secret_lines[0], (
        "secret change rebuilt a cacheable secret-independent layer"
    )
    assert changed_secret_lines[1] == str(len(new_secret))

    middle_a = root / "packages/middle/target-a.Containerfile"
    changed_ns = stamps["linux-amd64/alpine-amd64/middle"] + 1_000_000
    os.utime(middle_a, ns=(changed_ns, changed_ns))
    make(root, "-j", "2")
    after_touch = stamp_times(root)
    assert_unchanged(
        stamps,
        after_touch,
        "linux-amd64/alpine-amd64/middle",
        "linux-amd64/alpine-amd64/app",
    )

    middle_a.write_text(middle_a.read_text() + "\n# changed\n")
    make(root, "-j", "2")
    after = stamp_times(root)
    assert_changed(
        after_touch,
        after,
        "linux-amd64/alpine-amd64/middle",
    )
    assert_unchanged(
        after_touch,
        after,
        "linux-amd64/alpine-amd64/app",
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
    after_base_touch = stamp_times(root)
    assert_unchanged(
        after,
        after_base_touch,
        "linux-amd64/alpine-amd64/image-base",
        "linux-amd64/derived-amd64/derived-app",
    )

    base_containerfile.write_text(base_containerfile.read_text() + "\n# changed\n")
    make(root, "-j", "2")
    after_base = stamp_times(root)
    assert_changed(
        after_base_touch,
        after_base,
        "linux-amd64/alpine-amd64/image-base",
        "linux-amd64/derived-amd64/derived-app",
    )
    assert_unchanged(
        after_base_touch,
        after_base,
        "linux-amd64/alpine-amd64/base",
        "linux-amd64/alpine-amd64/middle",
        "linux-amd64/alpine-amd64/app",
        "linux-arm64/alpine-amd64/base",
        "linux-arm64/alpine-amd64/middle",
        "linux-arm64/alpine-amd64/app",
    )

    base_archive = root / OUT / "linux-amd64/alpine-amd64/image-base/image.oci.tar"
    archive_before = base_archive.read_bytes()
    time.sleep(1.1)
    base_archive.write_bytes(b"damaged")
    make(root, "-j", "2")
    after_base_repair = stamp_times(root)
    assert_changed(
        after_base,
        after_base_repair,
        "linux-amd64/alpine-amd64/image-base",
    )
    assert_unchanged(
        after_base,
        after_base_repair,
        "linux-amd64/derived-amd64/derived-app",
        "linux-amd64/alpine-amd64/base",
        "linux-amd64/alpine-amd64/middle",
        "linux-amd64/alpine-amd64/app",
    )
    assert base_archive.read_bytes() != archive_before, (
        "rebuilt image archive unexpectedly retained identical bytes"
    )
    after_base = after_base_repair

    before_failure = stamp_times(root)
    app_a = root / "packages/app/target-a.Containerfile"
    original = app_a.read_text()
    app_a.write_text(original + "\nRUN false\n")
    failed = make(root, f"{BUILD}/linux-amd64/alpine-amd64/app/.stamp", check=False)
    assert failed.returncode != 0, (
        "failing build unexpectedly succeeded\n"
        f"stdout:\n{failed.stdout}\nstderr:\n{failed.stderr}"
    )
    assert not (root / f"{BUILD}/linux-amd64/alpine-amd64/app/.stamp").exists(), (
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
        "FROM scratch AS artifact",
        "RUN rm -rf /out/amd64\nFROM scratch AS artifact",
    )
    app_a.write_text(broken)
    missing = make(root, f"{BUILD}/linux-amd64/alpine-amd64/app/.stamp", check=False)
    assert missing.returncode != 0, "missing declared output unexpectedly succeeded"
    assert "missing declared output: data" in missing.stderr, missing.stderr
    assert not (root / f"{BUILD}/linux-amd64/alpine-amd64/app/.stamp").exists(), (
        "missing output left a successful stamp behind"
    )
    assert (root / OUT / "linux-amd64/alpine-amd64/app/data/app-amd64.txt").is_file(), (
        "failed missing-output build removed the previous artifact"
    )
    app_a.write_text(original)

    make(root, f"{BUILD}/linux-amd64/alpine-amd64/app/.stamp")

    clean = run(root, ["sh", f"{GENERATED}/klepkg-build.sh", "clean"])
    assert clean.returncode == 0, clean.stderr
    assert not (root / BUILD).exists()
    assert not (root / OUT).exists()
    assert not (root / "dist").exists()
    assert (root / GENERATED / "Makefile").is_file()
