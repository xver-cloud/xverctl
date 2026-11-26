#!/bin/sh
# Copies docs/llms-xverctl.md to the docs site, which publishes it in llms.txt and llms-full.txt.
# Usage: scripts/sync-docs.sh <docs site checkout>
set -eu
cd "$(dirname "$0")/.."
dest="${1:?usage: scripts/sync-docs.sh <docs site checkout>}/src/data/llms-xverctl.md"
mkdir -p "$(dirname "$dest")"
cp docs/llms-xverctl.md "$dest"
echo "Wrote $dest"
