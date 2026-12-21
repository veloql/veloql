#!/bin/sh
# Install VeloQL from its GitHub releases:
#
#   curl -fsSL https://veloql.github.io/install.sh | sh
#
# veloql.github.io serves this file from github.com/veloql/veloql (the site
# workflow copies it on every change to main).
#
# Options, as environment variables or arguments after `sh -s --`:
#   VELOQL_VERSION      a release tag such as v0.1.0 (default: the latest)
#   VELOQL_INSTALL_DIR  where to put the binary (default: ~/.local/bin)
#
# The archive is checked against the release's checksums.txt. Files fetched
# with curl are not quarantined on macOS, so Gatekeeper does not stop the
# binary; it needs no Apple notarization.
set -eu

main() {
	version=${VELOQL_VERSION:-${1:-latest}}
	dir=${VELOQL_INSTALL_DIR:-${2:-$HOME/.local/bin}}
	base=${VELOQL_DOWNLOAD_URL:-https://github.com/veloql/veloql/releases}

	case "$(uname -s)" in
	Darwin) os=darwin ;;
	Linux) os=linux ;;
	*) fail "VeloQL has release builds for macOS and Linux only; see the README to build from source" ;;
	esac
	case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	arm64 | aarch64) arch=arm64 ;;
	*) fail "no release build for $(uname -m)" ;;
	esac
	# A shell under Rosetta reports x86_64 on Apple silicon; install the
	# native build.
	if [ "$os" = darwin ] && [ "$arch" = amd64 ] && [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || echo 0)" = 1 ]; then
		arch=arm64
	fi
	if [ "$os" = linux ]; then
		check_glibc
	fi

	need curl
	need tar
	if command -v sha256sum >/dev/null 2>&1; then
		sha() { sha256sum "$1" | cut -d' ' -f1; }
	elif command -v shasum >/dev/null 2>&1; then
		sha() { shasum -a 256 "$1" | cut -d' ' -f1; }
	else
		fail "need sha256sum or shasum to verify the download"
	fi

	if [ "$version" = latest ]; then
		url=$base/latest/download
	else
		url=$base/download/$version
	fi
	name=veloql-$os-$arch
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT INT TERM

	say "Downloading $name ($version)"
	curl -fsSL "$url/$name.tar.gz" -o "$tmp/$name.tar.gz" || fail "could not download $url/$name.tar.gz"
	curl -fsSL "$url/checksums.txt" -o "$tmp/checksums.txt" || fail "could not download $url/checksums.txt"
	want=$(awk -v f="$name.tar.gz" '$2 == f || $2 == "*" f { print $1 }' "$tmp/checksums.txt")
	[ -n "$want" ] || fail "checksums.txt does not list $name.tar.gz"
	[ "$(sha "$tmp/$name.tar.gz")" = "$want" ] || fail "checksum mismatch for $name.tar.gz; not installing"

	tar -xzf "$tmp/$name.tar.gz" -C "$tmp"
	mkdir -p "$dir"
	install_binary "$tmp/$name/veloql" "$dir/veloql"
	if [ "$os" = darwin ]; then
		# Not set by curl; cleared in case the file passed through something
		# that sets it.
		xattr -d com.apple.quarantine "$dir/veloql" 2>/dev/null || true
	fi

	say "Installed veloql to $dir/veloql"
	case ":$PATH:" in
	*":$dir:"*) say "Run: veloql" ;;
	*)
		say "$dir is not on your PATH. Add it, then open a new terminal and run veloql:"
		case "$(basename "${SHELL:-sh}")" in
		zsh) say "  echo 'export PATH=\"$dir:\$PATH\"' >> ~/.zshrc" ;;
		bash) say "  echo 'export PATH=\"$dir:\$PATH\"' >> ~/.bashrc" ;;
		fish) say "  fish_add_path $dir" ;;
		*) say "  echo 'export PATH=\"$dir:\$PATH\"' >> ~/.profile" ;;
		esac
		;;
	esac
}

# install_binary replaces dst atomically, so a running copy keeps working.
install_binary() {
	cp "$1" "$2.new" 2>/dev/null || fail "cannot write to $(dirname "$2"); set VELOQL_INSTALL_DIR to a directory you own"
	chmod 755 "$2.new"
	mv -f "$2.new" "$2"
}

# The embedded Neovim needs glibc 2.34 or newer.
check_glibc() {
	if ldd --version 2>&1 | grep -qi musl; then
		fail "this system uses musl; the release build needs glibc 2.34+. Build from source and set VELOQL_NVIM to a Neovim 0.12+ for this system"
	fi
	v=$(ldd --version 2>/dev/null | head -n1 | grep -o '[0-9][0-9]*\.[0-9][0-9]*$' || true)
	if [ -n "$v" ]; then
		major=${v%%.*}
		minor=${v#*.}
		if [ "$major" -lt 2 ] || { [ "$major" -eq 2 ] && [ "$minor" -lt 34 ]; }; then
			fail "glibc $v is older than 2.34, which the embedded Neovim needs"
		fi
	fi
}

need() {
	command -v "$1" >/dev/null 2>&1 || fail "need $1"
}

say() {
	printf '%s\n' "$*"
}

fail() {
	printf 'veloql install: %s\n' "$*" >&2
	exit 1
}

# Everything runs from here, so a partial download runs nothing.
main "$@"
