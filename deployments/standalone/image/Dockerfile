# syntax=docker/dockerfile:1
# Builds the amp image from a release archive (amp_v<version>_linux_<arch>.tar.gz),
# on the base image of your choice. See README.md next to this file.
#
# The binary is static, so the base image needs only CA certificates (for
# outbound TLS). Nothing is installed with a package manager, so any Linux base
# works as it is: distroless, Red Hat UBI or RHEL, Debian, Ubuntu, Alpine.
ARG BASE_IMAGE=gcr.io/distroless/static-debian12:nonroot

# Unpacks the archive for the target architecture and checks it against
# checksums.txt when that file is in the build context too.
FROM --platform=$BUILDPLATFORM public.ecr.aws/docker/library/busybox:1.37 AS unpack
ARG TARGETARCH
# A directory in the build context holding the archives (and checksums.txt),
# or one archive file.
ARG BINARY_PATH=.
COPY ${BINARY_PATH} /in/
RUN set -eu; \
    case "$TARGETARCH" in amd64|arm64) ;; *) echo "amp is published for amd64 and arm64, not $TARGETARCH" >&2; exit 1 ;; esac; \
    set -- /in/amp_v*_linux_"$TARGETARCH".tar.gz; \
    if [ "$#" -ne 1 ] || [ ! -f "$1" ]; then \
        echo "BINARY_PATH must hold exactly one amp_v<version>_linux_${TARGETARCH}.tar.gz" >&2; exit 1; \
    fi; \
    if [ -f /in/checksums.txt ]; then \
        (cd /in && grep "  $(basename "$1")\$" checksums.txt | sha256sum -c -) || { echo "$(basename "$1") does not match checksums.txt" >&2; exit 1; }; \
    fi; \
    mkdir -p /out/data /out/mounts/credential && tar -xzf "$1" -C /out amp LICENSE

FROM ${BASE_IMAGE}
ARG VERSION=unknown
COPY --from=unpack /out/amp /usr/local/bin/amp
COPY --from=unpack /out/LICENSE /usr/share/licenses/amp/LICENSE
# The data directory: the SQLite database, generated secrets and certificates.
COPY --from=unpack --chown=1000:1000 /out/data/ /var/lib/agent-manager/
# The mount point of the workload credential's volume, which amp writes, so a
# new volume there is 1000's too.
COPY --from=unpack --chown=1000:1000 /out/mounts/ /amp/
ENV AMP_DATA_DIR=/var/lib/agent-manager \
    GODEBUG=x509negativeserial=1
# The same user as the published image, which the Compose bundle's files are
# written for. A numeric user needs no entry in the base image's /etc/passwd.
USER 1000:1000
# amp reads ./amp.yaml when there is one, so it starts in a folder it can read:
# some base images' default folder (distroless's home) is closed to this user.
WORKDIR /var/lib/agent-manager
# The API and console, and the internal port the AI Gateway connects to.
EXPOSE 8080 9243
HEALTHCHECK --interval=10s --timeout=6s --start-period=30s CMD ["amp", "health"]
LABEL org.opencontainers.image.title="WSO2 Agent Manager (amp)" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.licenses="Apache-2.0"
ENTRYPOINT ["amp"]
CMD ["serve", "--migrate"]
