#!/bin/bash

set -e

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
BIN_DIR="${HOME}/.local/bin"
# Machine-specific setup (hooks, permissions) lives in install.local.sh, which is not in git.
LOCAL="$SCRIPT_DIR/install.local.sh"

install_scripts() {
    mkdir -p "$BIN_DIR"
    cp "$SCRIPT_DIR/bin/cm" "$BIN_DIR/cm"
    cp "$SCRIPT_DIR/bin/claude-chat-export" "$BIN_DIR/claude-chat-export"
    chmod +x "$BIN_DIR/cm" "$BIN_DIR/claude-chat-export"

    if command -v go >/dev/null 2>&1; then
        (cd "$SCRIPT_DIR" && go build -o "$BIN_DIR/cm-ui" ./cmd/cm-ui)
        echo "  Built cm ui"
    else
        echo "  cm ui needs Go 1.26+ to build from source, or use the release download in the README"
    fi

    if ! echo "$PATH" | grep -q "$BIN_DIR"; then
        echo ""
        echo "  Add to your shell rc:"
        echo "    export PATH=\"\$HOME/.local/bin:\$PATH\""
    fi

    echo "  cm installed to $BIN_DIR"
}

load_local() {
    if [ ! -f "$LOCAL" ]; then
        echo "  $1 needs install.local.sh, which is machine-specific and not in this repo."
        exit 1
    fi
    # shellcheck source=/dev/null
    . "$LOCAL"
}

case "${1:-}" in
    --hooks)
        load_local --hooks
        echo ""
        echo "  Installing Claude Code safety hooks..."
        echo ""
        install_hooks
        ;;
    --settings)
        load_local --settings
        echo ""
        echo "  Installing hardened permissions..."
        echo ""
        install_settings
        ;;
    --all)
        load_local --all
        echo ""
        echo "  Installing cm (scripts + hooks + settings)..."
        echo ""
        install_scripts
        install_hooks
        install_settings
        ;;
    *)
        echo ""
        echo "  Installing cm..."
        echo ""
        install_scripts
        if [ -f "$LOCAL" ]; then
            echo ""
            echo "  Also available on this machine:"
            echo "    ./install.sh --hooks     Safety hooks"
            echo "    ./install.sh --settings  Hardened permissions"
            echo "    ./install.sh --all       Everything"
        fi
        ;;
esac

echo ""
echo "  Done."
echo ""
