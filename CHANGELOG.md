# Changelog

Every 1.x works with API v2. Dates are UTC.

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
