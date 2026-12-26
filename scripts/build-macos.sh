#!/usr/bin/env bash
set -euo pipefail

# Builds Sleepy Cat Chat.app and SleepyCatChat-v1.0.1-macOS.dmg on macOS.
# Optional env vars:
#   MACOS_ARCH=universal|arm64|amd64  (default: universal)
#   VERSION=1.0.1                     (default: 1.0.1)

if [[ "$(uname -s)" != "Darwin" ]]; then
  echo "Error: build-macos.sh must be run on macOS (Xcode Command Line Tools required for Gio/Cocoa)." >&2
  exit 1
fi

APP_NAME="Sleepy Cat Chat"
BUNDLE_ID="com.sleepycatchat.app"
VERSION="${VERSION:-1.0.1}"
MACOS_ARCH="${MACOS_ARCH:-universal}"
MIN_MACOS="12.0"

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
DIST_DIR="${ROOT_DIR}/dist/macos"
APP_DIR="${DIST_DIR}/${APP_NAME}.app"
MACOS_DIR="${APP_DIR}/Contents/MacOS"
RES_DIR="${APP_DIR}/Contents/Resources"
DMG_STAGING="${DIST_DIR}/dmg-staging"
DMG_PATH="${ROOT_DIR}/SleepyCatChat-v${VERSION}-macOS-Universal.dmg"

rm -rf "${DIST_DIR}"
mkdir -p "${MACOS_DIR}" "${RES_DIR}"

export CGO_ENABLED=1
export CGO_CFLAGS="-mmacosx-version-min=${MIN_MACOS}"
export CGO_LDFLAGS="-mmacosx-version-min=${MIN_MACOS}"

build_arch() {
  local arch="$1"
  local out="$2"
  echo "Building ${APP_NAME} for darwin/${arch}..."
  GOOS=darwin GOARCH="${arch}" go build \
    -ldflags="-s -w" \
    -trimpath \
    -o "${out}" \
    "${ROOT_DIR}/cmd/pingbox"
}

if [[ "${MACOS_ARCH}" == "universal" ]]; then
  build_arch arm64 "${DIST_DIR}/app-arm64"
  build_arch amd64 "${DIST_DIR}/app-amd64"
  lipo -create -output "${MACOS_DIR}/${APP_NAME}" "${DIST_DIR}/app-arm64" "${DIST_DIR}/app-amd64"
  rm -f "${DIST_DIR}/app-arm64" "${DIST_DIR}/app-amd64"
else
  build_arch "${MACOS_ARCH}" "${MACOS_DIR}/${APP_NAME}"
fi
chmod +x "${MACOS_DIR}/${APP_NAME}"

# Generate AppIcon.icns from build/appicon.png
if [[ -f "${ROOT_DIR}/build/appicon.png" ]] && command -v sips >/dev/null 2>&1 && command -v iconutil >/dev/null 2>&1; then
  ICONSET="${DIST_DIR}/AppIcon.iconset"
  mkdir -p "${ICONSET}"
  for size in 16 32 128 256 512; do
    sips -z "${size}" "${size}" "${ROOT_DIR}/build/appicon.png" --out "${ICONSET}/icon_${size}x${size}.png" >/dev/null
    double=$((size * 2))
    sips -z "${double}" "${double}" "${ROOT_DIR}/build/appicon.png" --out "${ICONSET}/icon_${size}x${size}@2x.png" >/dev/null
  done
  iconutil -c icns "${ICONSET}" -o "${RES_DIR}/AppIcon.icns"
  rm -rf "${ICONSET}"
fi

# Write Info.plist (includes Local Network permission prompt for macOS 15+)
cat > "${APP_DIR}/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key>
  <string>${APP_NAME}</string>
  <key>CFBundleDisplayName</key>
  <string>${APP_NAME}</string>
  <key>CFBundleIdentifier</key>
  <string>${BUNDLE_ID}</string>
  <key>CFBundleVersion</key>
  <string>${VERSION}</string>
  <key>CFBundleShortVersionString</key>
  <string>${VERSION}</string>
  <key>CFBundleExecutable</key>
  <string>${APP_NAME}</string>
  <key>CFBundleIconFile</key>
  <string>AppIcon</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>LSMinimumSystemVersion</key>
  <string>${MIN_MACOS}</string>
  <key>NSHighResolutionCapable</key>
  <true/>
  <key>NSLocalNetworkUsageDescription</key>
  <string>${APP_NAME} discovers and chats with nearby computers on your local network.</string>
  <key>NSBonjourServices</key>
  <array>
    <string>_lanmsg._udp</string>
  </array>
</dict>
</plist>
EOF

# Ad-hoc codesign so macOS runs the bundle cleanly without signature errors
if command -v codesign >/dev/null 2>&1; then
  codesign --force --deep --sign - "${APP_DIR}"
fi

echo "Built app bundle: ${APP_DIR}"

# Build drag-to-Applications DMG installer
if command -v hdiutil >/dev/null 2>&1; then
  rm -rf "${DMG_STAGING}" "${DMG_PATH}"
  mkdir -p "${DMG_STAGING}"
  cp -R "${APP_DIR}" "${DMG_STAGING}/"
  ln -s /Applications "${DMG_STAGING}/Applications"
  hdiutil create \
    -volname "${APP_NAME} v${VERSION}" \
    -srcfolder "${DMG_STAGING}" \
    -ov \
    -format UDZO \
    "${DMG_PATH}" >/dev/null
  rm -rf "${DMG_STAGING}"
  echo "Built DMG installer: ${DMG_PATH}"
fi
