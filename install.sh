#!/usr/bin/env bash
# Installer for hummingbird.
#
#   ./install.sh
#
# Builds the Go binary, installs it into ~/.local/bin (override with PREFIX)
# and wires the shell wrapper function into your shell rc file.
set -euo pipefail

REPO_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PREFIX="${PREFIX:-$HOME/.local}"
BIN_DIR="$PREFIX/bin"
WRAPPER="$REPO_DIR/hummingbird.sh"
SOURCE_LINE="source \"$WRAPPER\""
MARKER="# hummingbird shell integration"

# --- 1. locate the Go toolchain -------------------------------------------
if ! command -v go >/dev/null 2>&1; then
    for candidate in /opt/homebrew/bin /usr/local/go/bin /usr/local/bin; do
        if [ -x "$candidate/go" ]; then
            PATH="$candidate:$PATH"
            break
        fi
    done
fi

if ! command -v go >/dev/null 2>&1; then
    echo "error: Go is not installed. Install it first, e.g.:" >&2
    echo "         brew install go" >&2
    exit 1
fi
echo "==> Using $(go version)"

# --- 2. build --------------------------------------------------------------
echo "==> Building hummingbird"
cd "$REPO_DIR"
go build -o "$REPO_DIR/hummingbird" .

# --- 3. install the binary -------------------------------------------------
mkdir -p "$BIN_DIR"
install -m 0755 "$REPO_DIR/hummingbird" "$BIN_DIR/hummingbird"
echo "==> Installed binary to $BIN_DIR/hummingbird"

# --- 4. pick the shell rc file --------------------------------------------
case "$(basename "${SHELL:-/bin/zsh}")" in
    zsh)  RC_FILE="$HOME/.zshrc" ;;
    bash) RC_FILE="$HOME/.bashrc" ;;
    *)    RC_FILE="$HOME/.profile" ;;
esac
touch "$RC_FILE"

# --- 5. make sure BIN_DIR is on PATH --------------------------------------
PATH_LINE="export PATH=\"$BIN_DIR:\$PATH\""
if ! grep -qF "$BIN_DIR" "$RC_FILE"; then
    printf '\n%s\n%s\n' "# added by hummingbird installer" "$PATH_LINE" >> "$RC_FILE"
    echo "==> Added $BIN_DIR to PATH in $RC_FILE"
else
    echo "==> $BIN_DIR already referenced in $RC_FILE"
fi

# --- 6. source the wrapper function ---------------------------------------
if ! grep -qF "$WRAPPER" "$RC_FILE"; then
    printf '\n%s\n%s\n' "$MARKER" "$SOURCE_LINE" >> "$RC_FILE"
    echo "==> Added wrapper sourcing to $RC_FILE"
else
    echo "==> Wrapper already sourced from $RC_FILE"
fi

echo
echo "Done. Reload your shell with:"
echo "    source $RC_FILE"
echo "Then type 'hummingbird' (or 'h') to start navigating."
