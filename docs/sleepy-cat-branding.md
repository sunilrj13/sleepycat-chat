# Sleepy Cat Chat branding

- Default application artwork: sleepy gray-and-white cat leaning on a periwinkle chat bubble.
- Unread artwork: excited/winking cat with a bright unread badge.
- System tray: uses the default artwork when there are no unread messages. While unread messages exist, it alternates between the two embedded cat artworks every 750 ms. The animation stops and the default artwork is restored when unread count reaches zero.
- The tray animation ticker is created only while unread messages exist and is stopped when all messages are read or the tray shuts down.
- Gio titlebar, frontend icon, build app icon, tray PNGs, and source Windows ICO are updated.

The app data directory is intentionally unchanged so existing local message history is not stranded by a branding-only rename.
