# Changelog

Every 1.x works with API v2. Dates are UTC.

## 1.5.0 (2026-12-07)

### Added

- `xverctl mcp` now exposes 79 tools across all 13 toolsets (41 read, 29 write with `--allow-write`, 9 name-confirmed delete with `--allow-delete`), MCP Server Instructions on connect, 3 offline MCP Resources (`xver://session`, `xver://skill`, `xver://guide`), and 6 workflow MCP Prompts (`deploy-server`, `deploy-cloud-pc`, `deploy-container`, `install-marketplace-app`, `audit-account`, `setup-object-storage`).
- `xverctl server create --security-group <uuid>` (repeatable, up to 5) and MCP `server_create` (`security_group_ids`, `reserved_ip`, `backup_enabled`, `termination_protection`) attach existing security groups before first boot.
- `xverctl mcp config gemini-cli` prints the MCP configuration for Gemini CLI.

### Changed

- Updated `api/openapi.json` to match API v2 (`security_group_ids`, `server_under_review`).
- Updated `SKILL.md`, `xverctl help agents`, `docs/llms-xverctl.md`, and `.claude-plugin` metadata for GA availability of Reserved IPs, Object Storage, Marketplace Container Apps, Marketplace App Updates, and XVer Cloud PC.
- `scripts/sync-docs.sh` now syncs both `docs/llms-xverctl.md` and `SKILL.md` to the docs site.

## 1.4.2 (2026-12-03)

### Fixed

- `xverctl container update --min-scale 0` and the MCP tool `container_update` with `min_scale: 0` let
  an app sleep again when idle, including an app with a volume kept on with 1. The API refused 0 on
  update; it takes it now. Leaving the flag (or the field) out still changes nothing. The MCP tool
  dropped 0 before sending it.

### Changed

- `api/openapi.json` is the document API v2 serves now (`min_scale` of `UpdateContainerRequest` takes
  0 to 100).

## 1.4.1 (2026-12-02)

### Fixed

- `xverctl volume create|resize|rename|attach|detach|delete`, `xverctl backup create` and `xverctl backup
  policy set` work, and so do the MCP tools `volume_create`, `volume_attach`, `volume_detach`,
  `volume_delete` and `backup_create`. The API answered `method_not_allowed` until it served these
  operations; it now does them as the console does (same limits, credit check and activity page).
  `--wait` follows the operation until the volume is there or the backup is made.
- `xverctl backup policy set --weekday` takes the days the API takes: `mon`...`sun` (or a full name, or
  0-6 with 0 = Sunday), repeated or comma-separated. It sent numbers, which the API refused.
- `xverctl backup policy set --starting-at` takes `HH:MM` (that time today, Bangkok time) or an RFC 3339
  time, and sends the time the API takes. It sent `HH:MM` as it was.

### Changed

- `xverctl backup restore` and the MCP tool `backup_restore` say that the API does not restore for a
  token yet: restore from the server page in the console meanwhile.

## 1.4.0 (2026-12-02)

### Added

- `xverctl server get` and the MCP tool `server_get` explain the web desktop fields the API now returns
  for Windows servers: `desktop.available` and `desktop.reason` (whether the desktop opens in the
  browser from the console, and why not) and `rdp_internet` (false: Remote Desktop is blocked from the
  internet). Both already printed every field the API sends; the v2 document is pinned as served.
- `xverctl server create --wait` on a new Windows server also waits while it prepares its desktop in
  the browser (`desktop.state` provisioning, a few minutes), so the server is usable from the console
  when the command ends. `--wait-desktop=false` stops at the operation as before.

### Changed

- A release opens no winget pull request while the first one of the package waits for review; its
  packages job is run again once that one is merged.

## 1.3.1 (2026-12-02)

Packaging only; the command is the same as 1.3.0.

### Changed

- A release updates Homebrew (`xver-cloud/tap`) and Scoop (`xver-cloud/scoop-bucket`) by itself once
  it is published, and opens the winget pull request, after checking every download URL against
  `checksums.txt`. Nothing is published by hand any more.

## 1.3.0 (2026-12-01)

### Added

- Marketplace: `xverctl app list|get|terms|bundles|check|install` installs apps (AI agents, n8n, Open
  WebUI, databases...) on a new server, on a server you have (`--server`) or as a Container App
  (`--container`), with `--dry-run` (plan and price), `--wait` and `-o json`. Installing accepts each
  app's terms: `--accept-terms` (the version `app terms` shows) or `--terms app=text_id`; on a
  terminal it asks.
