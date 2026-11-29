"""Assemble assets/icon.ico and assets/tray.png using repo-relative paths."""

import io
from pathlib import Path

from PIL import Image

ROOT = Path(__file__).resolve().parents[1]
BRAND = ROOT / "assets" / "brand"
SMALL = BRAND / "small"
ASSETS = ROOT / "assets"

SMALL_SIZES = [16, 20, 24, 32]
BIG_SIZES = [48, 64, 128, 256]


def scaled_from_source(src: Image.Image, size: int) -> Image.Image:
    w0, h0 = src.size
    inner = int(round(size * 0.94))
    s = min(inner / w0, inner / h0)
    w = max(1, int(round(w0 * s)))
    h = max(1, int(round(h0 * s)))
    im = src.resize((w, h), Image.LANCZOS)
    canvas = Image.new("RGBA", (size, size), (0, 0, 0, 0))
    canvas.paste(im, ((size - w) // 2, (size - h) // 2), im)
    return canvas


def main():
    src = Image.open(BRAND / "nyairo-icon.png").convert("RGBA")

    frames = []
    for s in SMALL_SIZES:
        p = SMALL / f"icon-{s}.png"
        im = Image.open(p).convert("RGBA")
        assert im.size == (s, s), f"Unexpected icon size for {p}: {im.size}"
        frames.append((s, im))
    for s in BIG_SIZES:
        frames.append((s, scaled_from_source(src, s)))

    frames.sort(key=lambda x: x[0])

    tray = Image.open(SMALL / "icon-32.png").convert("RGBA")
    tray.save(ASSETS / "tray.png")
    print("tray.png <- 32px tuned icon")

    blobs = []
    for size, im in frames:
        buf = io.BytesIO()
        im.save(buf, format="PNG", optimize=True)
        blobs.append((size, buf.getvalue()))

    header = bytearray()
    header += (0).to_bytes(2, "little")
    header += (1).to_bytes(2, "little")
    header += len(blobs).to_bytes(2, "little")

    offset = 6 + 16 * len(blobs)
    dir_entries = bytearray()
    for size, data in blobs:
        dim = 0 if size >= 256 else size
        dir_entries += bytes([dim, dim, 0, 0])
        dir_entries += (1).to_bytes(2, "little")
        dir_entries += (32).to_bytes(2, "little")
        dir_entries += len(data).to_bytes(4, "little")
        dir_entries += offset.to_bytes(4, "little")
        offset += len(data)

    out = bytes(header) + bytes(dir_entries) + b"".join(d for _, d in blobs)
    (ASSETS / "icon.ico").write_bytes(out)

    print(f"icon.ico  {len(out)/1024:.1f} KB  {len(blobs)} frames")


if __name__ == "__main__":
    main()
