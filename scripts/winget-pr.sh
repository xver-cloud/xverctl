#!/bin/sh
# Opens the pull request of one xverctl version on microsoft/winget-pkgs from the fork
# xver-cloud/winget-pkgs, with the manifests GoReleaser wrote. Running it again for the same version
# replaces the branch and keeps the pull request that is open.
#   GH_TOKEN=<token> scripts/winget-pr.sh dist/winget/manifests/x/XVerCloud/xverctl/<version>
# The token must be able to push to the fork and open pull requests on microsoft/winget-pkgs: a
# person's token (classic, public_repo), not the workflow's GITHUB_TOKEN. Whoever owns it must have
# signed the Microsoft CLA on winget-pkgs.
set -eu

die() { echo "winget-pr: $*" >&2; exit 1; }
[ $# -eq 1 ] || die "usage: scripts/winget-pr.sh <manifest folder>"
dir=${1%/}
[ -d "$dir" ] || die "$dir does not exist"
upstream=microsoft/winget-pkgs
fork=${WINGET_FORK:-xver-cloud/winget-pkgs}
id=XVerCloud.xverctl
version=$(basename "$dir")
path=manifests/x/XVerCloud/xverctl/$version
branch=$id-$version
for f in "$id.yaml" "$id.installer.yaml" "$id.locale.en-US.yaml"; do
	[ -f "$dir/$f" ] || die "$dir/$f does not exist"
	grep -q "^PackageVersion: $version\$" "$dir/$f" || die "$dir/$f is not version $version"
done

# A new package until the first version is merged.
if gh api "repos/$upstream/contents/manifests/x/XVerCloud/xverctl" >/dev/null 2>&1; then
	title="New version: $id version $version"
else
	title="New package: $id version $version"
	# While the first version waits for review, a new package pull request for another version would
	# be closed as a duplicate: open nothing, and run this again (the packages job) once it is merged.
	pending=$(gh api -X GET search/issues -f q="repo:$upstream is:pr is:open in:title \"New package: $id version\"" \
		--jq "[.items[] | select(.title != \"$title\") | .html_url] | first // empty")
	if [ -n "$pending" ]; then
		echo "::warning title=winget::$pending (the new package $id) is not merged yet, no pull request for $version; run the packages job again once it is"
		exit 0
	fi
fi

gh api -X POST "repos/$fork/merge-upstream" -f branch=master >/dev/null || die "cannot bring $fork up to date with $upstream"
base=$(gh api "repos/$upstream/git/ref/heads/master" --jq .object.sha)
base_tree=$(gh api "repos/$upstream/git/commits/$base" --jq .tree.sha)

tree_json=$(for f in "$dir"/*.yaml; do
	jq -n --arg path "$path/$(basename "$f")" --rawfile content "$f" \
		'{path: $path, mode: "100644", type: "blob", content: $content}'
done | jq -s --arg base "$base_tree" '{base_tree: $base, tree: .}')
tree=$(printf '%s' "$tree_json" | gh api -X POST "repos/$fork/git/trees" --input - --jq .sha)
commit=$(jq -n --arg msg "$title" --arg tree "$tree" --arg parent "$base" \
	'{message: $msg, tree: $tree, parents: [$parent]}' |
	gh api -X POST "repos/$fork/git/commits" --input - --jq .sha)

if gh api "repos/$fork/git/ref/heads/$branch" >/dev/null 2>&1; then
	gh api -X PATCH "repos/$fork/git/refs/heads/$branch" -f sha="$commit" -F force=true >/dev/null
else
	gh api -X POST "repos/$fork/git/refs" -f ref="refs/heads/$branch" -f sha="$commit" >/dev/null
fi

owner=${fork%%/*}
pr=$(gh api "repos/$upstream/pulls?state=open&head=$owner:$branch" --jq '.[0].html_url // empty')
if [ -n "$pr" ]; then
	echo "winget: $pr updated"
	exit 0
fi
body="Manifests of xverctl $version, the command-line tool of XVer Cloud (https://github.com/xver-cloud/xverctl/releases/tag/v$version), written by GoReleaser."
pr=$(gh api -X POST "repos/$upstream/pulls" -f title="$title" -f head="$owner:$branch" -f base=master \
	-f body="$body" --jq .html_url)
echo "winget: $pr opened"
