#!/bin/sh
# Writes the files that go into every archive: shell completions and the JSON of `help --json` and `help agents --json`.
set -eu
cd "$(dirname "$0")/.."
rm -rf completions schema
mkdir -p completions schema
go build -o completions/.xverctl .
for shell in bash zsh fish powershell; do
	ext=$shell
	[ "$shell" = powershell ] && ext=ps1
	XDG_CONFIG_HOME="$(mktemp -d)" ./completions/.xverctl completion "$shell" > "completions/xverctl.$ext"
done
XDG_CONFIG_HOME="$(mktemp -d)" ./completions/.xverctl help --json > schema/help.json
XDG_CONFIG_HOME="$(mktemp -d)" ./completions/.xverctl help agents --json > schema/agents.json
rm -f completions/.xverctl
