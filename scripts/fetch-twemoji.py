#!/usr/bin/env python3
"""Regenerate internal/ui/emoji/assets from the Twemoji 15.1.0 sprites.

Downloads the 72x72 graphics, downscales them to 32x32 (Lanczos) and writes
them into the embedded assets directory. Requires Pillow.
"""
import sys
import urllib.request
from pathlib import Path

from PIL import Image

BASE_URL = "https://cdn.jsdelivr.net/gh/jdecked/twemoji@15.1.0/assets/72x72"
ROOT = Path(__file__).resolve().parent.parent
CACHE_DIR = ROOT / "build" / "twemoji-cache"
OUT_DIR = ROOT / "internal" / "ui" / "emoji" / "assets"

# glyph -> twemoji file stem (codepoints, fe0f dropped like the asset names)
EMOJIS = [
    ("\U0001F600", "1f600"),  # 😀 grinning face
    ("\U0001F602", "1f602"),  # 😂 face with tears of joy
    ("\U0001F44D", "1f44d"),  # 👍 thumbs up
    ("\u2764\uFE0F", "2764"),  # ❤️ red heart
    ("\U0001F64F", "1f64f"),  # 🙏 folded hands
    ("\U0001F389", "1f389"),  # 🎉 party popper
    ("\U0001F525", "1f525"),  # 🔥 fire
    ("\U0001F680", "1f680"),  # 🚀 rocket
    ("\U0001F44F", "1f44f"),  # 👏 clapping hands
    ("\U0001F62E", "1f62e"),  # 😮 open mouth
    ("\U0001F622", "1f622"),  # 😢 crying face
    ("\U0001F91D", "1f91d"),  # 🤝 handshake
    ("\U0001F4CE", "1f4ce"),  # 📎 paperclip
    ("\U0001F4C1", "1f4c1"),  # 📁 folder
    ("\u2705", "2705"),        # ✅ check mark
    ("\U0001F552", "1f552"),  # 🕒 three o'clock
]


def main() -> int:
    CACHE_DIR.mkdir(parents=True, exist_ok=True)
    OUT_DIR.mkdir(parents=True, exist_ok=True)
    for glyph, stem in EMOJIS:
        cached = CACHE_DIR / f"{stem}.png"
        if not cached.exists():
            with urllib.request.urlopen(f"{BASE_URL}/{stem}.png", timeout=30) as resp:
                cached.write_bytes(resp.read())
        with Image.open(cached) as im:
            im = im.convert("RGBA")
            if im.size != (72, 72):
                raise SystemExit(f"{stem}: unexpected size {im.size}")
            im.resize((32, 32), Image.LANCZOS).save(OUT_DIR / f"{stem}.png", optimize=True)
        print(f"{stem}.png  {glyph}  ok")
    print(f"wrote {len(EMOJIS)} sprites to {OUT_DIR}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
