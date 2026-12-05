"""Sign a Windows release feed using the publisher's Windows user profile.

Requires Python with cryptography and pywin32. Only the public key goes in
the desktop source tree. The encrypted seed belongs to the publishing user.
"""

import argparse
import hashlib
import json
import os
import tempfile
from pathlib import Path

import win32crypt
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey


PUBLIC = Path(__file__).with_name("update-publisher.pub")
KEY = Path(os.environ["LOCALAPPDATA"]) / "NyairoReleaseSigning" / "publisher.dpapi"


def keypair():
    seed = win32crypt.CryptUnprotectData(KEY.read_bytes(), None, None, None, 1)[1]
    return Ed25519PrivateKey.from_private_bytes(seed)


def initialize():
    if not KEY.exists():
        if PUBLIC.exists():
            raise SystemExit("This release already has a public key. Use its original signing profile.")
        KEY.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        seed = Ed25519PrivateKey.generate().private_bytes_raw()
        protected = win32crypt.CryptProtectData(seed, "nyairo update publisher", None, None, None, 1)
        with KEY.open("xb") as file:
            file.write(protected)
    public = keypair().public_key().public_bytes_raw().hex()
    if not PUBLIC.exists():
        with PUBLIC.open("x", encoding="ascii", newline="\n") as file:
            file.write(public + "\n")
    if PUBLIC.read_text(encoding="ascii").strip() != public:
        raise SystemExit("Public key mismatch. Check the signing profile.")


def sign(manifest_path, installer):
    key = keypair()
    if key.public_key().public_bytes_raw().hex() != PUBLIC.read_text(encoding="ascii").strip():
        raise SystemExit("Public key mismatch. Check the signing profile.")
    raw = manifest_path.read_bytes()
    manifest = json.loads(raw)
    w = manifest["windows"]
    version = manifest["version"]
    expected_name = f"nyairo-{version}-setup.exe"
    with installer.open("rb") as file:
        digest = hashlib.file_digest(file, "sha256").hexdigest()
    if not (manifest["tag"] == f"v{version}" and w["version"] == version
            and w["filename"] == installer.name == expected_name
            and w["url"] == f"https://nyairo.com/downloads/{expected_name}"
            and w["sha256"] == digest and w["size_bytes"] == installer.stat().st_size):
        raise SystemExit("Manifest and installer do not match.")
    signature = key.sign(raw)
    key.public_key().verify(signature, raw)
    target = manifest_path.with_suffix(manifest_path.suffix + ".sig")
    with tempfile.NamedTemporaryFile(dir=target.parent, delete=False) as file:
        tmp = Path(file.name)
        file.write(signature)
    try:
        tmp.replace(target)
    finally:
        tmp.unlink(missing_ok=True)


def sign_file(target_path):
    key = keypair()
    if key.public_key().public_bytes_raw().hex() != PUBLIC.read_text(encoding="ascii").strip():
        raise SystemExit("Public key mismatch. Check the signing profile.")
    raw = target_path.read_bytes()
    signature = key.sign(raw)
    key.public_key().verify(signature, raw)
    target = target_path.with_name(target_path.name + ".sig")
    with tempfile.NamedTemporaryFile(dir=target.parent, delete=False) as file:
        tmp = Path(file.name)
        file.write(signature)
    try:
        tmp.replace(target)
    finally:
        tmp.unlink(missing_ok=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("init", help="initialize or check this publisher profile")
    release = commands.add_parser("sign", help="verify installer fields and sign the exact JSON bytes")
    release.add_argument("manifest", type=Path)
    release.add_argument("installer", type=Path)
    detached = commands.add_parser("sign-file", help="sign exact bytes of a release checksum file")
    detached.add_argument("target", type=Path)
    args = parser.parse_args()
    if args.command == "init":
        initialize()
    elif args.command == "sign":
        sign(args.manifest, args.installer)
    else:
        sign_file(args.target)
