"""Generate contrast-tuned small icon frames from assets/brand/nyairo-icon.png."""

from pathlib import Path

import numpy as np
from PIL import Image, ImageFilter

ROOT = Path(__file__).resolve().parents[1]
SRC = ROOT / "assets" / "brand" / "nyairo-icon.png"
OUT = ROOT / "assets" / "brand" / "small"
OUT.mkdir(parents=True, exist_ok=True)


def soften_holes(img: Image.Image, radius: int) -> Image.Image:
    """Slightly expand transparent cutouts so downscaling does not close them."""
    if radius <= 0:
        return img
    r, g, b, a = img.convert("RGBA").split()
    a2 = a.filter(ImageFilter.MinFilter(radius * 2 + 1))
    return Image.merge("RGBA", (r, g, b, a2))


def sharpen_alpha(img: Image.Image, knee: float) -> Image.Image:
    """Stretch alpha around edge coverage thresholds to keep small details crisp."""
    r, g, b, a = img.convert("RGBA").split()
    arr = np.asarray(a, dtype=np.float32) / 255.0
    lo, hi = knee, 1.0 - knee
    arr = np.clip((arr - lo) / max(hi - lo, 1e-6), 0.0, 1.0)
    out = Image.fromarray((arr * 255).astype(np.uint8), mode="L")
    return Image.merge("RGBA", (r, g, b, out))


def build(src: Image.Image, target: int, erode: int, knee: float) -> Image.Image:
    work = soften_holes(src, erode)

    w0, h0 = work.size
    inner = int(round(target * 0.94))
    scale = min(inner / w0, inner / h0)
    w = max(1, int(round(w0 * scale)))
    h = max(1, int(round(h0 * scale)))

    scaled = work.resize((w, h), Image.LANCZOS)
    scaled = sharpen_alpha(scaled, knee)

    canvas = Image.new("RGBA", (target, target), (0, 0, 0, 0))
    canvas.paste(scaled, ((target - w) // 2, (target - h) // 2), scaled)
    return canvas


def hole_ratio(img: Image.Image) -> float:
    a = np.asarray(img.split()[3])
    return float((a < 40).sum()) / a.size


def main():
    src = Image.open(SRC).convert("RGBA")
    print("Source:", src.size)

    plan = [
        (16, 2, 0.40),
        (20, 2, 0.38),
        (24, 1, 0.34),
        (32, 1, 0.30),
    ]
    for size, erode, knee in plan:
        img = build(src, size, erode, knee)
        img.save(OUT / f"icon-{size}.png")
        print(f"  {size:>3}px  erode={erode} knee={knee}  transparent={hole_ratio(img):.1%}")


if __name__ == "__main__":
    main()