- `xverctl install list|get|wait|retry|cancel|release|dismiss|web|remote|secret|uninstall` looks after
  the installs. `install secret` reads an app's secret (its admin password): the server seals it to a
  key made for the request and xverctl opens it, so the API never sees it.
- The MCP server has a `marketplace` toolset: `marketplace_app_list`, `marketplace_app_get`,
  `install_list` and `install_get` (read only).
- New token scopes `marketplace:read|manage|delete` and `marketplace:secrets`.
- `xverctl server apps` (beta): the Marketplace apps of a server, their releases and advisories;
  `update`, `auto`, `window`, `skip`, `keep` and `rollback` of app updates.
- MCP: `server_apps` (read only), the Marketplace apps of a server and their updates.

### Changed

- `xverctl app` is the Marketplace now: it is no longer another name of `xverctl container` (use
  `xverctl container`, or `containers`).
- `api/openapi.json` is the document API v2 serves now, with `deleteBackup` and the operations of
  app updates; they left `api/pending.json`.

### Fixed

- `xverctl backup delete` works. The API answered `method_not_allowed` until it served
  `DELETE /backups/{backup_id}`.

## 1.2.1 (2026-12-01)

### Fixed

- A release is published as the latest as soon as all its files are uploaded. 1.1.4 had stayed a
  draft, so the latest release on GitHub, and with it `install.sh` and the plugin's download, was
  still 1.1.3.
