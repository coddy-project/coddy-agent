# Docker

Run Coddy as **`coddy serve`** inside a minimal **`scratch`** image. The default image ships the embedded web UI (**`ui`** build tag), OpenAI-compatible REST (**`http`**), scheduler (**`scheduler`**), long-term memory (**`memory`**), the console (**`cli`**), the messenger gateways (**`gateway`**), the swarm relay (**`swarm`**) and the Prometheus exporter (**`metrics`**).

Related files:

- [`Dockerfile`](../../Dockerfile) - multi-stage build (**Node** UI bundle, **Go** binary, **`scratch`** runtime)
- [`docker-compose.yml`](../../docker-compose.yml) - run **`ghcr.io/coddy-project/coddy-agent`** (default **`docker compose`**)
- [`docker-compose.dev.yml`](../../docker-compose.dev.yml) - build from source, publish port **12345**, volumes
- [`.dockerignore`](../../.dockerignore) - keeps context small; never commit **`config.yaml`** with secrets
- [`examples/httpserver/docker.sh`](../../examples/httpserver/docker.sh) - automated smoke test

Published images: **[coddy-agent on GHCR](https://github.com/coddy-project/coddy-agent/pkgs/container/coddy-agent)** (`ghcr.io/coddy-project/coddy-agent`). CI builds **multi-arch** manifests (**`linux/amd64`**, **`linux/arm64`**) on SemVer tags and pushes floating aliases (**`latest`**, **`MAJOR.MINOR`**, **`MAJOR`**) when appropriate - see [`.github/workflows/docker-build-push.yaml`](../../.github/workflows/docker-build-push.yaml).

On Apple Silicon or arm64 Linux hosts, pull the image as usual; Docker selects **`arm64`** automatically, and that variant carries an **`aarch64`** binary, which CI reads out of the image before it pushes (see [Checking the platforms of the image](#checking-the-platforms-of-the-image)). To pin a platform explicitly:

```bash
docker pull --platform linux/arm64 ghcr.io/coddy-project/coddy-agent:latest
docker pull --platform linux/amd64 ghcr.io/coddy-project/coddy-agent:latest
```

General build instructions without Docker - **[docs/contributing/build.md](../contributing/build.md)**.

## Prerequisites

- **Docker** with **Compose V2** (**`docker compose`**, not only legacy **`docker-compose`**)
- A **`config.yaml`** you mount read-only into the container (start from **`config.example.yaml`**). Do not commit secrets.
- For the web UI, a browser on the machine that can reach the published host port (default **12345**)
- To build the image from the [`Dockerfile`](../../Dockerfile) (**`docker-compose.dev.yml`**, **`make check-image`**), **BuildKit**: Docker Engine **23** or newer with the **`buildx`** plugin (**`docker buildx version`** answers), which Docker's own packages and Docker Desktop carry; Debian's and Ubuntu's **`docker.io`** needs **`docker-buildx`** installed next to it. The build stages run on **`$BUILDPLATFORM`**, which only BuildKit sets, so the legacy builder stops at the first **`FROM`** with **`failed to parse platform`**

## Docker Compose

Compose is the recommended way to run the published GHCR image or a locally built one. Both files define a **single service** named **`coddy`** - no database or Redis sidecar. The process is **`coddy serve`** bound to **`0.0.0.0:12345`** inside the container; Compose maps that port to the host.

| File | When to use |
|------|-------------|
| [`docker-compose.yml`](../../docker-compose.yml) | Pull a release from GHCR (**`docker compose pull`**) - day-to-day and production-like runs without building on the host |
| [`docker-compose.dev.yml`](../../docker-compose.dev.yml) | **`build:`** from the repo [`Dockerfile`](../../Dockerfile) - hacking on Coddy, reproducing CI, or running **`examples/httpserver/docker.sh`** |

Compose V2 merges an optional **`docker-compose.override.yml`** in the same directory (git-ignored by convention) so you can pin an image tag, change ports, or add **`environment`** without editing the tracked file.

### What the `coddy` service runs

| Setting | Default compose | Dev compose |
|---------|-----------------|-------------|
| **Image** | **`${CODDY_IMAGE:-ghcr.io/coddy-project/coddy-agent:latest}`** | **`coddy-agent:${CODDY_VERSION:-dev}`** (built locally) |
| **Command** | Image **`CMD`**: **`serve -H 0.0.0.0 -P 12345`**, overridable with **`CODDY_COMMAND`** | Same |
| **Published port** | **`${CODDY_HTTP_BIND:-127.0.0.1}:${CODDY_HTTP_PORT:-12345}:12345`**: the host's loopback only | Same |
| **Working dir** | **`/workspace`** (**`CODDY_CWD`**) | Same |

**Healthcheck** - **`coddy --version`** every 5s (container "healthy" once the binary responds; HTTP readiness is separate - use **`curl /v1/models`** after **`up`**).

**Logging** - **`json-file`** driver with **`max-size: 100k`** per file to avoid unbounded log growth on long-lived hosts.

### Host paths and environment

Bind mounts (override host paths with env vars before **`up`**):

| Host (default) | Container | Variable |
|----------------|-------------|----------|
| **`./config.yaml`** | **`/home/user/.coddy/config.yaml`** (read-only) | **`CODDY_CONFIG`** |
| **`./workspace`** | **`/workspace`** | **`CODDY_CWD`** |
| **`./coddy_home`** | **`/home/user/.coddy`** | **`CODDY_HOME`** |

Fixed inside the container (set by compose **`environment`**):

| Variable | Value | Role |
|----------|-------|------|
| **`CODDY_CONFIG`** | **`/home/user/.coddy/config.yaml`** | Points the loader at the mounted file; the image alone sets **`/home/user/.coddy.yaml`**, outside the home volume |
| **`CODDY_HOME`** | **`/home/user/.coddy`** | Sessions, skills, scheduler store |
| **`CODDY_CWD`** | **`/workspace`** | Default cwd for new sessions and tool paths |

Provider keys can be injected from the host shell (optional, empty if unset):

- **`OPENAI_API_KEY`**, **`ANTHROPIC_API_KEY`**, **`DEEPSEEK_API_KEY`**

Prefer mounting secrets via config or your orchestrator; do not commit real keys.

### The container user

The image runs Coddy as an unprivileged user, uid and gid **1000**, never as root. That is the first user of most Linux desktops, so the folders Compose mounts from the current directory stay writable for you and for the container alike. When the folders belong to someone else, set **`CODDY_UID`** and **`CODDY_GID`** for Compose (the service sets **`user: "${CODDY_UID:-1000}:${CODDY_GID:-1000}"`**), or pass **`--user`** to **`docker run`**:

```bash
CODDY_UID=$(id -u) CODDY_GID=$(id -g) docker compose up -d
```

Images before this change ran as root, so a home they wrote is owned by root and the unprivileged process cannot write it. Give the folders to the user once, then start the new image:

```bash
sudo chown -R 1000:1000 coddy_home workspace
```

The image checks its health the way Compose does, by starting the binary (**`HEALTHCHECK`** **`/bin/coddy --version`**): a scratch image has no shell or HTTP client to ask the server itself.

### Compose commands

**Published image** (from repo root or any directory where you keep **`config.yaml`**, **`workspace/`**, **`coddy_home/`**):

```bash
docker compose pull
docker compose up -d
docker compose ps
docker compose logs -f coddy
curl -sS http://127.0.0.1:12345/v1/models | head
docker compose restart coddy
docker compose down
```

Pin a GHCR tag without editing YAML:

```bash
export CODDY_IMAGE=ghcr.io/coddy-project/coddy-agent:0.2.0
docker compose pull
docker compose up -d
```

Change only the host port:

```bash
export CODDY_HTTP_PORT=8080
docker compose up -d
# UI: http://127.0.0.1:8080/
```

Both files publish the port on the host's loopback only, so the API is reachable from that machine and nowhere else. Without a credential anyone who reaches the port has the whole API - provider keys, the workspace, the agent - so set **`httpserver.auth_token`** or the sign-in ([Authentication](../reference/http-api.md#authentication-optional)) before you open it to the network with **`CODDY_HTTP_BIND`**:

```bash
export CODDY_HTTP_BIND=0.0.0.0
docker compose up -d
```

**Build from source** (dev compose file):

```bash
docker compose -f docker-compose.dev.yml build coddy
docker compose -f docker-compose.dev.yml up -d --build
docker compose -f docker-compose.dev.yml logs -f coddy
docker compose -f docker-compose.dev.yml down
```

Optional build args on the dev file:

```bash
export CODDY_VERSION="$(git describe --tags --dirty 2>/dev/null || echo dev)"
export CODDY_BUILD_TAGS="http,scheduler,ui,memory,gateway"
docker compose -f docker-compose.dev.yml build coddy
```

**`CODDY_BUILD_TAGS`** must stay comma-separated with **no spaces**, matching **`go build -tags=`**. The dev file defaults to **`http,scheduler,ui,memory,gateway`** so the built image can run the messenger gateway; drop **`gateway`** to trim it. The [`Dockerfile`](../../Dockerfile) on its own builds the full set (see [What the image contains by default](#what-the-image-contains-by-default)).

### Add the messenger gateway

The bot is not a separate container or a separate command. **`coddy serve`** runs every subsystem the mounted **`config.yaml`** enables, so turning the bot on is one line in that file:

```yaml
gateways:
  telegram:
    enable: true
```

```bash
# Build from source: the dev image already includes the `gateway` tag.
export TELEGRAM_BOT_TOKEN="<bot-token>"          # or leave in $CODDY_HOME/.env
docker compose -f docker-compose.dev.yml up -d --build
docker compose -f docker-compose.dev.yml logs -f coddy   # expect: "telegram bot connected"
```

The bot and the web UI then share one session manager, so a Telegram conversation is a session you can open at **`http://localhost:12345`** and watch while it runs. **`CODDY_COMMAND`** still overrides the command line when you need different flags.

Notes:

- The **published GHCR image carries the `gateway` tag** (CI [`docker-build-push.yaml`](../../.github/workflows/docker-build-push.yaml) sets **`BUILD_TAGS=http,scheduler,ui,memory,cli,gateway,swarm,metrics,browser,desktop,computeruse`**), so **`docker-compose.yml`** with **`CODDY_COMMAND=gateway`** runs on the stock image; no custom **`CODDY_IMAGE`** is needed.
- The bot token is read from **`TELEGRAM_BOT_TOKEN`** (passed through by both compose files) or **`$CODDY_HOME/.env`**; keep it out of git.
- If your **`gateways.telegram.proxy`** points at a host-local proxy (e.g. **`socks5://127.0.0.1:7890`**), it is unreachable from inside the container - use **`host.docker.internal`** or add **`network_mode: host`** in a **`docker-compose.override.yml`**.
- Gateway mode uses no inbound port (Telegram long-polling); the mapped **`12345`** is simply unused.

### Override example

Create **`docker-compose.override.yml`** next to **`docker-compose.yml`** (Compose loads it automatically):

```yaml
services:
  coddy:
    image: ghcr.io/coddy-project/coddy-agent:0.2.0
    ports:
      - "8080:12345"
    environment:
      OPENAI_API_KEY: ${OPENAI_API_KEY}
```

Use overrides for machine-specific ports, pinned tags, or extra **`environment`** - keep secrets out of git.

### Upgrade and rollback

```bash
export CODDY_IMAGE=ghcr.io/coddy-project/coddy-agent:NEW_TAG
docker compose pull
docker compose up -d
```

Sessions and config on the host (**`./coddy_home`**, mounted **`config.yaml`**) survive image swaps. If a new binary fails health checks, inspect **`docker compose logs coddy`** and roll back **`CODDY_IMAGE`** to the previous tag.

## Quick start (Compose + web UI)

From a checkout of this repository (or any folder where you keep **`config.yaml`**, **`workspace/`**, and **`coddy_home/`**):

**1. Prepare config and directories**

```bash
cp config.example.yaml config.yaml
mkdir -p workspace coddy_home
```

Edit **`config.yaml`**: configure at least one entry under **`providers`** and **`models`**, and set **`agent.model`** to a listed model id. You can leave **`api_key`** empty and pass **`OPENAI_API_KEY`** (or **`NAME_API_KEY`** for provider **`name`**) through compose **`environment`** instead.

Optional: set **`httpserver.host`** to **`0.0.0.0`** and **`httpserver.port`** to **12345** in YAML. The container **`CMD`** already runs **`coddy serve -H 0.0.0.0 -P 12345`**, so flags apply even if **`httpserver`** is omitted from the file.

**2. Start Coddy** (published image from GHCR):

```bash
docker compose pull
docker compose up -d
```

**3. Connect with the bundled UI**

Open in a browser on the host (same machine as Docker, unless you forwarded the port):

```text
http://127.0.0.1:12345/
```

What you get:

| URL | Purpose |
|-----|---------|
| **`/`** | Embedded SPA (chat composer, sessions, tools in transcript) |
| **`/#/settings`** | Live **`config.yaml`** editor (**`GET/PUT /coddy/config`**) |
| **`/docs/`** | Swagger UI |
| **`/v1/models`** | Model and mode list (also used by the SPA model picker) |

Typical first-time flow in the UI:

1. Confirm the page loads (static assets from **`go:embed`**).
2. In the composer toolbar, select a **backend model** (every row but the **agent**, **plan** and **ask** profiles comes from your YAML **`models`** list).
3. Switch between **agent**, **plan**, and **ask** mode if needed. In **ask**, the model is instructed to read only, but MCP tools can still write.
4. Type a message and send. The UI calls **`POST /v1/responses`** with **`stream: true`** and shows streaming assistant output.
5. Files created or edited by tools land under the mounted workspace (**host `./workspace`** → container **`/workspace`**, **`CODDY_CWD`**).

Sessions and skills state persist under **`./coddy_home`** on the host (**`CODDY_HOME`** in the container).

**4. Sanity check (optional)**

```bash
curl -sS http://127.0.0.1:12345/v1/models | head
docker compose logs -f coddy
```

**Security:** the container runs **`coddy serve -H 0.0.0.0`**, which is what makes the mapped port reachable; outside a container the bind default is loopback. Without **`httpserver.auth_token`** (or **`--auth-token`** / **`CODDY_HTTP_TOKEN`**) the API has no authentication. Treat port **12345** like any admin API - bind to localhost, use a firewall, or put a reverse proxy with TLS and authentication in front for remote access.

For a local **`Dockerfile`** build, use **`docker-compose.dev.yml`** - see [Docker Compose](#docker-compose) above.

## What the image contains by default

**`Dockerfile`** **`ARG BUILD_TAGS`** defaults to **`http,scheduler,ui,memory,gateway,cli,swarm,metrics,browser,desktop,computeruse`** (comma-separated, same meaning as **`go build -tags=`**), the same set the release binaries carry.

- **`http`** - **`coddy serve`** and REST gateway (see **[docs/reference/http-api.md](../reference/http-api.md)**).
- **`ui`** - embedded SPA on **`/`** (needs **`http`**).
- **`scheduler`** - scheduler subsystem (**[docs/operate/scheduler.md](../operate/scheduler.md)**).
- **`memory`** - the long-term memory subagent and the session memory REST (**[external/memory/README.md](../../external/memory/README.md)**); toggle runtime behavior via **`memory.enable`**.
- **`gateway`** - the Telegram and Pachca bots (**[docs/surfaces/gateway.md](../surfaces/gateway.md)**), each under its own **`enable`** key.
- **`cli`** - the interactive console (**[docs/surfaces/console.md](../surfaces/console.md)**), for **`docker run -it ... coddy`**.
- **`swarm`** - the relay that aggregates nodes (**[docs/operate/swarm.md](../operate/swarm.md)**), under **`swarm.enable`**.
- **`metrics`** - the Prometheus exporter (**[docs/operate/monitoring.md](../operate/monitoring.md)**), off until **`metrics.enable`** is set. It listens on loopback, which a published container port cannot reach: to scrape it from outside the container, set **`metrics.host`** to **`0.0.0.0`** together with **`metrics.token`**, and publish **`metrics.port`** (12347 by default).
- **`desktop`** - **`coddy desktop`**, the web interface as a window of this machine (**[docs/surfaces/desktop.md](../surfaces/desktop.md)**). Nothing in the image runs it: a container has no display, and the command would find no browser to open. It is built in so that the binary is the same wherever it came from.
- **`computeruse`** - native computer-use tools, disabled by default under **`computer_use.enable`**. A container needs access to a supported display session to use them. Linux Wayland also needs [the ScreenCast portal, PipeWire and GStreamer](../features/tool-scripts.md#computer-use). Input also requires the RemoteDesktop portal.
- **`browser`** - the endpoint of the [Coddy for Browser](../features/browser.md) extension on the HTTP server and the `browser` tool, off until **`browser.enable`** is set with a **`browser.token`**. The extension connects to the published HTTP port, the address of the web UI; a browser outside the container's machine needs HTTPS in front of it, since the extension uses plain HTTP only for a server on its own machine.

To build an image **without** memory or the embedded UI, override **`BUILD_TAGS`** (for example **`http,scheduler,ui`** or **`http,scheduler`**) via **`docker compose` `args`** or **`docker build --build-arg`**.

Volume and environment details for Compose are in [Docker Compose](#docker-compose). On a bare-metal install without **`CODDY_CONFIG`**, the loader prefers **`$CODDY_HOME/config.yaml`** (see **`docs/getting-started/configuration.md`**).

## How the Dockerfile stages work

1. **`ui-builder` (Node)** - runs **`npm ci`** and **`npm run build:go`** under **`external/ui`**, producing the static bundle copied into the Go tree for **`go:embed`** when **`ui`** is in **`BUILD_TAGS`**. It runs on the build platform (**`FROM --platform=$BUILDPLATFORM`**): the bundle is the same for every platform, so a multi-arch build makes it once and natively.
2. **`build` (Go)** - runs on the build platform too and cross-compiles: **`CGO_ENABLED=0`**, **`GOOS`/`GOARCH`** from BuildKit **`TARGETOS`/`TARGETARCH`** (CI builds **`linux/amd64`** and **`linux/arm64`**), **`go build -tags="$BUILD_TAGS"`** with **`-trimpath`** and **`-ldflags "-s -w -X ...Version=..."`**, writes **`/out/coddy`**, copies **`ca-certificates.crt`** for HTTPS clients. **`TARGETOS`** and **`TARGETARCH`** are declared without a default on purpose: a default replaces the value BuildKit passes, and the **`linux/arm64`** image shipped an **x86-64** binary that way ([issue #482](https://github.com/coddy-project/coddy-agent/issues/482)).
3. **`scratch`** - only the binary, the CA bundle and the folders the user writes (**`/home/user`**, **`/workspace`**, **`/tmp`**, owned by **1000:1000**); **`USER 1000:1000`**, **`HEALTHCHECK`** **`/bin/coddy --version`**, **`ENTRYPOINT`** **`/bin/coddy`**, default **`CMD`** **`serve -H 0.0.0.0 -P 12345`** ([The container user](#the-container-user)). Marketplace sync and plugin installation do not need `/tmp` or a Git executable: remote staging is kept under the writable `${CODDY_HOME}/tmp` directory, and Git sources fall back to go-git. HTTPS and `file://` sources work in that path; SSH sources need an authentication mechanism go-git can use in the container.

## Checking the platforms of the image

Docker labels each variant of a multi-arch image with the platform it was asked for, whatever the binary inside is, and a host with **`qemu-user-static`** even runs a binary of the wrong architecture. Only the binary's own ELF header tells which platform it is for, and that is what the check reads:

```bash
make check-image
make check-image IMAGE_PLATFORMS=linux/arm64
```

**`make check-image`** ([`scripts/check-image.sh`](../../scripts/check-image.sh)) builds the image for every platform in **`IMAGE_PLATFORMS`** (default **`linux/amd64,linux/arm64`**, what the release pushes), one platform at a time, exports each filesystem to **`dist/image/<os>_<arch>/`**, and fails unless **`/bin/coddy`** there is a binary of that platform. The binary of the host's own platform is also run and must print the version it was built with. It needs Docker with **`buildx`** and nothing else: the build stages run natively and cross-compile, so an **amd64** host builds the **arm64** variant without emulation, and the plain **`docker`** driver will do. The **Docker image** job of every pull request runs the same script, and the release workflow runs it before it pushes.

Without Docker, **`make test`** holds the same thing on the Dockerfile itself: [`features/docker_image_platforms.feature`](../../features/docker_image_platforms.feature) reads it the way BuildKit resolves its platform arguments and fails when the Go stage would compile for another platform than the one being built, or would run under emulation.

## Automated smoke test

```bash
./examples/httpserver/docker.sh
```

The script builds a temporary **`config.yaml`**, brings up **`coddy`** with **`docker-compose.dev.yml`**, waits for **`/v1/models`**, then runs **`examples/httpserver/http_smoke_gateway.py`**.
