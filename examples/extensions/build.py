"""Build installable API 4 ZIPs and a separate, digest-pinned Studio profile."""

import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import tempfile
import zipfile

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
OUT = ROOT / "build" / "extensions-v4"
STUDIO = HERE.parent / "products" / "studio"


def archive(files):
    stream = io.BytesIO()
    with zipfile.ZipFile(stream, "w") as package:
        for name, data in sorted(files.items()):
            # A fixed timestamp keeps profile pins stable between identical builds.
            entry = zipfile.ZipInfo(name)
            entry.create_system = 3
            entry.external_attr = 0o100644 << 16
            package.writestr(entry, data, compress_type=zipfile.ZIP_DEFLATED)
    return stream.getvalue()


def build(path):
    manifest = json.loads(path.read_bytes())
    extension = manifest["id"]
    if extension != path.parent.name or manifest["api"] != 4:
        raise ValueError(path)
    files = {"manifest.json": path.read_bytes()}
    if "ui" in manifest:
        files["main.js"] = (path.parent / "main.js").read_bytes()
    if "backend" in manifest:
        with tempfile.TemporaryDirectory() as work:
            wasm = Path(work) / "backend.wasm"
            subprocess.run(
                ["go", "build", "-trimpath", "-buildvcs=false", "-buildmode=c-shared",
                 "-ldflags=-s -w", "-o", str(wasm), "."],
                cwd=path.parent, check=True,
                env=dict(os.environ, GOOS="wasip1", GOARCH="wasm", CGO_ENABLED="0"),
            )
            files["backend.wasm"] = wasm.read_bytes()
    return extension, archive(files)


def main():
    packages = dict(build(p) for p in sorted(HERE.glob("*/manifest.json")))
    profile = json.loads((STUDIO / "product.json").read_bytes())
    ids = ["workbench", "workspace-tabs", "foxxycode-api", "review-desk"]
    version = ">=1.0.0 <2.0.0"
    profile.update(
        id="studio-v4", extensions=ids,
        versions={name: version for name in ids},
        dependencies={"review-desk": {"foxxycode-api": version}},
        sha256={name: hashlib.sha256(packages[name]).hexdigest() for name in ids},
    )
    files = {
        "product.json": (json.dumps(profile, indent=2) + "\n").encode(),
        "assets/mark.svg": (STUDIO / "assets" / "mark.svg").read_bytes(),
        "README.md": (HERE / "README.md").read_bytes(),
    }
    for extension, body in packages.items():
        folder = "extensions" if extension in ids else "optional"
        files[f"{folder}/{extension}.zip"] = body
    for name, data in files.items():
        dest = OUT / name
        dest.parent.mkdir(parents=True, exist_ok=True)
        dest.write_bytes(data)
        print(dest.relative_to(ROOT))
    (OUT.parent / "coddy-v4-examples.zip").write_bytes(archive(files))


if __name__ == "__main__":
    main()