- Claude Code plugin: an xverctl on PATH is used only when it is 1.2.0 or newer (older ones ignore
  the plugin's settings); otherwise the plugin keeps one checked download in `~/.cache/xver` for the
  MCP server and the agent's shell.

## 1.2.0 (2026-12-01)

### Added

- A Claude Code plugin in this repository: `claude plugin marketplace add xver-cloud/xverctl`, then
  `claude plugin install xver@xver`. It brings the MCP server and the xverctl skill, and works
  without xverctl installed: `bin/xverctl` runs the xverctl on PATH when it is 1.2.0 or newer, or downloads the latest release
  once (checked against `checksums.txt`, and its signature when cosign is installed) into
  `~/.cache/xver` (Windows: `%LOCALAPPDATA%\xver`), refreshed weekly; `bin/xverctl.cmd` does the same on Windows. Its settings
  (`/plugin configure xver@xver`): an optional API token, kept in the keychain, and **Allow
  changes** / **Allow deletes**, both off.
- `xverctl mcp` starts without a token, or with a refused one, and serves one tool, `sign_in`, that
  gives the agent the steps for the person (make a token, `xverctl auth login --with-token`, never
  paste it in the chat). Once they have signed in, `sign_in` loads the other tools and the client is
  told the list changed; no restart.
- `XVER_MCP_ALLOW_WRITE`, `XVER_MCP_ALLOW_DELETE` and `XVER_MCP_TOOLSETS`: the flags of `xverctl mcp`
  from the environment, for the settings of MCP clients. They only turn things on.
- `xverctl mcp config [client]` prints how to add the MCP server to `claude-code`,
  `claude-desktop`, `cursor` (with the one-click link), `vscode` (`code --add-mcp` and the link),
  `copilot`, `codex`, `windsurf`, `cline`, `zed`, `opencode`, `kilo` or any client (`json`), with
  the full path of xverctl where the app needs it. It writes nothing.
- The README, `xverctl help agents` and the agent guide have the install for each agent.

## 1.1.4 (2026-12-01)

### Added

- Artifact Registry access in tokens: `xverctl token create --registry-access pull|push|delete`
  gives the scope `registry:read`, `registry:manage` or `registry:delete`, and `--registry <name>`
  (repeatable) limits the token to some registries (sent as `registries` only when given; without it
  every registry of the account). Such a token is a docker login of `artifact.xver.cloud`: the
  username is `registry.username` and the token is the password. `token create` prints the username,
  the access and the `docker login` command; `token show` has `Registry` and `Docker user` lines;
  `token list` has `REGISTRY_USER` and `REGISTRY_ACCESS` columns.
- `xverctl help agents`, `SKILL.md` and the README describe the docker login of a token.

- The API contract (`api/openapi.json`) is pinned as served, with `registry` in tokens and
  `registries` in `POST /tokens`.

### Note

- A token's registry access can be given later in the console; that issues the token a new value
  (the old one stops working), so the token in your profile must be replaced then.

## 1.1.3 (2026-12-01)

### Fixed

- `xverctl storage key config` wrote a wrong Secret Access Key for a token made before 2026-11-30
  that got its S3 key later, when Object Storage was turned on for it in the console. The secret of
  such a key is random and was shown once, in the console; it cannot be worked out from the token.
  xverctl now reads `s3.secret_from_token` from `GET /v2/token`: when it is false, it writes no
  configuration until it is given the secret with `--secret-file <file>` or `--secret-stdin`, or
  pasted when asked in a terminal (no echo). Without it the command fails with `s3_secret_needed`
  (exit code 2) and says where the secret was shown, or to make a new token, whose secret xverctl can
  work out. A secret must be 40 characters, 0-9 and a-f; a token pasted by mistake is refused. When
  `secret_from_token` is true or missing nothing changes, and `--secret-file`/`--secret-stdin` are
  refused because the secret comes from the token. `--secret-stdin` cannot be used with
  `--token-stdin`.

### Changed

- `xverctl token show` has an `S3 secret` line: worked out from the token, or shown once in the
  console.
- A token made before 2026-11-30 with a storage permission and no S3 key yet: the error of
  `storage key config` says that turning Object Storage on for it in the console gives it one.
- `xverctl help agents`, `SKILL.md` and the README describe `secret_from_token` and
  `s3_secret_needed`.
- The API contract (`api/openapi.json`) is pinned as served: `s3.secret_from_token` in tokens, and
  `GET /audit-events` and `POST /servers/{server_id}/password/reveal`, which moved out of
  `api/pending.json`.

## 1.1.2 (2026-11-29)

### Added

- Container Apps: `xverctl container features|enable|list|get|deploy|update|env set|env clear|
  redeploy|restart|logs|builds|usage|delete` and `container domain list|add|remove`. `deploy`
  takes `--image` (with `--tag`, `--registry-credential`) or `--github owner/repo --branch`, the
  port, CPU, memory, scaling, command, arguments and environment (`-e`, `--env-file`); it sends an
  Idempotency-Key, and `--wait` polls until the app runs and prints its URL. Environment values are
  write-only. Tokens need `containers:read|manage|delete`.
- MCP toolset `containers`: `container_list`, `container_get`, `container_logs`; with
  `--allow-write` `container_deploy`, `container_update`, `container_set_env`, `container_redeploy`;
  with `--allow-delete` `container_delete` (expect_name and confirm).
- `xverctl token create --name N [--storage read|write] [--bucket B]... [--scope S]...
  [--expires-in-days 7|30|90|365]` makes a narrower token from the token in use (`POST /v2/tokens`).
  A token with a storage permission is also an S3 key, like a Cloudflare R2 API token: the answer
  shows the token and its S3 Access Key ID, Secret Access Key, endpoint and region, once.
  `--storage read` gives `storage:read` (read-only S3 key), `--storage write` gives `storage:manage`
  (read-write); `--bucket` limits it to some buckets.
- `xverctl token list` and `xverctl token revoke <id|name>` (asks for the name, or `--yes`): the
  tokens the token in use made. Revoking a token stops its S3 key and the tokens it made.
- `xverctl token show` shows the storage permission of the token and its S3 key (Access Key ID,
  active or not).

### Changed

- `xverctl project list` has a RESERVED_IPS column: in a project shared with you, Reserved IPs
  have a member level of their own, apart from server access. The help of `reserved-ip`, `help
  agents` and `SKILL.md` say so (`project_access_denied`, exit code 5, when it is missing). The
  pinned API document has `access.reserved_ips` in projects.
- S3 credentials come from API tokens. `xverctl storage key config --format aws|rclone|env` takes
  no access key ID any more: it writes the S3 key of the profile's token, or of a token read with
  `--token-stdin`. The Access Key ID comes from `GET /v2/token`; the secret is derived on this
  computer (HMAC-SHA256 of the token), so the configuration can be written again at any time. A
  token without an S3 key fails with exit code 5 and points to `xverctl token create --storage
  write`. The old argument is accepted only when it is the token's own key ID; `--secret-file` and
  `--secret-stdin` are gone.
- The `rclone` format keeps `no_check_bucket = true` (an S3 key cannot create buckets); the `aws`
  format notes `--endpoint-url`/`--region` for aws-cli older than 2.13; `env` sets `AWS_REGION` too.
- `xverctl storage key create` is gone: it fails with `storage_keys_moved` (exit code 2) and points
  to `xverctl token create --storage write`. `storage key list|get|delete` stay for the legacy keys
  made before 2026-11-30.
- `xverctl help agents` (text, `--json`, `--full`), `SKILL.md`, the README and the MCP tool
  `storage_key_list` describe S3 credentials from tokens; `token revoke` asks first.
- The API contract (`api/openapi.json`) has `createToken`, `listTokens`, `revokeToken`, the storage
  and `s3` fields of a token, and `createStorageKey` as gone (410) and the legacy key operations
  as deprecated.
- Object Storage has no free allowance: it costs 0.5 THB per GB-month from the first byte, billed by
  the hour on what is stored. The help of `storage`, the MCP tool `storage_get`, `xverctl help
  agents` (text, `--json` and `--full`), `SKILL.md` and the README no longer mention a free 10 GB.
- The API contract (`api/openapi.json`) is pinned without `pricing.free_gb` in the Object Storage
  answer of `GET /storage`.

## 1.1.1 (2026-11-29)

### Changed

- `xverctl help agents` (text, `--json` and `--full`) and `SKILL.md` explain Reserved IPs and Object
  Storage for AI agents: when to use them, the price, the token scopes, the usual tasks step by step
  (reserve, attach, move, keep the address on delete, create a server on a Reserved IP; enable,
  bucket, key, `storage key config --format rclone|aws`, public bucket URL, CORS) and what
  `reserved_ip_busy`, `guest pending` and the beta gates mean. `help agents --json` has a new
  `products` field.
- Reserved IP price in the help of `reserved-ip`, `server delete --keep-ip`, `server create
  --reserved-ip` and the MCP tools: 60 THB a month, billed by the hour, while unassigned or attached
  as an extra address; free while it is a server's primary IPv4.
- The API contract (`api/openapi.json`) is pinned with the Reserved IP rule of 2026-11-29.
- The help of `storage` and the MCP tools give the free 10 GB, 0.5 THB per GB-month, no fees for
  data out or requests, the transfer speed and the public bucket URL.

### Fixed

- The guides no longer tell an agent to dry-run `reserved-ip delete`, `storage bucket delete` and
  `storage key delete`, which have no `--dry-run`.
- The example idempotency key was shorter than the 16 characters xverctl accepts.

## 1.1.0 (2026-11-29)

### Added

- `xverctl reserved-ip list|get|features|create|delete|attach|move|detach|activity`: reserve public
  IPv4 addresses and move them between servers, live. `attach`, `move` and `detach` answer at once;
  `--wait` polls the address until it is done and says why it is not set up inside the server
  (`attachment.reason`, `guest pending` while the server is off). The list shows what each address
  was charged this month; `activity` lists what was done to it and its charges (beta).
- `xverctl server delete --keep-ip` keeps the server's public IPv4 as a Reserved IP of the project;
  `xverctl server create --reserved-ip` puts a new server on an unassigned one.
- `xverctl storage show|enable|usage|cap`, `storage bucket list|get|create|public|private|delete|cors`
  and `storage key list|get|create|delete|config` for Object Storage (beta).
- `storage bucket create` and `storage key create` send an Idempotency-Key, so a retry never makes
  a second bucket or key (`--idempotency-key` to choose it).
- `storage key create --format aws|rclone|env` and `storage key config <id> --format ...` print a
  ready aws-cli profile, rclone remote or environment; the secret comes only from the answer of
  `key create` or from `--secret-file` / `--secret-stdin`.
- MCP: `reserved_ips` and `storage` toolsets: `reserved_ip_list`, `reserved_ip_get`, `reserved_ip_activity`, `storage_get`,
  `bucket_list`, `storage_key_list`; with `--allow-write` `reserved_ip_attach`, `reserved_ip_move`,
  `reserved_ip_detach` and `bucket_create`.
- Exit codes for the new problem codes: the Reserved IP and storage limits exit 7, the beta gates 3,
  conflicts (`reserved_ip_busy` included) 8.

## 1.0.0 (2026-11-28)

First release: servers, volumes, backups, SSH keys, projects, plans, images, prices, credit,
operations, audit events, the MCP server and the agent guide.
