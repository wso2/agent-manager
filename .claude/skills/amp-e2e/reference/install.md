# Install reference

Verified against `wso2/agent-manager` main `d9864f4db` (2026-12-07) and release `amp/v2026.11.0`.

## Two topologies (never both at once: they share host ports 8080/8443/19080/6550)

| | release (quick-start) | source (`make setup`) |
|---|---|---|
| Cluster | k3d `amp-local` (context `k3d-amp-local`) | k3d `openchoreo-local-setup` |
| Console | `http://console.amp.localhost:8080` | `http://localhost:3000` (Vite; login only works on :3000) |
| API | `http://api.amp.localhost:8080` (`/healthz`, `/api/v1`, `/mcp`) | `http://localhost:9000` (make prints :8080; that is wrong) |
| Platform IdP (Thunder) | `http://thunder.amp.localhost:8080` | port-forward `localhost:8090` |
| Observer | `http://traces.amp.localhost:11080` | port-forward `localhost:9098` |
| OTLP ingest | `http://default-default.gateway.localhost:19080/otel` | same gateway |
| Per-env ThunderID | `http://<handle>.amp.localhost:8080` (default handle `default-idp`, console at `/console`) | same |
| Admin login | `admin` / `admin` (`install-helpers.sh` sets `thunder.setup.admin.password=admin`) | `admin` / `admin` |
| Webhook destinations | private addresses **blocked** (`allowPrivateDestinations=false`) | private allowed (`EVENTS_ALLOW_PRIVATE_DESTINATIONS=true`) |
| Host tools needed | docker only (kubectl/helm/k3d run inside the `amp-quick-start` image, see `kube.sh`) | colima docker k3d kubectl helm go node pnpm |

A plain Helm install generates a random admin password in secret `amp-thunder/amp-admin-credentials`.
`creds.sh` reads it when no password is given.

## Colima

The docs use: `colima start --profile <p> --vm-type=vz --vz-rosetta --network-address --cpu 4 --memory 8`.
`colima.sh start` uses the same flags with the input sizes (default 8 CPU / 14 GiB / 80 GiB).

- Rosetta must be installed on Apple silicon (`softwareupdate --install-rosetta`); preflight checks it.
- Do **not** resize a profile that already has the cluster: restarting colima with new resources can
  crash-loop the k3d server. Recreate the profile instead.
- After any colima or docker restart: `k3d cluster stop <cluster> && k3d cluster start <cluster>`
  (restores in-cluster DNS). OpenBao runs in dev mode and loses its secrets on restart, so features
  that store secrets in OpenBao can break after a restart. Prefer recreate over restart before a run.
- `make setup-colima` / `make teardown` hard-code profile `dev`. The skill never calls them;
  `deployments/setup/setup-colima.sh <profile>` takes the profile as `$1`, but the skill starts colima itself.
- On colima, k3d needs `K3D_FIX_DNS=0`. `install-release.sh` passes it into the installer container.

## Release recipe (`install-release.sh`)

The `start.sh` docker run is reproduced without `-it`. The image's entrypoint is `bash -l`, so
`-c './install.sh'` runs the 13-step installer non-interactively (~15–20 min, safe to re-run):

```
docker run --rm --name amp-quick-start --group-add <docker.sock gid> \
  -v /var/run/docker.sock:/var/run/docker.sock --network=host -e K3D_FIX_DNS=0 \
  ghcr.io/wso2/amp-quick-start:v<version> -c './install.sh'
```

Uninstall (if asked): the same image with `-c './uninstall.sh --delete-cluster'`, or simply delete the profile.

## Guided (step-by-step Helm) recipe (`install-guided.sh`)

`install_method: guided`, or a docs link with `?k3d-installer=guided`. Same cluster (`amp-local`), URLs and
ports as quick-start, but each plane is installed with Helm by hand from the release bundle, as in the
docs' "On k3d" → **Guided Install** tab (`wso2/docs-agent-platform`,
`versioned_docs/version-v<version>/guides/on-k3d.mdx`). The admin password is random
(`amp-thunder/amp-admin-credentials`). The commands run in the toolbox container (`kube.sh`), so the host still
needs only docker. Case 6.1 asks for the environment scripts on both install methods: one run per method.

## Source recipe (`install-source.sh`)

`make setup` = `tools setup-colima setup-k3d setup-openchoreo setup-platform setup-sandbox`, then
`dev-migrate`, `port-forward.sh --platform --background`, `wait-ams-healthy`,
`setup-default-env-thunder`, `setup-gateway`, `port-forward.sh --background`, `console BACKGROUND=true`.
The skill runs exactly that **without** `setup-colima`. Re-read the cloned `Makefile` first, in case
the recipe has changed.

Faster alternative when a branch only changes amp-api / amp-console: install the release, build the
two images from the branch, `k3d image import` them and `helm upgrade` the release with the new tags
(inside the quick-start toolbox). Use it only if the person asked for that flow.

## Readiness (`health.sh`)

`<api>/healthz`, the console root, `<idp>/.well-known/openid-configuration` (issuer present), and the
observer `/health` (soft). Release mode also checks that every `wso2-amp` pod is Ready. For deeper
checks, `kube.sh $RD kubectl get pods -A`. Look at `amp-thunder`, `openchoreo-*-plane`,
`default-default` (gateway) and `agent-sandbox-system`.

## Environments (P02)

- Console drawer: Environments → Create Environment copies an `add-environment.sh` command with your
  token. Run it in the toolbox (release) or on the host (source).
- Script inputs: `ENV_NAME DISPLAY_NAME AGENT_MANAGER_TOKEN` (required), `CHART_VERSION` (= installed
  version, unless `GATEWAY_CHART` is set), `IS_PRODUCTION`, `ISOLATION_TIER`, `GATEWAY_TOPOLOGY`,
  `ORG_NAME`, `AGENT_MANAGER_URL` (default `http://api.amp.localhost:8080`), `PROVISION_THUNDER`
  (default true → `add-environment-thunder.sh`).
- Name rule: len(org) + len(env) ≤ 22 (minus 7 in split topology). The skill uses `stg<hhmm>`, `prd<hhmm>`.
- Remove: `remove-environment.sh` with `ENV_NAME` (not `default`), `AGENT_MANAGER_TOKEN`, `DEPROVISION_THUNDER=true`.

## amctl

`curl -fsSL https://wso2.github.io/agent-manager/install.sh | sh` (to `/usr/local/bin` or `~/.local/bin`).
`amctl login --url <urls.api>` (browser flow) or `--client-id/--client-secret`. Config is in `~/.amctl/config.yaml`.

## Reachability rules that shape the fixtures

- **MCP upstreams:** `ssrf.ValidateURL` rejects loopback, 10/8, 172.16/12, 192.168/16, 100.64/10 and
  host aliases (`host.docker.internal` resolves to the colima VM, not the Mac). Use public HTTPS: the
  inputs, the e2e "everything" server, or a cloudflared tunnel to the local insurance MCP server.
- **Agents in the cluster** cannot reach `localhost` on the Mac. The Hotel API is therefore deployed
  as a Custom API agent (G.3-customapi), with a tunnel as the fallback.
- **Containers that must reach `*.localhost`** (the external .NET agent) run with `--network=host` on
  the colima VM, where k3d publishes its ports.
