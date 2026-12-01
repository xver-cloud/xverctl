#!/bin/sh
# Commits one package file of a published release (the Homebrew formula or the Scoop manifest from
# dist/) to its repository over SSH with that repository's deploy key. Does nothing when the file is
# already there, and never replaces a newer version.
#   DEPLOY_KEY=<private key> scripts/push-package.sh <owner/repo> <file> <path in the repository>
set -eu

die() { echo "push-package: $*" >&2; exit 1; }
[ $# -eq 3 ] || die "usage: DEPLOY_KEY=... scripts/push-package.sh <owner/repo> <file> <path in the repository>"
repo=$1
src=$2
dst=$3
[ -n "${DEPLOY_KEY:-}" ] || die "DEPLOY_KEY is not set (the deploy key secret of $repo)"
[ -f "$src" ] || die "$src does not exist"

# version "1.2.3" (formula) or "version": "1.2.3" (Scoop)
version_of() { grep -Eo '(^|[[:space:]])version "[^"]+"|"version": *"[^"]+"' "$1" | head -n 1 | sed 's/"$//; s/.*"//'; }
version=$(version_of "$src")
[ -n "$version" ] || die "$src has no version"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
(
	umask 077
	printf '%s\n' "$DEPLOY_KEY" >"$work/key"
	# github.com's host key, https://api.github.com/meta
	echo 'github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl' >"$work/known_hosts"
)
GIT_SSH_COMMAND="ssh -i $work/key -o IdentitiesOnly=yes -o IdentityAgent=none -o UserKnownHostsFile=$work/known_hosts -o StrictHostKeyChecking=yes"
export GIT_SSH_COMMAND

git clone -q --depth 1 "git@github.com:$repo.git" "$work/repo"
if [ -f "$work/repo/$dst" ]; then
	current=$(version_of "$work/repo/$dst")
	if [ -n "$current" ] && [ "$current" != "$version" ] &&
		[ "$(printf '%s\n%s\n' "$current" "$version" | sort -V | tail -n 1)" = "$current" ]; then
		echo "$repo: $dst is at $current, newer than $version; left as it is"
		exit 0
	fi
fi
mkdir -p "$(dirname "$work/repo/$dst")"
cp "$src" "$work/repo/$dst"
cd "$work/repo"
git add -- "$dst"
if git diff --cached --quiet; then
	echo "$repo: $dst is already $version"
	exit 0
fi
git -c user.name="github-actions[bot]" -c user.email="41898282+github-actions[bot]@users.noreply.github.com" \
	commit -q -m "xverctl $version"
git push -q origin HEAD
echo "$repo: $dst is now $version ($(git rev-parse --short HEAD))"
