"""Build a private deployment archive. No local configuration or keys are included."""
import hashlib
import io
import tarfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
FILES = ("install.sh", "orbit.service", "orbit.sudoers", "serve-control", "orbit-magpie-key", "systemctl", "tailscale")


def main():
    binary = (ROOT / "orbit-linux-arm64").read_bytes()
    if binary[:6] != b"\x7fELF\x02\x01" or binary[18:20] != b"\xb7\x00":
        raise SystemExit("Expected an ARM64 Linux executable")
    contents = {"orbit": binary}
    for name in FILES:
        contents[name] = (HERE / name).read_bytes().replace(b"\r\n", b"\n")
    contents["SHA256SUMS"] = "".join(
        f"{hashlib.sha256(data).hexdigest()}  {name}\n" for name, data in contents.items()
    ).encode()
    target = ROOT / "Orbit-LubanCat-arm64.tar.gz"
    with tarfile.open(target, "w:gz") as archive:
        for name, data in contents.items():
            meta = tarfile.TarInfo(name)
            meta.size = len(data)
            meta.mode = 0o600
            archive.addfile(meta, io.BytesIO(data))
    with tarfile.open(target, "r:gz") as archive:
        for name, data in contents.items():
            if archive.extractfile(name).read() != data:
                raise SystemExit(f"Verification failed for {name}")
    print(hashlib.sha256(target.read_bytes()).hexdigest(), target.name)


if __name__ == "__main__":
    main()
