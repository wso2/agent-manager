# Build your own amp image

Use this Dockerfile to build the `amp` image yourself, on a base image you choose, for example Red Hat UBI. It builds from the `amp` binary published with each release, so it needs no source code and no Go or Node toolchain. The Compose bundle then runs your image instead of the published one.

## Get the binary

Each release publishes `amp` for Linux as `amp_v<version>_linux_amd64.tar.gz` and `amp_v<version>_linux_arm64.tar.gz`, with a `checksums.txt`. Download the ones you need, and `checksums.txt`, into an empty folder:

```bash
VER=1.0.0
BASE=https://github.com/wso2/agent-manager/releases/download/amp/v$VER
mkdir amp-image && cd amp-image
curl -fLO $BASE/amp_v${VER}_linux_amd64.tar.gz
curl -fLO $BASE/amp_v${VER}_linux_arm64.tar.gz
curl -fLO $BASE/checksums.txt
```

When `checksums.txt` is in the folder, the build checks the archive against it and stops if it doesn't match.

## Build

From that folder, with the Dockerfile from the bundle (`choreo-ai-gateway-<version>/image/Dockerfile`, unpacked next to it):

```bash
docker build -f ../choreo-ai-gateway-$VER/image/Dockerfile \
  --build-arg BASE_IMAGE=registry.access.redhat.com/ubi9/ubi-minimal \
  --build-arg VERSION=$VER \
  -t registry.example.com/amp:$VER .
```

For both architectures in one image, use `docker buildx build --platform linux/amd64,linux/arm64 … --push`.

| Build argument | Default | What it is |
| --- | --- | --- |
| `BASE_IMAGE` | `gcr.io/distroless/static-debian12:nonroot` | The image `amp` runs on. Any Linux image with CA certificates works. |
| `BINARY_PATH` | `.` | A folder in the build context holding the archives (and `checksums.txt`), or one archive file. |
| `VERSION` | `unknown` | Written into the image's version label. |

The Dockerfile installs nothing with a package manager: `amp` is a static binary. It copies `amp` and its data directory in, so the same file works on UBI, RHEL, distroless, Debian, Ubuntu or Alpine. The base image only has to provide CA certificates, which `amp` uses to reach LLM providers and identity providers over TLS; most bases include them, but `ubuntu` and `debian` need the `ca-certificates` package added in your own layer. Corporate CAs go into the base image's trust store the usual way for that base.

## Run it with the bundle

Point the bundle at your image in `.env`, then start the stack as usual:

```bash
AMP_API_IMAGE=registry.example.com/amp:1.0.0
```

Both `amp-init` and `amp-api` run this image. The other images can be replaced the same way: `GATEWAY_CONTROLLER_IMAGE`, `GATEWAY_RUNTIME_IMAGE` and `THUNDER_IMAGE`. The AI Gateway and ThunderID images come from their own projects.

## What an amp image must provide

If you write your own Dockerfile instead, the Compose bundle (and the Helm chart) expect:

- `amp` on the `PATH`, and an entrypoint that runs `amp` with the container's arguments (the stack passes `serve` and `init …`).
- The process running as uid `1000`, gid `1000`, with `/var/lib/agent-manager` writable by it (`AMP_DATA_DIR`). Files the stack generates are owned by that user.
- Ports `8080` (API and console) and `9243` (the AI Gateway's connection).
- CA certificates in the base image's trust store.
- `GODEBUG=x509negativeserial=1`, as the published image sets.

The health check is `amp health`, so the image needs no `curl` or `wget`. It finds the server's port from the same settings the server reads, so give `amp` a configuration file with `AMP_CONFIG` (as the bundle does), not with `--config` on the server's command line: the health check doesn't get that flag, and would check the default port.
