#!/usr/bin/env python3
"""Cross-build offline Windows verifier installers using Go and Python stdlib."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import struct
import subprocess
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
MAGIC = b"CONGRID-WINDOWS-V1"


def command(*args):
    return subprocess.check_output(args, cwd=ROOT, text=True).strip()


def digest(path):
    h = hashlib.sha256()
    with path.open("rb") as stream:
        for block in iter(lambda: stream.read(1 << 20), b""):
            h.update(block)
    return h.hexdigest()


def build(arch, output, version):
    commit = command("git", "rev-parse", "HEAD")
    env = dict(os.environ, CGO_ENABLED="0", GOOS="windows", GOARCH=arch)
    ldflags = (f"-s -w -X github.com/cosmos/cosmos-sdk/version.Version={version} "
               f"-X github.com/cosmos/cosmos-sdk/version.Commit={commit}")
    with tempfile.TemporaryDirectory(prefix="congrid-windows-") as work:
        stage = Path(work) / "payload"
        stage.mkdir()
        packages = {
            "content-grid-d.exe": "./cmd/content-grid-d",
            "verifierd.exe": "./offchain/verifierd",
            "verifier-gui.exe": "./cmd/verifier-gui",
        }
        for name, package in packages.items():
            print(f"Building {name} for windows/{arch}", flush=True)
            flags = ldflags + (" -H=windowsgui" if name == "verifier-gui.exe" else "")
            subprocess.run(["go", "build", "-trimpath", "-ldflags", flags,
                            "-o", str(stage / name), package], cwd=ROOT, env=env, check=True)
        shutil.copy2(ROOT / "docs/verifier-windows-zh.md", stage / "README-zh.md")
        shutil.copy2(ROOT / "docs/verifier-windows.md", stage / "README.md")
        (stage / "BUILD-INFO.json").write_text(json.dumps({
            "version": version, "source_commit": commit,
            "source_dirty": bool(command("git", "status", "--porcelain")),
            "target": f"windows/{arch}", "go": command("go", "version"),
        }, indent=2) + "\n", encoding="utf-8")
        manifest = {"version": version, "arch": arch,
                    "files": {p.name: digest(p) for p in sorted(stage.iterdir())}}
        (stage / "manifest.json").write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")
        payload = Path(work) / "payload.zip"
        with zipfile.ZipFile(payload, "w", zipfile.ZIP_DEFLATED, compresslevel=9) as archive:
            for path in sorted(stage.iterdir()):
                archive.write(path, path.name)
        setup = Path(work) / "setup.exe"
        subprocess.run(["go", "build", "-trimpath", "-ldflags", ldflags + " -H=windowsgui",
                        "-o", str(setup), "./cmd/verifier-setup"], cwd=ROOT, env=env, check=True)
        output.mkdir(parents=True, exist_ok=True)
        name = f"congrid-verifier-windows-{arch}"
        installer = output / f"{name}-setup.exe"
        temporary = output / f"{name}-setup.exe.tmp"
        with temporary.open("wb") as stream, setup.open("rb") as bootstrap, payload.open("rb") as archive:
            shutil.copyfileobj(bootstrap, stream)
            shutil.copyfileobj(archive, stream)
            stream.write(struct.pack("<Q", payload.stat().st_size))
            stream.write(MAGIC)
        temporary.replace(installer)
        portable = output / f"{name}.zip"
        shutil.copy2(payload, portable)
        for path in (installer, portable):
            path.with_suffix(path.suffix + ".sha256").write_text(
                f"{digest(path)}  {path.name}\n", encoding="ascii")
            print(f"Wrote {path} ({path.stat().st_size / (1 << 20):.1f} MiB)", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--arch", choices=("amd64", "arm64", "all"), default="amd64")
    parser.add_argument("--output", type=Path, default=ROOT / "dist/windows")
    parser.add_argument("--version", default=None)
    args = parser.parse_args()
    version = args.version or command("git", "describe", "--tags", "--always", "--dirty")
    if not version or any(c.isspace() for c in version):
        parser.error("version must be nonempty and contain no whitespace")
    for arch in (("amd64", "arm64") if args.arch == "all" else (args.arch,)):
        build(arch, args.output.resolve(), version)


if __name__ == "__main__":
    main()
