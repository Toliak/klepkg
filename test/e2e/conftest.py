import os
import shutil
from pathlib import Path

import pytest

FIXTURE_DIR = Path(__file__).resolve().parent / "testdata" / "bundle"
REQUIRED_TOOLS = ("make", "podman", "tar", "zstd", "sha256sum")


@pytest.fixture(scope="session")
def klepkg_bin() -> Path:
    if os.environ.get("KLEPKG_E2E") != "1":
        pytest.skip("set KLEPKG_E2E=1 to run klepkg end-to-end tests")

    raw = os.environ.get("KLEPKG_BIN")
    if not raw:
        pytest.fail(
            "KLEPKG_E2E=1 requires KLEPKG_BIN to point at a prebuilt klepkg binary"
        )

    binary = Path(raw)
    if not binary.is_absolute():
        pytest.fail(f"KLEPKG_BIN must be an absolute path, got {raw!r}")
    if not binary.is_file():
        pytest.fail(f"KLEPKG_BIN does not exist or is not a regular file: {binary}")
    if not os.access(binary, os.X_OK):
        pytest.fail(f"KLEPKG_BIN is not executable: {binary}")

    missing = [tool for tool in REQUIRED_TOOLS if shutil.which(tool) is None]
    if missing:
        pytest.fail("KLEPKG_E2E=1 requires missing host tools: " + ", ".join(missing))

    return binary


@pytest.fixture
def bundle_root(tmp_path: Path, klepkg_bin: Path) -> Path:
    del klepkg_bin  # depend on the fixture so environment checks always run
    destination = tmp_path / "bundle"
    shutil.copytree(FIXTURE_DIR, destination)
    return destination
