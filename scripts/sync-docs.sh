#!/bin/sh
# Copies docs/llms-xverctl.md and SKILL.md to the docs site, which publishes them in llms.txt, llms-full.txt and /skill.md.
# Usage: scripts/sync-docs.sh <docs site checkout>
set -eu
dest="${1:?usage: scripts/sync-docs.sh <docs site checkout>}"
dest="$(cd "$dest" && pwd)"
cd "$(dirname "$0")/.."
mkdir -p "$dest/src/data"
cp docs/llms-xverctl.md "$dest/src/data/llms-xverctl.md"
cp SKILL.md "$dest/src/data/skill-xverctl.md"
echo "Wrote $dest/src/data/llms-xverctl.md and $dest/src/data/skill-xverctl.md"
