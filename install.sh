#!/usr/bin/env bash
# install.sh — animecli quick install for Linux & macOS
set -e

APP="animecli"
REPO_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

echo ""
echo "  ╔══════════════════════════════════╗"
echo "  ║     animecli — installer         ║"
echo "  ╚══════════════════════════════════╝"
echo ""

# ── Check Go ──────────────────────────────────────────────────────────────────
if ! command -v go &>/dev/null; then
  echo "  [!] Go not found. Install Go first:"
  echo "      https://go.dev/dl/"
  exit 1
fi
echo "  [✓] Go $(go version | awk '{print $3}') found"

# ── Check / install MPV ───────────────────────────────────────────────────────
if command -v mpv &>/dev/null; then
  echo "  [✓] MPV found: $(mpv --version | head -1)"
else
  echo "  [!] MPV not found — trying to install..."
  if command -v apt-get &>/dev/null; then
    sudo apt-get install -y mpv
  elif command -v brew &>/dev/null; then
    brew install mpv
  elif command -v pacman &>/dev/null; then
    sudo pacman -Sy --noconfirm mpv
  elif command -v dnf &>/dev/null; then
    sudo dnf install -y mpv
  else
    echo "  [!] Could not auto-install MPV."
    echo "      Install manually: https://mpv.io/installation/"
    echo "      (You can still download anime without MPV)"
  fi
fi

# ── Optional: ffmpeg (for download fallback) ──────────────────────────────────
if command -v ffmpeg &>/dev/null; then
  echo "  [✓] ffmpeg found (download support)"
else
  echo "  [i] ffmpeg not found — basic download still works via yt-dlp or HTTP"
fi

# ── Optional: yt-dlp ─────────────────────────────────────────────────────────
if command -v yt-dlp &>/dev/null; then
  echo "  [✓] yt-dlp found (best download quality)"
else
  echo "  [i] yt-dlp not found — install for best download support:"
  echo "      pip install yt-dlp  OR  brew install yt-dlp"
fi

# ── Build ─────────────────────────────────────────────────────────────────────
echo ""
echo "  [~] Building $APP..."
cd "$REPO_DIR"
go build -ldflags="-s -w" -o "$APP" .
echo "  [✓] Build successful"

# ── Install ───────────────────────────────────────────────────────────────────
INSTALL_DIR="/usr/local/bin"
if [ -w "$INSTALL_DIR" ]; then
  cp "$APP" "$INSTALL_DIR/$APP"
else
  sudo cp "$APP" "$INSTALL_DIR/$APP"
fi
chmod +x "$INSTALL_DIR/$APP"
echo "  [✓] Installed to $INSTALL_DIR/$APP"

echo ""
echo "  ╔══════════════════════════════════╗"
echo "  ║   Run:  animecli                 ║"
echo "  ╚══════════════════════════════════╝"
echo ""
