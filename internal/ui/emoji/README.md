# Twemoji sprites

The 16 PNG files in `assets/` are downscaled (72x72 to 32x32, Lanczos) copies of
graphics from the Twemoji project:

- Source: https://github.com/jdecked/twemoji (release 15.1.0, `assets/72x72`)
- Graphics by Twitter, Inc and other contributors of the Twemoji project
- License: Creative Commons Attribution 4.0 International (CC-BY 4.0),
  https://creativecommons.org/licenses/by/4.0/

The glyphs (`😀 😂 👍 ❤️ 🙏 🎉 🔥 🚀 👏 😮 😢 🤝 📎 📁 ✅ 🕒`) are the set the
messenger uses for message reactions and the composer emoji picker. They are
embedded in the binary and painted inline in message text so they render in
color on every platform, independent of the system emoji font.

Regenerate the sprites with `python3 scripts/fetch-twemoji.py` (requires
Pillow).
