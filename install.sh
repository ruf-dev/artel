#!/bin/sh
# Installs the artel CLI from the latest ruf-dev/artel-bin GitHub release.
# Usage: curl -fsSL https://raw.githubusercontent.com/ruf-dev/artel-bin/main/install.sh | bash
set -eu

repo="ruf-dev/artel-bin"
binary="artel"

os=$(uname -s | tr '[:upper:]' '[:lower:]')
arch=$(uname -m)
case "$arch" in
    x86_64|amd64) arch="amd64" ;;
    arm64|aarch64) arch="arm64" ;;
    *) echo "artel: unsupported architecture: $arch" >&2; exit 1 ;;
esac
case "$os" in
    darwin|linux) ;;
    *) echo "artel: unsupported OS: $os (use install.ps1 on Windows)" >&2; exit 1 ;;
esac

echo "artel: resolving latest release for ${os}/${arch}..."
url=$(curl -fsSL "https://api.github.com/repos/${repo}/releases/latest" \
    | sed -n "s/.*\"browser_download_url\": *\"\(.*_${os}_${arch}\.tar\.gz\)\".*/\1/p" \
    | head -n 1)
if [ -z "$url" ]; then
    echo "artel: no ${os}/${arch} asset in the latest release" >&2
    exit 1
fi

if [ -w /usr/local/bin ]; then
    install_dir="/usr/local/bin"
else
    install_dir="${HOME}/.local/bin"
    mkdir -p "$install_dir"
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

echo "artel: downloading $(basename "$url")..."
curl -fsSL "$url" -o "$tmp/artel.tar.gz"
tar -xzf "$tmp/artel.tar.gz" -C "$tmp" "$binary"
chmod +x "$tmp/$binary"
mv "$tmp/$binary" "$install_dir/$binary"

echo "artel: installed to ${install_dir}/${binary}"
if ! command -v "$binary" >/dev/null 2>&1; then
    echo "artel: ${install_dir} is not on your PATH — add it to your shell profile:"
    echo "  export PATH=\"${install_dir}:\$PATH\""
fi
echo "artel: next step — run 'artel login'"
