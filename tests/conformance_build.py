"""Build live probes together and reject stale sources or executable replacements."""
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile

from integration import Failed, ROOT

MANIFEST = "probe-build.json"
BLOOD = {"integration-curl": "integration_curl.main", "integration-experimental-native": "integration_native.main"}
ORACLE = "live-oracle"


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def sources(root):
    # Include generated, modified and untracked source files, even on a dirty checkout.
    files = [root / name for name in ("package.lock", "workspace.blood", "models/models.lock",
                                      "tests/conformance.json", "tests/conformance.py", "tests/integration.py",
                                      "tests/ec2_fixture.py", "tests/conformance_build.py")]
    for directory in ("aws", "examples"):
        files.extend(p for p in (root / directory).rglob("*") if p.suffix in
                     {".blood", ".c", ".h", ".go", ".mod", ".sum", ".json"} and p.is_file())
    contents = {str(path.relative_to(root)): digest(path) for path in sorted(files)}
    return hashlib.sha256(json.dumps(contents, sort_keys=True).encode()).hexdigest()


def build(root, *, integration_only=False):
    target = root / "target"
    target.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(dir=target) as directory:
        out = Path(directory)
        before = sources(root) if not integration_only else None
        for name, entry in BLOOD.items():
            subprocess.run(["blood", "build", entry, "-o", str((out / name).relative_to(root))], cwd=root, check=True)
        if not integration_only:
            subprocess.run(["go", "build", "-mod=readonly", "-o", out / ORACLE, "./cmd/live"],
                           cwd=root / "aws/interop", check=True)
            if sources(root) != before:
                raise Failed("probe sources changed during build")
            manifest = dict(sources=before, binaries={name: digest(out / name) for name in (*BLOOD, ORACLE)})
            (out / MANIFEST).write_text(json.dumps(manifest) + "\n")
        for name in BLOOD:
            (out / name).replace(target / name)
        if not integration_only:
            (out / ORACLE).replace(target / ORACLE)
            (out / MANIFEST).replace(target / MANIFEST)


def verified_build(root, backend, directory):
    """Snapshot the selected binaries before the launcher acquires any credentials."""
    target = root / "target"
    try:
        manifest = json.loads((target / MANIFEST).read_text())
        if sources(root) != manifest["sources"]:
            raise ValueError
        for name in (f"integration-{backend}", ORACLE):
            binary = directory / name
            shutil.copy(target / name, binary)
            if not os.access(binary, os.X_OK) or digest(binary) != manifest["binaries"][name]:
                raise ValueError
    except (OSError, ValueError, TypeError, KeyError):
        raise Failed("missing or stale probes, run make conformance-build") from None
    return hashlib.sha256(json.dumps(manifest, sort_keys=True).encode()).hexdigest()


if __name__ == "__main__":
    import argparse
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--integration-only", action="store_true")
    try:
        build(ROOT, integration_only=parser.parse_args().integration_only)
    except Failed as error:
        parser.error(str(error))
