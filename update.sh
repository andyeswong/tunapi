#!/usr/bin/env bash
# tunapi-update — pull latest release from GitHub and hot-swap the binary
# Usage:
#   bash update.sh               # update to latest release
#   bash update.sh v1.0.0        # update to specific tag
#   bash update.sh --dry-run     # show what would happen, no changes

set -euo pipefail

REPO="andyeswong/tunapi"
BINARY_NAME="tunapi-linux-amd64"
INSTALL_PATH="/usr/local/bin/tunapi"
SERVICE_NAME="tunapi"
API="https://api.github.com/repos/${REPO}"
DOWNLOAD_BASE="https://github.com/${REPO}/releases/download"

# ── args ────────────────────────────────────────────────────────────────────
TARGET_TAG=""
DRY_RUN=false
for arg in "$@"; do
  case "$arg" in
    --dry-run) DRY_RUN=true ;;
    v*)        TARGET_TAG="$arg" ;;
  esac
done

# ── helpers ──────────────────────────────────────────────────────────────────
info()  { echo "[tunapi-update] $*"; }
die()   { echo "[tunapi-update] ERROR: $*" >&2; exit 1; }

require() {
  for cmd in "$@"; do
    command -v "$cmd" >/dev/null 2>&1 || die "required command not found: $cmd"
  done
}

require curl systemctl

# ── resolve tag ──────────────────────────────────────────────────────────────
if [[ -z "$TARGET_TAG" ]]; then
  info "Fetching latest release..."
  TARGET_TAG=$(curl -fsSL "${API}/releases/latest" | grep '"tag_name"' | head -1 | sed 's/.*"tag_name": *"\([^"]*\)".*/\1/')
  [[ -n "$TARGET_TAG" ]] || die "Could not determine latest release tag"
fi

info "Target: ${TARGET_TAG}"

# ── current version check ────────────────────────────────────────────────────
CURRENT_VERSION="unknown"
if [[ -f "$INSTALL_PATH" ]]; then
  # binary doesn't embed version, compare against running tag via journal or skip
  CURRENT_SIZE=$(stat -c%s "$INSTALL_PATH" 2>/dev/null || echo 0)
  info "Current binary: ${INSTALL_PATH} (${CURRENT_SIZE} bytes)"
fi

# ── dry run ──────────────────────────────────────────────────────────────────
if $DRY_RUN; then
  info "DRY RUN — would download: ${DOWNLOAD_BASE}/${TARGET_TAG}/${BINARY_NAME}"
  info "DRY RUN — would replace: ${INSTALL_PATH}"
  info "DRY RUN — would restart: ${SERVICE_NAME}"
  exit 0
fi

# ── must be root ─────────────────────────────────────────────────────────────
[[ "$(id -u)" -eq 0 ]] || die "must run as root (sudo bash update.sh)"

# ── download ──────────────────────────────────────────────────────────────────
DOWNLOAD_URL="${DOWNLOAD_BASE}/${TARGET_TAG}/${BINARY_NAME}"
TMP=$(mktemp /tmp/tunapi-update.XXXXXX)
trap 'rm -f "$TMP"' EXIT

info "Downloading ${DOWNLOAD_URL}..."
curl -fsSL -o "$TMP" "$DOWNLOAD_URL" || die "Download failed: ${DOWNLOAD_URL}"
chmod +x "$TMP"

NEW_SIZE=$(stat -c%s "$TMP")
[[ "$NEW_SIZE" -gt 1000000 ]] || die "Downloaded binary looks too small (${NEW_SIZE} bytes) — aborting"

# ── backup ────────────────────────────────────────────────────────────────────
BAK="${INSTALL_PATH}.bak"
if [[ -f "$INSTALL_PATH" ]]; then
  info "Backing up ${INSTALL_PATH} → ${BAK}"
  cp "$INSTALL_PATH" "$BAK"
fi

# ── swap ─────────────────────────────────────────────────────────────────────
info "Installing ${INSTALL_PATH}..."
mv "$TMP" "$INSTALL_PATH"
trap - EXIT

# ── restart ──────────────────────────────────────────────────────────────────
info "Restarting ${SERVICE_NAME}..."
systemctl restart "$SERVICE_NAME"
sleep 2

if systemctl is-active --quiet "$SERVICE_NAME"; then
  info "Service is active."
else
  info "Service failed to start — rolling back..."
  [[ -f "$BAK" ]] && mv "$BAK" "$INSTALL_PATH"
  systemctl restart "$SERVICE_NAME"
  die "Rollback complete. Check: journalctl -u ${SERVICE_NAME} -n 50"
fi

# ── health check ─────────────────────────────────────────────────────────────
PORT=$(systemctl show -p Environment "$SERVICE_NAME" 2>/dev/null | grep -o 'TUNAPI_PORT=[^ ]*' | cut -d= -f2)
PORT="${PORT:-8443}"
sleep 1
if curl -fs "http://localhost:${PORT}/health" >/dev/null 2>&1; then
  info "Health check passed."
else
  info "WARNING: /health not responding on port ${PORT} — service may still be starting"
fi

info "Done. ${TARGET_TAG} deployed."
info "Rollback: cp ${BAK} ${INSTALL_PATH} && systemctl restart ${SERVICE_NAME}"
