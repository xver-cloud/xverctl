#!/bin/sh
# Installs xverctl on Linux or macOS from the GitHub releases of xver-cloud/xverctl.
#
#   curl -fsSL https://github.com/xver-cloud/xverctl/releases/latest/download/install.sh | sh
#
# It checks the SHA-256 of the archive against checksums.txt and stops when they differ. When cosign
# is installed it also checks the signature of checksums.txt (made by the release workflow) and
# stops when it does not match; XVERCTL_REQUIRE_COSIGN=1 makes that check mandatory.
#
# Settings (environment):
#   XVERCTL_VERSION        version to install, such as 1.2.0 (default: the latest release)
#   XVERCTL_INSTALL_DIR    where to put the binary (default: /usr/local/bin if writable, else ~/.local/bin)
#   XVERCTL_REQUIRE_COSIGN 1 = fail when cosign is not installed
set -eu

REPO="xver-cloud/xverctl"
IDENTITY_RE="^https://github.com/${REPO}/.github/workflows/release.yml@refs/tags/v"
ISSUER="https://token.actions.githubusercontent.com"

say() { printf '%s\n' "$*" >&2; }
die() { say "xverctl install: $*"; exit 1; }

need() { command -v "$1" >/dev/null 2>&1 || die "$1 is needed"; }

fetch() { # url file
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --proto '=https' --tlsv1.2 -o "$2" "$1"
	elif command -v wget >/dev/null 2>&1; then
		wget -q --https-only -O "$2" "$1"
	else
		die "curl or wget is needed"
	fi
}

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d' ' -f1
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | cut -d' ' -f1
	else
		die "sha256sum or shasum is needed"
	fi
}

need uname
need tar

case "$(uname -s)" in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	*) die "this script is for Linux and macOS; on Windows use winget, scoop or the zip on the releases page" ;;
esac
case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	arm64 | aarch64) arch=arm64 ;;
	*) die "no build for $(uname -m)" ;;
esac

version="${XVERCTL_VERSION:-}"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT INT TERM

if [ -z "$version" ]; then
	fetch "https://api.github.com/repos/${REPO}/releases/latest" "$tmp/latest.json"
	version="$(sed -n 's/.*"tag_name": *"v\{0,1\}\([^"]*\)".*/\1/p' "$tmp/latest.json" | head -n 1)"
	[ -n "$version" ] || die "cannot find the latest release"
fi
version="${version#v}"
case "$version" in
	*[!0-9A-Za-z.+-]*) die "unexpected version $version" ;;
esac

base="https://github.com/${REPO}/releases/download/v${version}"
archive="xverctl_${version}_${os}_${arch}.tar.gz"
say "Downloading xverctl ${version} for ${os}/${arch}..."
fetch "$base/$archive" "$tmp/$archive"
fetch "$base/checksums.txt" "$tmp/checksums.txt"

if command -v cosign >/dev/null 2>&1; then
	fetch "$base/checksums.txt.sig" "$tmp/checksums.txt.sig"
	fetch "$base/checksums.txt.pem" "$tmp/checksums.txt.pem"
	cosign verify-blob \
		--certificate "$tmp/checksums.txt.pem" \
		--signature "$tmp/checksums.txt.sig" \
		--certificate-identity-regexp "$IDENTITY_RE" \
		--certificate-oidc-issuer "$ISSUER" \
		"$tmp/checksums.txt" >/dev/null 2>&1 || die "the signature of checksums.txt does not match; not installing"
	say "Signature of checksums.txt: verified."
elif [ "${XVERCTL_REQUIRE_COSIGN:-0}" = 1 ]; then
	die "cosign is not installed and XVERCTL_REQUIRE_COSIGN=1"
else
	say "cosign is not installed: checking the checksum only (install cosign to check the signature too)."
fi

want="$(awk -v f="$archive" '$2 == f { print $1 }' "$tmp/checksums.txt")"
[ -n "$want" ] || die "$archive is not in checksums.txt"
got="$(sha256 "$tmp/$archive")"
[ "$want" = "$got" ] || die "checksum mismatch for $archive (want $want, got $got); not installing"
say "Checksum: verified."

tar -xzf "$tmp/$archive" -C "$tmp" xverctl
dir="${XVERCTL_INSTALL_DIR:-}"
if [ -z "$dir" ]; then
	if [ -w /usr/local/bin ]; then
		dir=/usr/local/bin
	else
		dir="$HOME/.local/bin"
	fi
fi
mkdir -p "$dir"
install -m 0755 "$tmp/xverctl" "$dir/xverctl" 2>/dev/null || { cp "$tmp/xverctl" "$dir/xverctl" && chmod 0755 "$dir/xverctl"; }
say "Installed $dir/xverctl"
case ":$PATH:" in
	*":$dir:"*) ;;
	*) say "Add $dir to your PATH to run xverctl." ;;
esac
"$dir/xverctl" version >&2 || true
