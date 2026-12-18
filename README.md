# xverctl

[![Indexed on TensorBlock MCP Index](https://mcp-index.tensorblock.co/v1/servers/github-xver-cloud-xverctl-a5afbe4b/badge.svg)](https://www.tensorblock.co/mcp/servers/github-xver-cloud-xverctl-a5afbe4b)

[![Release](https://img.shields.io/github/v/release/xver-cloud/xverctl)](https://github.com/xver-cloud/xverctl/releases)
[![CI](https://github.com/xver-cloud/xverctl/actions/workflows/ci.yml/badge.svg)](https://github.com/xver-cloud/xverctl/actions/workflows/ci.yml)
[![Go Version](https://img.shields.io/github/go-mod/go-version/xver-cloud/xverctl)](go.mod)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![xverctl on AI Agents Listing](https://aiagentslisting.com/xverctl/badge.svg?claim=5196a09b5a55fcac5841ad00529810e6)](https://aiagentslisting.com/mcp/xverctl)

The command-line tool of [XVer Cloud](https://xver.cloud): manage Cloud Servers, Block Storage
volumes, backups, SSH keys, Reserved IPs and Object Storage with an API token, from a terminal or a
script.

```sh
xverctl auth login
xverctl project use my-project
xverctl plan list
xverctl server create --hostname web-01 --plan g-2vcpu-8gb --image ubuntu-24-04-lts --ssh-key laptop --dry-run
xverctl server create --hostname web-01 --plan g-2vcpu-8gb --image ubuntu-24-04-lts --ssh-key laptop --wait
xverctl server list -o json | jq -r '.data[].id'
```

Using an AI coding agent? In Claude Code: `claude plugin marketplace add xver-cloud/xverctl` and
`claude plugin install xver@xver`; for Cursor, VS Code, Codex and others see [AI agents](#ai-agents).

## Contents

- [Install](#install)
- [Shell completion](#shell-completion)
- [Sign in](#sign-in)
- [Profiles and projects](#profiles-and-projects)
- [Commands](#commands)
- [AI agents](#ai-agents)
- [Output](#output)
- [Exit codes](#exit-codes)
- [Environment](#environment)
- [Development](#development)
- [Releases](#releases)
- [Support and security](#support-and-security)

## Install

**macOS and Linux, script (recommended)**

```sh
curl -fsSL https://github.com/xver-cloud/xverctl/releases/latest/download/install.sh | sh
```

The script checks the SHA-256 of the download against `checksums.txt` and stops when it differs.
When [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) is installed it also
checks the signature of `checksums.txt` and stops when it does not match
(`XVERCTL_REQUIRE_COSIGN=1` makes cosign mandatory). `XVERCTL_VERSION` picks a version,
`XVERCTL_INSTALL_DIR` the folder.

The macOS binaries are not signed by Apple. The install script and Homebrew are the recommended ways
in; a binary downloaded with a web browser may be blocked by Gatekeeper.

**macOS and Linux, Homebrew**

```sh
brew install xver-cloud/tap/xverctl
```

**Windows**

```powershell
scoop bucket add xver https://github.com/xver-cloud/scoop-bucket
scoop install xver/xverctl
# winget install XVerCloud.xverctl works once the package is accepted in microsoft/winget-pkgs
```

Or download `xverctl_<version>_windows_<arch>.zip` from the
[releases page](https://github.com/xver-cloud/xverctl/releases). The Windows binaries are not
signed, so SmartScreen may warn the first time you run one ("Windows protected your PC" → More info
→ Run anyway). Check the download against `checksums.txt` first:

```powershell
(Get-FileHash .\xverctl_1.0.0_windows_amd64.zip -Algorithm SHA256).Hash.ToLower()
Select-String xverctl_1.0.0_windows_amd64.zip .\checksums.txt
```

The two hashes must be the same.

**Debian, Ubuntu, Fedora, RHEL**: `.deb` and `.rpm` packages are on the releases page. There is no
apt or yum repository yet, so updates are installed by hand.

**Go (`go install` / build from source)**

Requires Go 1.26 or newer:

```sh
go install github.com/xver-cloud/xverctl@latest
```

## Shell completion

Packages installed via Homebrew, `.deb`, and `.rpm` include shell completions automatically. If you
installed with `install.sh` or `go install`, enable completion for your shell:

**Bash** (add to `~/.bashrc`):

```sh
source <(xverctl completion bash)
```

**Zsh** (add to `~/.zshrc`, after `compinit`):

```sh
source <(xverctl completion zsh)
```

**Fish**:

```fish
xverctl completion fish > ~/.config/fish/completions/xverctl.fish
```

**PowerShell** (add to `$PROFILE`):

```powershell
xverctl completion powershell | Out-String | Invoke-Expression
```

## Sign in

```sh
xverctl auth login                      # approve a code at https://my.xver.cloud/device
echo "$TOKEN" | xverctl auth login --with-token
xverctl auth status
xverctl auth logout                     # revokes the token and removes it from this computer
```

Tokens are made in the console under **Account > API tokens**. A token is limited to the projects
and the levels (read, manage, delete) chosen when it was made; what it can really do is never more
than what you can do in the project now. A token can make narrower tokens itself: `xverctl token
create` (scopes, buckets, projects and expiry within its own; revoking it revokes them too).

- The token is kept in the system keychain (macOS Keychain, Windows Credential Manager, the Secret
  Service on Linux). When there is none, xverctl asks before it writes the token to
  `~/.config/xver/credentials/<profile>`, a file only you can read. `XVER_CREDENTIAL_STORE=file`
  skips the question.
- There is no `--token` flag, so a token never shows up in the process list or the shell history.
- In CI, do not sign in: set `XVER_TOKEN` (a read-only token is enough for most jobs).
- Which token is used: `XVER_TOKEN`, then the profile given with `--profile` or `XVER_PROFILE`,
  then the current profile.

## Profiles and projects

`~/.config/xver/config.yaml` (mode 0600, never a token) holds profiles: an API address, where the
token is kept, a default project and an output format.

```sh
xverctl auth login --profile staging --with-token < token.txt
xverctl profile list
xverctl profile use staging
xverctl project list
xverctl project use my-project          # default project of the current profile
xverctl server list -p other-project    # one command in another project
```

A token made for a single project needs no project at all. Commands that create something need
one: `--project`, `XVER_PROJECT` or `project use`.

## Commands

```
xverctl
├─ auth       login [--with-token] | logout | status
├─ profile    list | use | delete
├─ project    list | get | use
├─ server     list | get | create [--reserved-ip IP] | start | shutdown (stop) | reboot | rename | resize
│             | resize-options | delete [--keep-ip] | protect on | password
│             | apps <server> | apps update|auto|window|rollback|skip|keep       (beta)
├─ volume     list | get | create | rename | resize | attach | detach | delete
├─ backup     list --server X | get | create --server X | restore | delete | policy get|set --server X
├─ ssh-key    list | get | add --name N --file ~/.ssh/id_ed25519.pub | delete
├─ reserved-ip list | get | features | create | delete | attach | move | detach | activity   (beta)
├─ storage    show | enable | usage | cap                                         (beta)
│             bucket list | get | create [--public] | public | private | delete [--force] | cors get|set|clear
│             key config --format aws|rclone|env [--token-stdin] [--secret-file F] | list | get | delete (legacy keys)
├─ container  features | enable | list | get | deploy | update | env set|clear | redeploy | restart
│             | logs | builds | usage | delete | domain list|add|remove
├─ operation  list | get | wait
├─ audit      list
├─ token      show | create --name N [--storage read|write] [--bucket B]... [--scope S]... | list | revoke
├─ plan list · image list · pricing · balance
├─ api        <METHOD> <path> [-f k=v] [-F k=v] [--input file]
├─ mcp        [--allow-write] [--allow-delete] [--toolsets servers,volumes,...] · config [client]
├─ skill      install [--dir DIR]
├─ agents     [--json] [--full]   (same as help agents)
└─ completion bash|zsh|fish|powershell · version [--check] · help [--json] · help agents
```

Servers, volumes, SSH keys and projects can be named by ID or by name. A name that more than one
thing has is refused (exit code 2) with the list of their IDs. A Reserved IP is named by its
address, a bucket by its name, a legacy access key by its access key ID and a token by its ID or name.

### Reserved IPs and Object Storage (beta)

```sh
xverctl server delete web-01 --keep-ip --yes          # keep its IPv4 as a Reserved IP
xverctl server create --hostname web-02 --plan g-2vcpu-8gb --image ubuntu-24-04-lts --reserved-ip 203.0.113.7
xverctl reserved-ip create                            # an extra address
xverctl reserved-ip attach 203.0.113.8 --server web-02 --wait
xverctl reserved-ip move 203.0.113.8 --server web-03 --wait

xverctl storage enable
xverctl storage bucket create my-backups
(umask 077; xverctl token create --name backup --storage write --bucket my-backups -o json > backup-token.json)
(umask 077; jq -r .token backup-token.json | xverctl storage key config --token-stdin --format rclone > xver-rclone.conf)
rclone --config xver-rclone.conf copy ./backups xver:my-backups/
xverctl storage bucket public my-site                 # https://my-site.bkk1.xverstorage.com/<object>
xverctl storage bucket cors set my-site --origin https://example.com --method GET
```

A Reserved IP costs 60 THB a month, billed by the hour, while it is unassigned or attached as an
extra address, and nothing while it is a server's primary IPv4 (`server create --reserved-ip`). A
primary IPv4 cannot be moved or detached while its server lives. `attach`, `move` and `detach`
answer at once and are safe to repeat; while another one runs on the same address they fail with
`reserved_ip_busy` (exit code 8). A server that is off takes an address at once and sets it up when
it starts (`guest pending`).

Object Storage belongs to the account, not to a project. It costs 0.5 THB per GB-month from the first
byte (there is no free allowance), billed by the hour; there is no fee for data out or for requests. The S3 endpoint is
`https://bkk1.xverstorage.com` (region `bkk1`, path-style). S3 credentials come with API tokens, like
Cloudflare R2: a token with `storage:read` (`--storage read`) has a read-only S3 key, one with
`storage:manage` (`--storage write`) a read-write one, for every bucket or only those given with
`--bucket`. Revoking or expiring the token stops its S3 key. `token create` shows the token and the
Secret Access Key once; `storage key config --format aws|rclone|env` writes the S3 configuration of
the token in use (or of one read with `--token-stdin`) again at any time, since the secret is worked
out from the token. A token made before 2026-11-30 gets an S3 key when Object Storage is turned on for
it in the console; that secret is random and shown there once, so `storage key config` needs it
(`--secret-file <file>`, `--secret-stdin`, or pasted when asked in a terminal) and writes nothing
without it. `token show` says which kind of key a token has. Make buckets with xverctl: an S3 key cannot create one, so an rclone remote needs
`no_check_bucket = true` (the `rclone` format sets it). Access keys made before 2026-11-30 keep
working until deleted (`storage key list|delete`); `storage key create` is gone.

Accounts outside the beta get `reserved_ip_not_enabled` or `storage_not_available` (exit code 3).
Tokens need `reserved_ips:read|manage|delete` and `storage:read|manage|delete`.

### Container Apps

```sh
xverctl container features                                  # enabled? prices
xverctl container deploy web --image nginx --port 80 --wait # prints endpoint.url when it runs
xverctl container update web --max-scale 5 --memory 1024 --wait
xverctl container env set web --env-file .env --wait        # replaces every variable
xverctl container redeploy web --tag 1.27 --wait
xverctl container logs web --tail 100
xverctl container delete web --yes
```

A container app runs an image (or a GitHub repository built from its Dockerfile) at a public https URL,
scaled by its requests and down to zero when idle. It is billed by the vCPU-seconds, GiB-seconds and
requests it uses, with a free allowance every month. Environment variable values are write-only. The
project's owner enables Container Apps once (`xverctl container enable`); before that the commands fail
with `containers_not_enabled` (exit code 8). Tokens need `containers:read|manage|delete`.

### Marketplace apps

```sh
xverctl app list                                            # the catalog (no token needed)
xverctl app terms claude-code                               # the terms an install accepts
xverctl app install n8n --accept-terms --dry-run            # the plan and price of the new server
xverctl app install n8n --accept-terms --wait               # a new server with n8n
xverctl app install postgresql --server db-01 --remote-allow 203.0.113.10/32 --accept-terms --wait
xverctl app install vaultwarden --container --accept-terms --wait
xverctl install list
xverctl install secret <install> n8n                        # its admin password, opened here
xverctl install web <install> n8n --domain n8n.example.com --wait
xverctl install uninstall <install> --yes                   # the apps and their data; the server stays
```

The Marketplace installs apps on a new server, on a server whose XVer agent is connected, or (one app)
as a Container App; the apps cost nothing more than what they run on. Installing accepts the terms of
each app's owner: `--accept-terms` sends the version `xverctl app terms` shows, and the proof of
consent records the token. A secret is sealed on the server to a key xverctl makes for the request,
so the API never sees it. An app installed as a Container App is removed with `xverctl container
delete`. Tokens need `marketplace:read|manage|delete` (and `servers:manage` for a new
server, `containers:manage` for a Container App) and `marketplace:secrets` for secrets.

### Marketplace app updates (beta)

```sh
xverctl server apps web-01                          # apps, versions, newer releases, advisories, window, latest run
xverctl server apps update web-01 --wait            # every app with a newer release (or name apps)
xverctl server apps auto web-01 n8n on              # minor releases in the window, security releases at once
xverctl server apps window web-01 --day sun --hour 3
xverctl server apps keep web-01 <run-id>            # keep the snapshot past seven days (--off: let it go)
xverctl server apps skip web-01 <run-id>            # skip a run that waits for the window
xverctl server apps rollback web-01 <run-id>        # the whole server back to the run's snapshot
```

Every update run first takes a snapshot of the whole server, billed as a backup and deleted after
seven days unless kept. Major releases are only installed when asked. A release whose terms changed
is accepted by a person in the console (`consent_required`, with the page to open). `rollback` puts
the whole server back to the snapshot of the server's latest run: what was written since is lost.
It asks for the hostname to be typed (`--yes` skips it) and needs `servers:delete`; the rest needs
`servers:read` or `servers:manage`. Outside the beta the commands fail with `app_updates_not_enabled`
(exit code 3).

### Artifact Registry (docker login)

```sh
(umask 077; xverctl token create --name ci-push --registry-access push --registry my-app -o json > ci-token.json)
jq -r .token ci-token.json | docker login artifact.xver.cloud -u "$(jq -r .registry.username ci-token.json)" --password-stdin
docker push artifact.xver.cloud/my-app/web:1.0
```

A token with a registry permission is also a docker login of `artifact.xver.cloud`, like a Docker Hub
access token: the username is in `registry.username` (`robot$...`; keep it in single quotes in a
shell) and the token is the password. `--registry-access pull` gives `registry:read`, `push`
`registry:manage`, `delete` `registry:delete`; `--registry` limits it to some registries (repeatable),
without it every registry of the account, also those made later. Revoking or expiring the token ends
the login. The same username and token work as a registry credential of Container Apps.

### Things that cost money or delete data

- `--dry-run` checks everything and shows the price and what would be lost, without doing it.
- `delete` (every kind), `backup restore` and `server apps rollback` ask you to type the name; `server shutdown`, `reboot`
  and `resize` ask yes or no. Before asking, xverctl shows the name, ID, project, price and what
  will be lost. `--yes` skips the question.
- **Without a terminal and without `--yes`, these commands stop at once with exit code 6 and send
  nothing.**
- Deleting a server deletes every backup of it.
- A server with termination protection cannot be deleted or restored. `xverctl server protect on`
  turns it on; it can only be turned off by hand, on the server's page in the console.
- Deleting needs a token with the delete level for that kind (for example `servers:delete`).

### Operations and retries

Creating, starting, resizing and deleting run in the background and answer with an operation.
`--wait` follows it to the end (`--timeout`, default 30m); `xverctl operation wait <id>` does the
same later.

Every request that starts work carries an idempotency key, random unless you give
`--idempotency-key`. If xverctl cannot tell whether a request went through, it prints the key: run
the same command again with that key and the API finishes or returns the first result instead of
doing it twice. Pass your own key in CI (for example `"$CI_JOB_ID-web-01"`).

## AI agents

Use XVer Cloud from Claude Code, Cursor, VS Code, Codex and other AI coding agents. The agent gets an
MCP server that is **read-only unless you turn on changes**, and a skill that teaches it to use
xverctl safely.

### Claude Code: the plugin

```sh
claude plugin marketplace add xver-cloud/xverctl
claude plugin install xver@xver
```

Or in one line (Claude Code 2.1.275 or newer): `claude plugin install xver --marketplace xver-cloud/xverctl`.
Inside Claude Code: `/plugin marketplace add xver-cloud/xverctl`, then `/plugin install xver@xver`.

- It brings the MCP server and the `xverctl` skill. xverctl does not have to be installed: when it
  is missing, the plugin downloads the latest release once (checked against `checksums.txt`, and
  against its signature when cosign is installed) into `~/.cache/xver` (Windows:
  `%LOCALAPPDATA%\xver`) and refreshes it weekly.
- Sign in once with `xverctl auth login`, or paste a token into the plugin's settings:
  `/plugin configure xver@xver` → **XVer API token** (kept in your system keychain). Not signed in
  yet? Just ask for something; the server starts anyway and tells the agent how you sign in.
- Changes and deletes stay off until you turn them on in `/plugin configure xver@xver`:
  **Allow changes** (create, start, stop, resize, deploy) and **Allow deletes**. The token still
  limits what can happen.
- Already added `xverctl mcp` by hand with `claude mcp add`? Remove it (`claude mcp remove xver`)
  so the tools are not there twice.
- Update: `claude plugin marketplace update xver`. Remove: `claude plugin uninstall xver@xver`.

### Other agents

Install xverctl first ([Install](#install)), then:

| Agent | One command or one click |
|---|---|
| Claude Code, MCP server only | `claude mcp add --scope user xver -- xverctl mcp` |
| Codex | `codex mcp add xver -- xverctl mcp` |
| GitHub Copilot CLI | `copilot mcp add xver -- xverctl mcp` |
| VS Code (Copilot) | `code --add-mcp '{"name":"xver","type":"stdio","command":"xverctl","args":["mcp"]}'` or [Install in VS Code](https://vscode.dev/redirect?url=vscode%3Amcp%2Finstall%3F%257B%2522name%2522%253A%2522xver%2522%252C%2522type%2522%253A%2522stdio%2522%252C%2522command%2522%253A%2522xverctl%2522%252C%2522args%2522%253A%255B%2522mcp%2522%255D%257D) |
| Cursor | [Add to Cursor](https://cursor.com/install-mcp?name=xver&config=eyJjb21tYW5kIjoieHZlcmN0bCIsImFyZ3MiOlsibWNwIl19) or `~/.cursor/mcp.json` below |
| Windsurf, Cline, Claude Desktop, JetBrains, Roo Code, Warp and others | the JSON below |
| Zed | `"context_servers"` instead of `"mcpServers"` |
| OpenCode, Kilo Code | `"mcp": {"xver": {"type": "local", "command": ["xverctl", "mcp"], "enabled": true}}` |

```json
{"mcpServers": {"xver": {"command": "xverctl", "args": ["mcp"]}}}
```

`xverctl mcp config <client>` prints the exact command, link or settings for `claude-code`,
`claude-desktop`, `cursor`, `vscode`, `copilot`, `codex`, `windsurf`, `cline`, `zed`, `opencode`,
`kilo` or `json`, with the full path of xverctl where an app needs it (Claude Desktop does not see
the PATH of your shell). It writes nothing.

`xverctl skill install` writes `SKILL.md` (default `~/.claude/skills/xverctl`, or `--dir`, such as
`.agents/skills/xverctl` in a repository), which tells an agent to check prices with a dry run,
never to add `--yes` to a delete without a clear yes from you, and what each exit code means.

### The MCP server

`xverctl mcp` is an MCP server over stdio with the token of the profile (or `XVER_TOKEN`).

- It starts **read-only**: 24 tools to read the token, projects, plans, images, prices, credit,
  servers, volumes, backups, SSH keys, operations, Reserved IPs, Object Storage, Container Apps and the Marketplace (its catalog and installs).
- Not signed in, or the token was refused? It still starts, with one tool, `sign_in`, that tells
  the agent what you have to do (make a token, `xverctl auth login --with-token`). It never asks for
  the token in the chat. Once you have signed in, `sign_in` loads the other tools without a restart.
- `--allow-write` (or `XVER_MCP_ALLOW_WRITE=1`) adds `server_create`, `server_power`, `server_rename`, `server_resize`,
  `volume_create`, `volume_attach`, `volume_detach`, `backup_create`, `reserved_ip_attach`,
  `reserved_ip_move`, `reserved_ip_detach`, `bucket_create`, `container_deploy`, `container_update`, `container_set_env` and `container_redeploy`, for the kinds the token may manage. Create, resize and backup tools only dry-run unless called with `dry_run=false`;
  shutdown, reboot and resize need `confirm=true`.
- `--allow-delete` (or `XVER_MCP_ALLOW_DELETE=1`) adds `server_delete`, `volume_delete`, `backup_delete`, `backup_restore` and `container_delete`, only
  for the kinds the token has the delete level of. Each takes one item, its current name in
  `expect_name` and `confirm=true`; nothing is sent when the name differs.
- `--toolsets servers,catalog,...` (or `XVER_MCP_TOOLSETS`) keeps only some toolsets.
- `--allow-write` never adds delete tools and `--allow-delete` never adds write tools. No flag adds a
  tool to turn termination protection off, see a password, add an SSH key, make a token or call the
  API freely.
- Results are at most 50 items and 64 KiB. Asking you before a tool runs is up to the MCP client.

### Guide for agents

`xverctl help agents` is a short guide written for AI agents: signing in without prompts, `-o json`,
exit codes, dry runs, retries, what needs a person, how to set up the MCP server, and the prices,
token scopes and usual tasks of Reserved IPs and Object Storage. It is inside the binary and needs
no network; `--json` prints it as JSON and `--full` prints every command, flag, JSON shape and
example (the same text as the xverctl section of https://xver.cloud/llms-full.txt). Every `--help`
ends with a pointer to it. When xverctl runs under an AI agent or with its output going to a
program, an error gets one extra line pointing there; nothing else changes and xverctl sends nothing
anywhere. Give agents a token without the delete level unless they need it; a read-only token is
enough in CI:

```sh
XVER_TOKEN="$XVER_READ_TOKEN" xverctl server list -o json
```

## Output

`-o table` (default), `-o json` or `-o yaml`; `XVER_OUTPUT` or the profile can change the default.

- With `-o json` standard output holds exactly one JSON document, in the shape the API answers:
  `{"data": [...], "next_cursor": ...}` for lists, the object itself, or the error (RFC 9457
  problem) when something fails. Messages and progress go to standard error.
- `--all` fetches every page and answers with `next_cursor: null`.
- Money is always a decimal string in THB, time is RFC 3339 in UTC.
- Fields may be added in later versions; none is removed or changes type in 1.x.
- Tables have no colour when the output is not a terminal, and names are printed without control
  characters.
- `xverctl help --json` prints every command, flag, environment variable and exit code.

## Exit codes

| code | meaning |
|---|---|
| 0 | success, including a dry run that can be carried out |
| 1 | general error (5xx) |
| 2 | wrong use or invalid input (400, 422) |
| 3 | not found (404) |
| 4 | sign-in needed (401) |
| 5 | not allowed: scope, project access, KYC or e-mail (403) |
| 6 | confirmation needed: no terminal and no `--yes`, or the answer was no |
| 7 | credit or quota (402, quota and limits) |
| 8 | busy or in conflict (409) |
| 9 | timed out waiting; the operation is still running |
| 10 | too many requests (429) |

## Environment

| variable | meaning |
|---|---|
| `XVER_TOKEN` | token to use; comes before the stored one |
| `XVER_PROFILE` | profile to use |
| `XVER_PROJECT` | project ID or name |
| `XVER_API_URL` | API address (default `https://api.xver.cloud/v2`); plain `http` only for localhost |
| `XVER_OUTPUT` | `table`, `json` or `yaml` |
| `XVER_CREDENTIAL_STORE` | `file` keeps tokens in a file only you can read instead of the keychain |
| `NO_COLOR` | no colour |

xverctl never reads configuration from the current folder.

`xverctl version --check` tells you whether a newer release exists. xverctl never updates itself
and does not check on its own.

## Development

```sh
go test ./...                          # unit tests
go test ./internal/cli -update         # rewrite the help goldens and docs/llms-xverctl.md after changing commands
./scripts/sync-docs.sh ../xver.cloud   # copy docs/llms-xverctl.md to the docs site
./scripts/gen-assets.sh                # completions and schema/help.json
goreleaser release --snapshot --clean --skip=sign,sbom,notarize
sh scripts/test-install.sh             # install.sh against the snapshot in dist/
XVER_TEST_KEYCHAIN=1 go test -run TestRealKeychain ./internal/credstore   # writes and removes one keychain item
```

The API contract is pinned in `api/`: `openapi.json` is the document the API serves and
`pending.json` lists the agreed operations it does not serve yet. The tests answer only requests
that are in one of them, so a command cannot call something outside the contract. The tests here
need no server.

## Releases

A tag `v*` runs `.github/workflows/release.yml`: builds for Linux, macOS and Windows on amd64 and
arm64, `.deb` and `.rpm`, SHA-256 checksums of every file, an SBOM, a keyless cosign signature of
`checksums.txt` and build provenance. The release is made as a draft and published, as the latest,
once every file is uploaded; `install.sh` and the Claude Code plugin pick it up from there.

Then the `packages` job checks that every download URL in the Homebrew formula, the Scoop manifest
and the winget manifests GoReleaser wrote works and has the SHA-256 of `checksums.txt`, and publishes
them:

- `xver-cloud/homebrew-tap` and `xver-cloud/scoop-bucket`: a commit `xverctl <version>`, pushed with
  each repository's deploy key (secrets `HOMEBREW_TAP_DEPLOY_KEY` and `SCOOP_BUCKET_DEPLOY_KEY` of
  the `release` environment).
- `microsoft/winget-pkgs`: a pull request from the fork `xver-cloud/winget-pkgs`, opened with the
  secret `WINGET_GITHUB_TOKEN` (a person's classic token with `public_repo`; without it the job only
  warns). Microsoft's reviewers merge it.

Nothing is left to do by hand. When that job fails, "Re-run failed jobs" repeats only it. A tag with
`-` (a pre-release) is not sent to Homebrew, Scoop or winget. `.deb` and `.rpm` are attached to the
release (no package repository yet). Versions follow semver; every 1.x works with API v2.

## Support and security

- **Bugs and feature requests:** open an issue on
  [GitHub Issues](https://github.com/xver-cloud/xverctl/issues).
- **Account or cloud support:** contact [support@xver.cloud](mailto:support@xver.cloud).
- **Security vulnerabilities:** do not open a public issue; report them privately to
  [support@xver.cloud](mailto:support@xver.cloud) or via GitHub Security Advisories.
- **License:** [Apache License 2.0](LICENSE).
