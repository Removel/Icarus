# Icarus runtime images

Published to Docker Hub under `removel/icarus-*` for `linux/amd64` and
`linux/arm64`. The images contain no configuration or credentials; inject
everything at run time.

Images:

| Image | Internal port | Persistent data |
|---|---|---|
| `removel/icarus-webui` | 8080 | none |

Agent and TUI are intentionally not published.

`docker run --env-file FILE` is the simplest injection method. Keep the env
files mode `600`; `docker inspect` still exposes environment variables to
anyone with Docker access, so use Docker/Kubernetes secrets where that matters.

## webui

```dotenv
ICARUS_WEBUI_HOST=0.0.0.0
ICARUS_WEBUI_PORT=8080
ICARUS_WEBUI_USER=change-me
ICARUS_WEBUI_PASSWORD=change-me
```

```bash
docker run -d --name icarus-webui --restart unless-stopped \
  --env-file /srv/icarus/webui.env \
  -p 8080:8080 \
  removel/icarus-webui:latest
```

`ICARUS_WEBUI_HOST=0.0.0.0` is non-loopback, so the user/password pair is
required or the process refuses to start. Endpoints must use addresses reachable
from the WebUI machine; `127.0.0.1` only works when the dependency is local to
that container.

For unified Agent, Event and memory access, use the loopback WebUI setup and
configure Service Manage as described in the
[WebUI deployment guide](../../apps/webui/docs/deployment.md).

## Build

```bash
scripts/publish-images.sh
# or: DOCKER_NAMESPACE=removel IMAGE_TAG=2026.10.19 scripts/publish-images.sh
```

The script uses the Docker Desktop default buildx builder, builds both platforms,
and pushes `latest` plus the requested tag. Set `BUILDX_BUILDER=name` to use a
dedicated builder instead.
