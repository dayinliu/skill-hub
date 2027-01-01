# skill-hub

[![CI](https://github.com/dayinliu/skill-hub/actions/workflows/ci.yml/badge.svg)](https://github.com/dayinliu/skill-hub/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

[简体中文](README.md) | English

A multi-user hosting platform for agent skill packages (a SKILL.md plus companion scripts/resources): drag-and-drop upload on the web, online preview/editing, version management and rollback, category/tag search, download statistics, favorites/ratings, and leaderboards/recommendations. Three ways to consume a package — download zip/tar.gz from the web, `git clone` (single package + full hub), or a one-command CLI install into your local skills directory.

> Design documents live in [`docs/`](docs/): market research · prototype · architecture · technology choices.

## Introduction

skill-hub serves both skill authors and agent users:

- **Authors** register, drag-and-drop upload a package (zip/tgz) on the web, edit SKILL.md online and save it as a new version, and can roll back to any historical version;
- **Users** search by category/tag/keyword, preview files on the web, or fetch packages via git / a one-line CLI command;
- **The platform** only hosts and distributes — it **never executes** package content (see [Security Model](#security-model)).

## Features

- Web UI: drag-and-drop upload, online preview/editing, version management and rollback, category/tag search, download statistics, favorites and ratings, leaderboards and recommendations, light/dark responsive theme;
- Multi-user system: registration/login (Argon2id password hashing), personal access tokens (PAT), my skills and my favorites;
- Private visibility: packages can be private (visible only to the owner and admins); the hub mirror contains public packages only;
- Admin console: user management (role/status/password reset/delete), package visibility and deletion, platform statistics;
- Read-only git gateway: per-package repositories and a `hub.git` aggregate (smart HTTP, anonymous read for public content);
- CLI: search, info, install, token and server-url management (zero third-party dependencies, Python ≥ 3.8).

## Hosted Instance & Getting Packages

Hosted instance: **[https://skillhub.dylnn.online/](https://skillhub.dylnn.online/)**

### 1. Web Download

Browse or search on the instance and download zip or tar.gz from a package's detail page; you can also download the whole-hub aggregate (public packages only) in one click.

### 2. git clone

```bash
git clone https://skillhub.dylnn.online/git/<owner>/<skill>.git   # single package (tag = version)
git clone https://skillhub.dylnn.online/git/hub.git               # full hub (skills/<owner>/<name>/…)
```

When cloning a private package, enter your username and PAT at Git's interactive prompts instead of embedding the PAT in the URL or shell history. Note: appending `?token=` to the URL does not work for git clients (the query string is replaced by the smart-HTTP service parameter); it only applies to direct curl/API calls. The platform's git service is **read-only** (uploads go through the web UI/API).

### 3. CLI Install

```bash
python cli/skillhub.py search <keyword>
python cli/skillhub.py install <owner>/<name>            # public packages need no token
SKILLHUB_TOKEN=shu_xxx python cli/skillhub.py install <owner>/<name> --dir ~/.claude/skills
```

Target directory resolution order: `--dir` > `SKILLHUB_SKILLS_DIR` > `~/.dsh/skills` > `~/.claude/skills` > `~/.skillhub/skills`.

More subcommands: `info <owner>/<name>` (details), `token set <TOKEN>`, `url set <BASE_URL>` (config stored in `~/.skillhub/config.json`, mode 0600).

## Self-Hosting

### Option 1: All-in-one docker compose (built-in HTTPS)

Use Linux with the Docker Compose plugin, Bash, curl, Git, Python 3 and a TLS certificate. Set `BOOTSTRAP_ADMIN_PASSWORD` in the server environment. The optional `BOOTSTRAP_ADMIN_USERNAME` defaults to `admin`. The deployment user needs permission to set ownership of `deploy/data` to the container user 1000:1000.

```bash
git clone https://github.com/dayinliu/skill-hub.git
cd skill-hub
mkdir -p deploy/certs    # put fullchain.pem and privkey.pem here
: "${BOOTSTRAP_ADMIN_PASSWORD:?Set the administrator password in the server environment first}"
export BOOTSTRAP_ADMIN_PASSWORD BOOTSTRAP_ADMIN_USERNAME
bash deploy/deploy.sh v0.1.0 8088
```

`deploy/deploy.sh [TAG] [WEB_PORT]` builds the images, starts the containers, waits for the health check, and runs a one-off isolated acceptance container (it never touches the production data volume).

To start manually with the same environment and skip the isolated acceptance run, use the following commands.

```bash
cd deploy
mkdir -p data && chown 1000:1000 data
TAG=v0.1.0 WEB_PORT=8088 docker compose up -d --build
```

- The certificate directory is mounted via `TLS_CERTS_DIR` (default `./certs`, must contain `fullchain.pem` and `privkey.pem`);
- `WEB_PORT` is the host HTTPS port (default 8088, forwarded to container port 443; plain-HTTP requests are redirected to HTTPS with a 301);
- `TAG` labels both images; **rolling back = switching back to the old TAG and running `up -d` again**, the `deploy/data` volume is untouched;
- Health check endpoint: `GET /api/v1/healthz`.

### Option 2: Cloud deployment (host nginx terminates TLS, `deploy/cloud/`)

Containers only listen on the host loopback address (the web container is mapped to loopback port 5190); the host nginx serves HTTPS to the public:

1. Put the administrator credentials in `deploy/cloud/admin.env` (mode 600, see [Administrator Initialization](#administrator-initialization)); the cloud compose injects it via `env_file` and fails outright if the file is missing;
2. Build and start the cloud images from the repository root on the server. To use the CI artifact, run `docker load -i images.tar.gz`, skip both build commands and set `VERSION=latest` instead of the commit hash.

   ```bash
   export VERSION="$(git rev-parse HEAD)"
   docker build -f deploy/Dockerfile -t "skillhub-app:$VERSION" .
   docker build -f deploy/Dockerfile.nginx --build-arg NGINX_CONF=deploy/cloud/nginx.conf -t "skillhub-web:$VERSION" .
   mkdir -p deploy/cloud/data && chown 1000:1000 deploy/cloud/data
   docker compose -f deploy/cloud/compose.yaml up -d
   ```

3. **Render the site template before installing it** (never install the template as-is, or server_name and certificate paths will be invalid):

```bash
sed -e 's/__DOMAIN__/hub.example.com/g' \
    -e 's/__CERT_NAME__/hub.example.com/g' \
    deploy/cloud/site.conf.template > /etc/nginx/conf.d/skillhub.conf
nginx -t && systemctl reload nginx
```

`__CERT_NAME__` must match the directory name under `/etc/letsencrypt/live/<cert-dir>/`. The host nginx forwards port 443 to port 5190 on the loopback address (exact target: see the template's proxy_pass).

### Release, Health Check & Rollback

- CI builds both images after tests pass. Only non-PR runs on main upload the images as artifacts, retained for 14 days.
- Production releases should verify image provenance and the commit (images are tagged with the Git commit SHA; the host verifies SHA-256); stop writes and back up data before every upgrade;
- If the health check fails, restore the previous image; the database is never downgraded automatically — adjacent versions must be compatible, and backup timestamps should be checked before restoring data;
- The administrator credential file (e.g. `admin.env`) must have mode 600, stays separate from the version-only `.env`, never enters the repository, images or backups, is never rewritten by release scripts, and is checked for existence and a non-empty password before any downtime action.

## Administrator Initialization

The initial administrator is **specified only via server environment variables**:

- `BOOTSTRAP_ADMIN_USERNAME`: the administrator username (default `admin`);
- `BOOTSTRAP_ADMIN_PASSWORD`: the administrator password.

Behavior:

- On **every startup** (i.e. every deployment or restart), before the server starts listening, the app synchronizes this account as the **only administrator**: it is created if missing, credentials are synced if it exists, and all other administrators are demoted; demoted accounts and accounts whose credentials changed lose their existing sessions and PATs; restarts are idempotent;
- **Registration never produces an administrator**, including the first user in an empty database — registrations are always ordinary users;
- Without a configured password, startup skips administrator synchronization. A new database has no administrator. Existing administrators keep their privileges.
- `ADMIN_PASSWORD` is a legacy alias that applies only when `BOOTSTRAP_ADMIN_PASSWORD` is unset or empty; it is **deprecated**;
- If a regular user in an existing database already occupies the administrator username, startup fails safely with guidance (change `BOOTSTRAP_ADMIN_USERNAME`, or have a DBA migrate that account) — the account is never taken over automatically.

Example of generating a strong password (placeholder — do not reuse):

```bash
# generate a random password, then write it to admin.env (mode 600) or inject it as an env var
openssl rand -base64 24
```

```dotenv
# deploy/cloud/admin.env (mode 600, kept out of the repository, images and backups)
BOOTSTRAP_ADMIN_USERNAME=admin
BOOTSTRAP_ADMIN_PASSWORD=<change-me-to-a-strong-password>
```

Docker compose deployments inject the same variables via the `BOOTSTRAP_ADMIN_USERNAME` / `BOOTSTRAP_ADMIN_PASSWORD` environment entries (see `deploy/docker-compose.yml`).

## Environment Variables

Backend (server process):

| Variable | Default | Description |
|---|---|---|
| `PORT` | `8080` | HTTP listen port |
| `DATA_DIR` | `./data` | Data directory (SQLite, packages, git mirror, download-stats salt) |
| `GIN_MODE` | `release` | Gin mode (`release`/`debug`/`test`) |
| `SKILLHUB_DEV` | empty | When non-empty, keeps Gin's default mode (local development) |
| `STATIC_DIR` | empty | When non-empty, the backend serves the built frontend directly (no nginx) |
| `BOOTSTRAP_ADMIN_USERNAME` | `admin` | Initial administrator username |
| `BOOTSTRAP_ADMIN_PASSWORD` | empty | Initial administrator password. Startup skips synchronization if neither password variable supplies a password. |
| `ADMIN_PASSWORD` | empty | Legacy alias, applies only when `BOOTSTRAP_ADMIN_PASSWORD` is unset or empty; deprecated |

Orchestration (`deploy/`):

| Variable | Default | Description |
|---|---|---|
| `TAG` / `VERSION` | `latest` / required | Image tag (compose and cloud compose); rollback = switch back and restart |
| `WEB_PORT` | `8088` | Host HTTPS port (→ container 443) |
| `TLS_CERTS_DIR` | `./certs` | TLS certificate directory, must contain `fullchain.pem` and `privkey.pem` |
| `TZ` | `Asia/Shanghai` | Container timezone |
| `GOMAXPROCS` / `GOMEMLIMIT` | `1` / `320MiB` | Resource limits in the cloud compose |

CLI & testing:

| Variable | Default | Description |
|---|---|---|
| `SKILLHUB_URL` | `https://skillhub.dylnn.online` | CLI server address (overridable via `url set`) |
| `SKILLHUB_TOKEN` | empty | CLI access token (required for private packages) |
| `SKILLHUB_SKILLS_DIR` | empty | CLI install target directory |
| `SKILLHUB_API` | `http://localhost:8080` | vite dev proxy target (injected for e2e) |
| `SKILLHUB_E2E_API_PORT` / `SKILLHUB_E2E_WEB_PORT` | `18080` / `15173` | Isolated e2e ports |

## Local Development & Testing

```bash
# backend (Go 1.26+, CI uses 1.27.x)
cd server && go run .          # :8080, data directory ./data
# frontend (Node 24)
cd web && npm run dev          # :5173, /api and /git proxied to 8080
```

Test commands (consistent with [AGENTS.md](AGENTS.md) and [docs/testing-policy.md](docs/testing-policy.md)):

```bash
(cd server && go test ./...)      # Go unit + httptest integration tests
(cd web && npm run test:unit)     # Vitest unit tests
(cd web && npm run test:e2e)      # Playwright e2e (starts the backend and vite dev automatically)
(cd cli && python -m pytest)      # CLI tests
python -m unittest discover -s tests -p 'test_*.py'
python tests/admin_gate.py unit   # Replace unit with journey, deploy or metrics to run another stage
python3 tests/smoke.py [host]   # read-only smoke check against a deployed instance
```

Convention: **every feature must ship with both unit tests and e2e tests, and all tests must pass before merging**; bug fixes start with a failing regression test. The first e2e run needs Playwright chromium; on restricted networks install it through a mirror: `$env:PLAYWRIGHT_DOWNLOAD_HOST='https://cdn.npmmirror.com/binaries/playwright'; npx playwright install chromium`.

## Directory Structure

```
.github/         CI workflows, Issue/PR templates, dependabot
docs/            design documents (market research / prototype / architecture / tech choices) & testing policy
server/          Go + Gin backend (SQLite WAL+FTS5, git smart-HTTP gateway)
web/             Vue 3 + Vite + Element Plus frontend
cli/             zero-dependency Python CLI (skillhub.py)
deploy/          Dockerfile / docker-compose / nginx / cloud release / perf scripts
scripts/         open-source export & sanitization scanner (oss_export.py)
tests/           export, deployment and load-test checks, smoke tests and deployment gates
```

## Security Model

- The platform **never executes** package content: it only hosts and distributes; runtime safety is the consumer agent's sandbox responsibility;
- Upload validation: zip-slip / path traversal / symlink rejection, 20MB size cap, hidden and junk entries stripped, executable-type files flagged;
- Credentials are injected only via environment variables: the sole source of administrator privilege is `BOOTSTRAP_ADMIN_USERNAME` / `BOOTSTRAP_ADMIN_PASSWORD` (or a mode-600 `admin.env`); passwords never land in the repository, images, backups or logs;
- Passwords are stored as Argon2id hashes; PATs are stored as SHA-256 only; sessions use HttpOnly cookies; the login endpoint is rate-limited;
- The git gateway is read-only and `hub.git` contains public packages only; private content is invisible to anonymous and unauthorized users;
- Option 1 publishes an HTTPS port. Option 2 binds the container port to loopback and serves HTTPS through nginx on the host.

## Contributing

Issues and PRs are welcome: see [CONTRIBUTING.md](CONTRIBUTING.md) for the development environment, testing requirements (every feature needs unit and e2e tests; everything green before merge), and commit message style. Please do not open public issues for security problems — use the private disclosure channel in [SECURITY.md](SECURITY.md). The community code of conduct is [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).

## License

This project is released under the [MIT License](LICENSE), Copyright (c) 2026-2027 dayinliu.
