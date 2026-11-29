# Changelog

Every 1.x works with API v2. Dates are UTC.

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
