"""Hash the complete verification input and copy it to a fresh private workspace."""
import hashlib
import json
from pathlib import Path
import runpy
import shutil
import stat
import sys

ROOT = Path("/tree")
OUT = Path("/out")
INPUTS = ("api", "server", "web", "deploy", "tools", "tests", "Makefile", "stone",
          "compose.yaml", ".dockerignore", "buf.gen.yaml", "buf.yaml", "buf.lock", ".github")
SKIP = {".DS_Store", "node_modules", ".git", ".idea", "dist", "coverage",
        "test-results", "playwright-report", "__pycache__"}


def inputs(root):
    files = {}
    for name in INPUTS:
        entry = root / name
        if entry.is_symlink() or not entry.exists():
            raise ValueError(f"missing or linked input {entry}")
        for path in sorted(entry.rglob("*")) if entry.is_dir() else [entry]:
            key = path.relative_to(root)
            if set(key.parts) & SKIP:
                continue
            if path.is_symlink() or path.name.startswith(".env") or path.suffix in {".pem", ".key", ".crt"}:
                raise ValueError(f"unexpected build input {key}")
            if path.is_file():
                files[str(key)] = [stat.S_IMODE(path.stat().st_mode), hashlib.sha256(path.read_bytes()).hexdigest()]
    return files


def compare(expected, actual):
    if expected != actual:
        diff = sorted(k for k in expected.keys() | actual.keys() if expected.get(k) != actual.get(k))
        raise ValueError(f"changed protected paths {diff[:5]}")


def main(mode):
    manifest = OUT / "frozen.json"
    files = inputs(ROOT)
    if mode == "check":
        compare(json.loads(manifest.read_text()), files)
    elif mode in {"freeze", "snapshot"}:
        checks = runpy.run_path(str(ROOT / "tests/architecture/boundaries.py"))
        checks["verify"](ROOT, files, compare)
        with manifest.open("x") as output:
            json.dump(files, output, ensure_ascii=False, sort_keys=True, indent=1)
            output.write("\n")
        if mode == "freeze":
            destination = OUT / "source"
            destination.mkdir()
            for name in files:
                target = destination / name
                target.parent.mkdir(exist_ok=True, parents=True)
                shutil.copy2(ROOT / name, target)
            compare(files, inputs(destination))
    else:
        raise ValueError("expected freeze, snapshot or check")
    print("protected", len(files), hashlib.sha256(manifest.read_bytes()).hexdigest())


if __name__ == "__main__":
    main(sys.argv[1])
