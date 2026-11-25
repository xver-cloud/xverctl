#!/bin/sh
# Runs install.sh against the archives of a snapshot in dist/ (goreleaser release --snapshot):
# a good archive installs, a changed one is refused.
set -eu
cd "$(dirname "$0")/.."
[ -f dist/checksums.txt ] || { echo "run: goreleaser release --snapshot --clean --skip=sign,sbom,notarize" >&2; exit 1; }
version="$(sed -n 's/.*"version":"\([^"]*\)".*/\1/p' dist/metadata.json)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/bin" "$work/release"
cp dist/checksums.txt dist/*.tar.gz "$work/release/"
# A curl that serves the release from $work/release.
cat > "$work/bin/curl" <<CURL
#!/bin/sh
out=""; url=""
while [ \$# -gt 0 ]; do
	case "\$1" in -o) out="\$2"; shift ;; http*) url="\$1" ;; esac
	shift
done
cp "$work/release/\${url##*/}" "\$out"
CURL
chmod +x "$work/bin/curl"
PATH="$work/bin:/usr/bin:/bin:/usr/sbin:/sbin"
export PATH
XVERCTL_VERSION="$version" XVERCTL_INSTALL_DIR="$work/inst" sh ./install.sh
"$work/inst/xverctl" version | grep -q "$version" || { echo "FAIL: the installed binary is not $version" >&2; exit 1; }
echo "ok: installs and verifies $version"
for f in "$work"/release/*.tar.gz; do printf 'x' >> "$f"; done
rm -rf "$work/inst"
if XVERCTL_VERSION="$version" XVERCTL_INSTALL_DIR="$work/inst" sh ./install.sh 2>"$work/err"; then
	echo "FAIL: a changed archive was installed" >&2; exit 1
fi
grep -q "checksum mismatch" "$work/err" || { cat "$work/err" >&2; exit 1; }
[ ! -e "$work/inst/xverctl" ] || { echo "FAIL: binary left behind" >&2; exit 1; }
echo "ok: refuses a changed archive"
