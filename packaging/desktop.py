"""Build an unsigned native desktop kit. Never include the privileged broker."""
import hashlib
import json
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile


def package(dest, version, engine):
    if not re.fullmatch(r"[0-9A-Za-z][0-9A-Za-z.+-]*", version):
        raise ValueError("invalid build version")
    env = json.loads(subprocess.check_output(["go", "env", "-json", "GOOS", "GOARCH", "CGO_ENABLED"]))
    system = env["GOOS"]
    if system == "darwin" and env["CGO_ENABLED"] != "1":
        raise ValueError("macOS observation requires cgo")
    installer, suffix, fmt = {
        "darwin": ("install-macos.sh", "", "gztar"),
        "windows": ("install-windows.ps1", ".exe", "zip"),
    }[system]
    name = f"kmonad-device-manager-{version}-{system}-{env['GOARCH']}"
    dest.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp) / name
        (root / "bin").mkdir(parents=True)
        binary = root / "bin" / ("kmonad-device-manager" + suffix)
        digest = hashlib.sha256(engine.read_bytes()).hexdigest()
        private = root / "lib/kmonad-device-manager/engines" / digest
        private.mkdir(parents=True)
        shutil.copy2(engine, private / ("kmonad" + suffix))
        shutil.copy2(engine.parent / "LICENSE", private)
        shutil.copy2("packaging/desktop-engine.lock", private / "engine.lock")
        subprocess.run(["go", "build", "-trimpath", "-buildvcs=false", "-ldflags",
                        f"-s -w -X main.version={version} -X github.com/lukelex/kmonad-device-manager/internal/platform.engineSHA256={digest}", "-o", binary,
                        "./cmd/kmonad-device-manager"], check=True)
        for path in [installer, "LICENSE", "docs/desktop-setup.md"]:
            shutil.copy2(path, root)
        archive = Path(shutil.make_archive(str(dest / name), fmt, tmp, name))
    digest = hashlib.sha256(archive.read_bytes()).hexdigest()
    Path(str(archive) + ".sha256").write_text(f"{digest}  {archive.name}\n", encoding="ascii")
    print(archive)


if __name__ == "__main__":
    package(Path(sys.argv[1]).resolve(), sys.argv[2], Path(sys.argv[3]))
