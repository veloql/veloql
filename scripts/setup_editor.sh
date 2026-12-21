#!/bin/sh
# Provision the controlled Neovim runtime inside the repo cache. The GraphQL
# language service and formatter are built into VeloQL (internal/gql).
set -eu
cd "$(dirname "$0")/.."
cache="$PWD/.cache/neovim"
mkdir -p "$cache"
case "$(uname -s)-$(uname -m)" in
  Darwin-x86_64) archive=nvim-macos-x86_64 ;;
  Darwin-arm64) archive=nvim-macos-arm64 ;;
  Linux-x86_64) archive=nvim-linux-x86_64 ;;
  Linux-aarch64) archive=nvim-linux-arm64 ;;
  *) echo 'Neovim requires macOS or Linux' >&2; exit 1 ;;
esac
if [ ! -x "$cache/$archive/bin/nvim" ]; then
  curl -fL "https://github.com/neovim/neovim/releases/download/v0.12.6/$archive.tar.gz" -o "$cache/nvim.tar.gz"
  tar -xzf "$cache/nvim.tar.gz" -C "$cache"
fi
