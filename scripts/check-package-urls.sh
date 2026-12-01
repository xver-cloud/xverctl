#!/bin/sh
# Checks the package files GoReleaser wrote (Homebrew formula, Scoop manifest, winget installer
# manifest) against the published release: every download URL in them must be downloadable without
# a token (so the release is no longer a draft) and its SHA-256 must be the one in checksums.txt and
# the one the file names.
#   scripts/check-package-urls.sh <checksums.txt> <package file>...
set -eu

die() { echo "check-package-urls: $*" >&2; exit 1; }
[ $# -ge 2 ] || die "usage: scripts/check-package-urls.sh <checksums.txt> <package file>..."
sums=$1
shift

if command -v sha256sum >/dev/null 2>&1; then sha() { sha256sum "$1" | cut -d' ' -f1; }
else sha() { shasum -a 256 "$1" | cut -d' ' -f1; }; fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

for f in "$@"; do
	urls=$(grep -Eo 'https://github\.com/xver-cloud/xverctl/releases/download/[^"'"'"' ]+' "$f" | sort -u)
	[ -n "$urls" ] || die "$f: no download URL"
	for u in $urls; do
		name=${u##*/}
		want=$(awk -v n="$name" '$2 == n { print $1 }' "$sums")
		[ -n "$want" ] || die "$f: $name is not in $sums"
		grep -q "$want" "$f" || die "$f: $name is not listed with its SHA-256 $want"
		if [ ! -f "$work/$name" ]; then
			curl -fsSL --retry 5 --retry-delay 10 --retry-all-errors -o "$work/$name" "$u" ||
				die "$u cannot be downloaded (is the release still a draft?)"
		fi
		got=$(sha "$work/$name")
		[ "$got" = "$want" ] || die "$u has SHA-256 $got, checksums.txt says $want"
		echo "ok $name"
	done
done
