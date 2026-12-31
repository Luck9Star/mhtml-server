#!/usr/bin/env bash
set -euo pipefail

VERSION="0.8.0"
BASE_URL="https://github.com/doggy8088/mhtml/releases/download/v${VERSION}"
OUT_DIR="$(cd "$(dirname "$0")/.." && pwd)/internal/mhtmlbin/bins"
mkdir -p "${OUT_DIR}"

# Pinned SHA-256 checksums for mhtml v0.8.0 release assets (.gz)
declare -A CHECKSUMS=(
  ["mhtml-linux-x64.gz"]="cfedc1ee4406dbacbb681de1d910068b5924f907e00a46536a6b6f9b05f369bc"
  ["mhtml-linux-arm64.gz"]="7a83d186a1a8b18b982536b2fe0e7dbfc9a2e0282f0ff83a49349ba53c9b0f0e"
  ["mhtml-darwin-x64.gz"]="0e812ba15bf4ffb28c6b467462f3eb6a3129885999688e75fa951083caf34f66"
  ["mhtml-darwin-arm64.gz"]="84e34a3a1e192a874a206ff6f8b16d415f0a82314364c6e483a4f6b239f7ec81"
  ["mhtml-win32-x64.exe.gz"]="1b7b38f4cd0a0832d5e6fad7876d13eee6d7654878adf779090b255359857fc2"
  ["mhtml-win32-arm64.exe.gz"]="7c57b7d20a13107dc0f492964bc7f589723fab186b3b0114681ed1c67d9c513a"
)

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  else
    echo "Error: neither sha256sum nor shasum found" >&2
    exit 1
  fi
}

fetch_asset() {
  local asset="$1"
  local expected="${CHECKSUMS[$asset]:-}"
  if [[ -z "$expected" ]]; then
    echo "Error: unknown asset '$asset'" >&2
    exit 1
  fi
  local dest="${OUT_DIR}/${asset}"
  if [[ -f "$dest" ]]; then
    local actual
    actual="$(sha256_file "$dest")"
    if [[ "$actual" == "$expected" ]]; then
      echo "OK (cached): ${asset}"
      return 0
    fi
    echo "Checksum mismatch on cached ${asset}, re-downloading..." >&2
    rm -f "$dest"
  fi
  local tmp="${dest}.tmp.$$"
  echo "Downloading ${asset}..."
  curl -fsSL --retry 3 --retry-delay 2 "${BASE_URL}/${asset}" -o "${tmp}"
  local actual
  actual="$(sha256_file "$tmp")"
  if [[ "$actual" != "$expected" ]]; then
    rm -f "$tmp"
    echo "ERROR: SHA-256 mismatch for ${asset}: expected ${expected}, got ${actual}" >&2
    exit 1
  fi
  mv "$tmp" "$dest"
  echo "OK (verified): ${asset}"
}

detect_host_asset() {
  local os arch
  os="$(uname -s | tr '[:upper:]' '[:lower:]')"
  arch="$(uname -m)"
  case "$arch" in
    x86_64|amd64) arch="x64" ;;
    aarch64|arm64) arch="arm64" ;;
    *) echo "Error: unsupported host arch: $arch" >&2; exit 1 ;;
  esac
  case "$os" in
    linux)  echo "mhtml-linux-${arch}.gz" ;;
    darwin) echo "mhtml-darwin-${arch}.gz" ;;
    mingw*|msys*|cygwin*) echo "mhtml-win32-${arch}.exe.gz" ;;
    *) echo "Error: unsupported host OS: $os" >&2; exit 1 ;;
  esac
}

if [[ $# -eq 0 ]]; then
  fetch_asset "$(detect_host_asset)"
elif [[ "$1" == "all" ]]; then
  for asset in "${!CHECKSUMS[@]}"; do
    fetch_asset "$asset"
  done
else
  for arg in "$@"; do
    case "$arg" in
      linux/amd64|linux-x64)     fetch_asset "mhtml-linux-x64.gz" ;;
      linux/arm64|linux-arm64)   fetch_asset "mhtml-linux-arm64.gz" ;;
      darwin/amd64|darwin-x64)   fetch_asset "mhtml-darwin-x64.gz" ;;
      darwin/arm64|darwin-arm64) fetch_asset "mhtml-darwin-arm64.gz" ;;
      windows/amd64|win32-x64)   fetch_asset "mhtml-win32-x64.exe.gz" ;;
      windows/arm64|win32-arm64) fetch_asset "mhtml-win32-arm64.exe.gz" ;;
      *) fetch_asset "$arg" ;;
    esac
  done
fi
