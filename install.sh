#!/bin/bash

# GOWA Manager Installer Script
# Usage: curl -fsSL https://raw.githubusercontent.com/fadlee/gowa-manager/main/install.sh | bash

set -e

# Colors
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m' # No Color

# Configuration
BASE_URL="https://github.com/fadlee/gowa-manager/releases/latest/download"
INSTALL_DIR="${INSTALL_DIR:-$HOME/.local/bin}"

fail() {
    echo -e "${RED}❌ $1${NC}" >&2
    exit 1
}

echo -e "${BLUE}🚀 GOWA Manager Installer${NC}"
echo ""

# Detect OS and architecture
EXT=""

case "$(uname -s)" in
    Darwin*)    OS="macos";;
    Linux*)     OS="linux";;
    CYGWIN*|MINGW*|MSYS*) OS="windows"; EXT=".exe";;
    *)          fail "Unsupported operating system: $(uname -s)";;
esac

case "$(uname -m)" in
    x86_64|amd64)   ARCH="amd64";;
    arm64|aarch64)  ARCH="arm64";;
    *)              fail "Unsupported architecture: $(uname -m)";;
esac

ASSET="gowa-manager-${OS}-${ARCH}${EXT}"
echo -e "${BLUE}📋 Detected platform: ${OS}-${ARCH}${NC}"

# Download to a private folder next to the target: /tmp may not allow running
# the binary, and only a verified one is moved into place.
mkdir -p "$INSTALL_DIR"
TEMP_DIR=$(mktemp -d "$INSTALL_DIR/.gowa-manager.XXXXXX")
trap 'rm -rf "$TEMP_DIR"' EXIT

download() { # <file name>
    if command -v curl >/dev/null 2>&1; then
        curl -fsSL -o "$TEMP_DIR/$1" "$BASE_URL/$1"
    elif command -v wget >/dev/null 2>&1; then
        wget -q -O "$TEMP_DIR/$1" "$BASE_URL/$1"
    else
        fail "Neither curl nor wget found. Please install one of them."
    fi
}

echo -e "${BLUE}📥 Downloading ${ASSET} (latest release)...${NC}"
download "$ASSET" || fail "Download failed: $BASE_URL/$ASSET"
download checksums-go.txt || fail "Download failed: $BASE_URL/checksums-go.txt"

echo -e "${BLUE}🔒 Verifying checksum...${NC}"
EXPECTED=$(awk -v asset="$ASSET" '$2 == asset { print $1 }' "$TEMP_DIR/checksums-go.txt")
if command -v sha256sum >/dev/null 2>&1; then
    ACTUAL=$(sha256sum "$TEMP_DIR/$ASSET" | awk '{ print $1 }')
elif command -v shasum >/dev/null 2>&1; then
    ACTUAL=$(shasum -a 256 "$TEMP_DIR/$ASSET" | awk '{ print $1 }')
else
    fail "Neither sha256sum nor shasum found; cannot verify the download."
fi
if [ -z "$EXPECTED" ] || [ "$EXPECTED" != "$ACTUAL" ]; then
    fail "Checksum of ${ASSET} does not match the release. Nothing was installed."
fi

echo -e "${BLUE}🧪 Testing the binary...${NC}"
chmod +x "$TEMP_DIR/$ASSET"
VERSION=$("$TEMP_DIR/$ASSET" --version) || fail "The binary does not run on this system. Nothing was installed."

INSTALL_PATH="${INSTALL_DIR}/gowa-manager${EXT}"
mv -f "$TEMP_DIR/$ASSET" "$INSTALL_PATH"
echo -e "${GREEN}✅ Installed to: ${INSTALL_PATH}${NC}"
echo "$VERSION"

# Check if install directory is in PATH
if [[ ":$PATH:" != *":$INSTALL_DIR:"* ]]; then
    echo ""
    echo -e "${YELLOW}⚠️  Warning: ${INSTALL_DIR} is not in your PATH${NC}"
    echo -e "${YELLOW}   Add this to your shell profile (~/.bashrc, ~/.zshrc, etc.):${NC}"
    echo -e "${BLUE}   export PATH=\"${INSTALL_DIR}:\$PATH\"${NC}"
    echo ""
fi

echo ""
echo -e "${GREEN}🎉 GOWA Manager has been installed!${NC}"
echo ""
echo -e "${BLUE}Usage:${NC}"
echo -e "  ${INSTALL_DIR}/gowa-manager --data-dir \"\$HOME/gowa-data\"     # Start (keep data in a fixed folder)"
echo -e "  ${INSTALL_DIR}/gowa-manager --port 8080                       # Custom port"
echo -e "  ${INSTALL_DIR}/gowa-manager --help                            # All options"
echo ""
echo -e "${BLUE}Then open: ${GREEN}http://localhost:3000${NC} ${BLUE}(or custom port)${NC}"
echo -e "${BLUE}First start: register the first account (superadmin) with the setup token printed in the output.${NC}"
echo -e "${YELLOW}Without --data-dir, data is stored in ./data relative to the current folder.${NC}"
echo ""

if [[ ":$PATH:" == *":$INSTALL_DIR:"* ]]; then
    echo -e "${GREEN}You can now run: ${BLUE}gowa-manager${NC}"
fi
