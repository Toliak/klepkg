import os
import subprocess
import time
from collections.abc import Sequence
from pathlib import Path

import pytest

TIMEOUT_SECONDS = 1800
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

    plan_result = run(root, [str(klepkg_bin), "plan"])
    assert 'image package "secret-image"' in plan_result.stderr, plan_result.stderr
    assert "node " in plan_result.stdout, plan_result.stdout
    assert "--build-context deps_" in plan_result.stdout
    assert "--output type=local,dest=" in plan_result.stdout
    assert "--build-arg LABEL=fixture-label" in plan_result.stdout
    assert "--build-arg MARKER=composed-parent" in plan_result.stdout
    assert "--build-arg LABEL=middle-label" in plan_result.stdout
    assert "--build-arg FORMATTED=fixture-label-formatted" in plan_result.stdout
    assert "--build-arg CUSTOM_CHOICE=raw-custom" in plan_result.stdout
    assert "klepkg_secrets=" in plan_result.stdout
    assert "TOKEN" in plan_result.stdout
    assert "--build-arg TOKEN=" not in plan_result.stdout
    assert secret_value not in plan_result.stdout + plan_result.stderr
    assert image_secret_value not in plan_result.stdout + plan_result.stderr
    assert not (root / BUILD).exists(), "plan created build state"
    assert not (root / GENERATED).exists(), "plan wrote generated build files"

    graph_path = root / "plan.svg"
    graph_result = run(
        root,
        [str(klepkg_bin), "plan", "--target", "all", "--graph", str(graph_path)],
    )
    assert "build plan:" in graph_result.stdout, graph_result.stdout
    assert not (root / BUILD).exists(), "plan --graph created build state"
    assert not (root / GENERATED).exists(), "plan --graph wrote generated files"
    graph_text = read_text(graph_path)
    assert graph_text.startswith('<?xml version="1.0"')
    for marker in (
        '<svg xmlns="http://www.w3.org/2000/svg"',
        "target linux/amd64",
        "target linux/arm64",
        "target artifacts:",
        "REQUESTED",
        "base image:",
        "cross-env",
        "aliased-app/result",
        "edge-base",
    ):
        assert marker in graph_text, marker
    assert secret_value not in graph_text
    assert image_secret_value not in graph_text
    assert "TOKEN" not in graph_text

    second_graph_path = root / "plan-second.svg"
    run(
        root,
        [
            str(klepkg_bin),
            "plan",
            "--target",
            "all",
            "--graph",
            str(second_graph_path),
        ],
    )
    assert read_text(second_graph_path) == graph_text, "plan graph is not deterministic"

    png_path = root / "plan.png"
    png_result = run(
        root,
        [str(klepkg_bin), "plan", "--graph", str(png_path)],
        check=False,
    )
    assert png_result.returncode != 0
    assert "only SVG" in png_result.stderr, png_result.stderr
    assert not png_path.exists(), "plan --graph created a PNG output"

    removed = run(root, [str(klepkg_bin), "generate"], check=False)
    assert removed.returncode != 0
    assert "unknown command" in removed.stderr

    initial_build = run(
        root, [str(klepkg_bin), "build", "--target", "all", "--jobs", "2"]
    )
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

    dist = run(root, [str(klepkg_bin), "dist"])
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

    run(root, [str(klepkg_bin), "dist", "--target", "all"])
    assert (root / "dist" / "app-1.0.0-amd64.txt").is_file()
    assert (root / "dist" / "app-1.0.0-arm64.txt").is_file()
    assert (root / "dist" / "base-1.0.0-arm64-seed.txt").is_file()
    assert (root / "dist" / "secret-image-1.0.0.oci.tar").is_file()
    unknown = run(
        root, [str(klepkg_bin), "dist", "--target", "linux/mips64"], check=False
    )
    assert unknown.returncode != 0 and "unknown target" in unknown.stderr

    stamps = stamp_times(root)
    time.sleep(0.05)
    run(root, [str(klepkg_bin), "build"])
    assert stamp_times(root) == stamps, "no-op build modified one or more stamps"
    run(root, [str(klepkg_bin), "build", "--target", "all"])
    run(
        root,
        [
            str(klepkg_bin),
            "build",
            "--package",
            "derived-app",
            "--target",
            "linux/amd64",
            "--build-environment",
            "derived-amd64",
        ],
    )
    run(
        root,
        [
            str(klepkg_bin),
            "build",
            "--package",
            "derived-app",
            "--target",
            "all",
            "--build-environment",
            "derived-amd64",
        ],
    )
    assert stamp_times(root) == stamps, "all-packages build modified stamps"
    unknown = run(
        root,
        [
            str(klepkg_bin),
            "build",
            "--package",
            "missing",
            "--target",
            "linux/amd64",
        ],
        check=False,
    )
    assert unknown.returncode != 0 and "unknown package/target" in unknown.stderr
    disallowed = run(
        root,
        [
            str(klepkg_bin),
            "build",
            "--package",
            "derived-app",
            "--target",
            "linux/amd64",
            "--build-environment",
            "alpine-amd64",
        ],
        check=False,
    )
    assert disallowed.returncode != 0, disallowed.stderr
    assert "is not allowed for this package/target" in disallowed.stderr

    secret_change_before = stamp_times(root)
    new_secret = "longer-secret"
    secret_app_path.write_text(new_secret)
    secret_change_result = run(root, [str(klepkg_bin), "build", "--jobs", "2"])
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
    run(root, [str(klepkg_bin), "build", "--jobs", "2"])
    after_touch = stamp_times(root)
    assert_unchanged(
        stamps,
        after_touch,
        "linux-amd64/alpine-amd64/middle",
        "linux-amd64/alpine-amd64/app",
    )

    middle_a.write_text(middle_a.read_text() + "\n# changed\n")
    run(root, [str(klepkg_bin), "build", "--jobs", "2"])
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
    run(root, [str(klepkg_bin), "build", "--jobs", "2"])
    after_base_touch = stamp_times(root)
    assert_unchanged(
        after,
        after_base_touch,
        "linux-amd64/alpine-amd64/image-base",
        "linux-amd64/derived-amd64/derived-app",
    )

    base_containerfile.write_text(base_containerfile.read_text() + "\n# changed\n")
    run(root, [str(klepkg_bin), "build", "--jobs", "2"])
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
    run(root, [str(klepkg_bin), "build", "--jobs", "2"])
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

    image_base_info = root / "packages/image-base/INFO.yaml"
    image_base_info_original = read_text(image_base_info)
    image_base_info.write_text(
        image_base_info_original.replace('revision: "1"', 'revision: "2"', 1)
    )
    stale_plan = run(
        root,
        [
            str(klepkg_bin),
            "plan",
            "--accept-stale-cache",
            "image-base",
        ],
    )
    assert "accept stale cache: true" in stale_plan.stdout, stale_plan.stdout
    stale_before = stamp_times(root)
    stale = run(
        root,
        [
            str(klepkg_bin),
            "build",
            "--accept-stale-cache",
            "image-base",
            "--jobs",
            "2",
        ],
    )
    assert "accepting stale cached result" in stale.stderr, stale.stderr
    assert "image-base" in stale.stderr, stale.stderr
    assert stamp_times(root) == stale_before, (
        "accept-stale-cache modified one or more stamps"
    )
    image_base_info.write_text(image_base_info_original)

    before_failure = stamp_times(root)
    app_a = root / "packages/app/target-a.Containerfile"
    original = app_a.read_text()
    app_a.write_text(original + "\nRUN false\n")
    failed = run(
        root,
        [
            str(klepkg_bin),
            "build",
            "--package",
            "app",
            "--target",
            "linux/amd64",
            "--jobs",
            "2",
        ],
        check=False,
    )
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
    missing = run(
        root,
        [
            str(klepkg_bin),
            "build",
            "--package",
            "app",
            "--target",
            "linux/amd64",
            "--jobs",
            "2",
        ],
        check=False,
    )
    assert missing.returncode != 0, "missing declared output unexpectedly succeeded"
    assert "missing declared output: data" in missing.stderr, missing.stderr
    assert not (root / f"{BUILD}/linux-amd64/alpine-amd64/app/.stamp").exists(), (
        "missing output left a successful stamp behind"
    )
    assert (root / OUT / "linux-amd64/alpine-amd64/app/data/app-amd64.txt").is_file(), (
        "failed missing-output build removed the previous artifact"
    )
    app_a.write_text(original)

    run(
        root,
        [
            str(klepkg_bin),
            "build",
            "--package",
            "app",
            "--target",
            "linux/amd64",
        ],
    )

    clean = run(root, [str(klepkg_bin), "clean"])
    assert clean.returncode == 0, clean.stderr
    assert not (root / BUILD).exists()
    assert not (root / OUT).exists()
    assert not (root / "dist").exists()
    assert not (root / GENERATED).exists()
    assert secret_app_path.is_file(), "clean removed the secret store"
