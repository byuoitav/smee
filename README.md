# smee

The repo that should have been called monitoring.

Smee is BYU OIT AV's room-monitoring service. It consumes device events and Redis device state, creates and closes alerts, groups active alerts into issues in PostgreSQL, and serves the issue and maintenance APIs with a web interface.

## What it does

- Watches the event hub for device events and evaluates configured alert transitions.
- Scans Redis device state every 30 seconds for state-based alerts.
- Stores issues, alerts, incident links, and issue events in PostgreSQL.
- Exposes HTTP endpoints for active issues, maintenance windows, room information, and AV support commands.
- Integrates with ServiceNow for incident creation and updates.

## Requirements

- Go (the repository's CI currently uses Go 1.17)
- `protoc` and the pinned Go protobuf plugins only when changing `proto/av-cli.proto`
- PostgreSQL, Redis, and the event hub for a full service deployment
- Docker to build container images

## Build

The build packages the Linux amd64 service binary with the website from `website-vanilla/` into `dist/`:

```sh
make build
```

`make build` uses the Go dependencies checked into `vendor/` and the generated protobuf sources checked into `proto/`. It does not require network access or `protoc`.

The BYU Go modules used by Smee are copied into `vendor/`, so building this repo does not fetch source from other BYU repos. The copies are trimmed to the APIs Smee uses. `go.mod` and `vendor/modules.txt` retain module/version metadata; running `go mod vendor` restores upstream package contents, so review and reapply the local trims when refreshing dependencies. To regenerate protobuf files after editing the schema, run `make generate-proto` (or `./makefile.ps1 generate-proto` on Windows).

The PowerShell makefile provides the corresponding Windows workflow:

```powershell
.\makefile.ps1 deps
.\makefile.ps1 build
```

To build a local container image from the current commit or tag:

```powershell
.\makefile.ps1 image
```

Image tags follow the existing Makefile convention:

- An untagged commit uses the short commit hash and the `smee-dev` image name.
- A `vX.Y.Z-suffix` tag uses the `smee-dev` image name and that tag.
- A `vX.Y.Z` tag uses the `smee` image name and that tag.

The image is built from the default vanilla `dist/` output using the repository's `dockerfile`. `make docker` builds the image on Unix-like systems. `make deploy` builds and pushes it to GitHub Container Registry; configure `DOCKER_USERNAME` and `DOCKER_PASSWORD` first. `DOCKER_PASSWORD` must be a GitHub classic personal access token with `write:packages` access to Smee. The PowerShell equivalent is `makefile.ps1 deploy`.

## Configuration

The service is configured with command-line flags. Use `--help` to see the flags in the built binary. The main settings are:

| Flag | Purpose |
| --- | --- |
| `--port` | HTTP listen port; defaults to `8080`. |
| `--log-level` | Zap log level. Use `debug` for startup and event-stream diagnostics. |
| `--postgres-url` | PostgreSQL connection URL. PostgreSQL is required even when alert management is disabled. |
| `--redis-url` | Redis URL used for device state alert queries. |
| `--hub-url` | Event hub URL. Required when alert management is enabled. |
| `--disable-alert-manager` | Disables event and Redis state alert processing. |
| `--disable-auth` | Disables WSO2 and OPA authorization checks; intended for controlled local development. |
| `--client-id`, `--client-secret` | WSO2 client credentials. |
| `--gateway-url`, `--redirect-url` | WSO2 gateway and redirect URLs. |
| `--opa-url`, `--opa-token` | OPA authorization service settings. `--opa-url` is required unless auth is disabled. |
| `--couch-address`, `--couch-username`, `--couch-password` | CouchDB connection settings. |
| `--command-server`, `--command-token` | AV CLI command service address and token. |
| `--web-root` | Website asset directory; defaults to `/website` in the container. |

Example invocation (supply your environment's actual service URLs and credentials):

```sh
./dist/smee-linux-amd64 \
  --postgres-url 'postgres://USER:PASSWORD@HOST:5432/DB?sslmode=disable' \
  --redis-url 'redis://HOST:6379/0' \
  --hub-url 'ws://EVENT-HUB' \
  --opa-url 'https://OPA' \
  --client-id 'CLIENT_ID' \
  --client-secret 'CLIENT_SECRET' \
  --couch-address 'http://COUCHDB:5984' \
  --couch-username 'USERNAME' \
  --couch-password 'PASSWORD'
```

Avoid putting production credentials in shell history or committed files. Prefer the deployment platform's secret injection.

## HTTP endpoints

The server exposes `/debug/healthz` as a basic HTTP health endpoint. API routes are under `/api/v1` and are protected by WSO2 and OPA authorization unless `--disable-auth` is set.

- `GET /api/v1/issues` — active issues
- `GET /api/v1/maintenance` and `GET /api/v1/maintenance/:roomID` — maintenance information
- `PUT /api/v1/maintenance/:roomID` — set room maintenance information
- `GET /api/v1/rooms` — room information
- `GET /api/v1/issuetype` — ServiceNow issue types
- Issue update routes under `/api/v1/issues/:issueID`
- AV CLI command routes under `/api/v1/commands/`

The health endpoint currently returns HTTP 200 when the HTTP server can answer; it does not verify PostgreSQL, Redis, or event-stream health.

## Database migrations

PostgreSQL schema changes are in `migrations/` as ordered `.up.sql` and `.down.sql` files. The service does not run migrations on startup. Apply migrations with the deployment's PostgreSQL migration process before starting a version that requires them.

## Website

The site is implemented with plain HTML, CSS, and JavaScript in [`website-vanilla/`](website-vanilla/). To run a local preview, follow [`website-vanilla/README.md`](website-vanilla/README.md).

## Development commands

```sh
make test       # Go tests
make test-cov   # Go tests with coverage output
make lint       # golangci-lint
make clean      # remove dist/ and Go build artifacts
```

The PowerShell script supports `deps`, `build`, `image`, `deploy`, and `clean` targets. Use `.\makefile.ps1` without a target to display its usage.

## Troubleshooting

Use `--log-level debug` to see startup cache-sync progress and event-stream reconnect attempts. Issue-cache sync logs row counts and elapsed time for active issues and their related data. A startup failure is also reported with the underlying database or timeout error.

Startup restores active issues and their alerts, incidents, and event history from PostgreSQL. The cache loader batches related rows across all active issues rather than issuing four database queries for every issue. Migration `0006_add_issue_cache_indexes` adds lookup indexes that further speed this load; apply it during a suitable database maintenance window. The application works without this optional index migration, and the startup cache deadline remains two minutes as a safety limit.
