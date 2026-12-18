# The observability data plane: `observability-controller init | migrate | serve`.
# Built from acp/ (`make image-observability`); it holds no
# part of acp and needs nothing from acp's image.

FROM --platform=$BUILDPLATFORM public.ecr.aws/docker/library/golang:1.26.10-alpine AS builder

ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build \
    -trimpath \
    -ldflags="-w -s -X main.version=${VERSION}" \
    -buildvcs=false \
    -o /out/observability-controller \
    ./cmd/observability-controller

FROM public.ecr.aws/docker/library/alpine:3.24

# HTTPS to the trace store and to acp verifies against these.
RUN apk add --no-cache 'ca-certificates>=20261020' 'ca-certificates-bundle>=20261020'

COPY --from=builder /out/observability-controller /usr/local/bin/observability-controller

# observability-controller's signing folder and its database's folder, for the
# user Compose runs it as: a new volume mounted on either starts with this
# owner and mode, so no other container mounts it to set them.
RUN mkdir -p /acp/signing /acp/data && chown 1000:1000 /acp/signing /acp/data && chmod 0700 /acp/signing /acp/data

# Its state folder, made the same way: the organizations a connected plane
# serves are kept here.
RUN mkdir -p /acp/state && chown 1000:1000 /acp/state && chmod 0700 /acp/state

# init runs as root, since it gives each folder to its reader's user; migrate
# and serve run as the user that owns their files.
USER 65532:65532

ENTRYPOINT ["observability-controller"]
