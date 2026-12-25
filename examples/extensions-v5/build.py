"""Build the example ZIPs from the repository root with Python 3 and Go."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import zipfile

HERE = Path(__file__).resolve().parent
OUT = HERE.parents[1] / "build" / "extensions-v5"


def build(folder):
    manifest = json.loads((folder / "manifest.json").read_text(encoding="utf-8"))
    package = OUT / (manifest["id"] + ".zip")
    with tempfile.TemporaryDirectory() as tmp:
        wasm = Path(tmp) / "main.wasm"
        if "backend" in manifest:
            subprocess.run(
                ["go", "build", "-buildmode=c-shared", "-trimpath",
                 "-ldflags=-s -w", "-o", str(wasm), "."],
                cwd=folder, check=True,
                env=dict(os.environ, GOOS="wasip1", GOARCH="wasm", CGO_ENABLED="0"),
            )
        files = [folder / "manifest.json", *sorted(folder.glob("*.js"))]
        if wasm.exists():
            files.append(wasm)
        with zipfile.ZipFile(package, "w") as archive:
            for file in files:
                archive.writestr(zipfile.ZipInfo(file.name), file.read_bytes(),
                                 compress_type=zipfile.ZIP_DEFLATED)
    print(package)


if __name__ == "__main__":
    OUT.mkdir(parents=True, exist_ok=True)
    for manifest in sorted(HERE.glob("*/manifest.json")):
        build(manifest.parent)
