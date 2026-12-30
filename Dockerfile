# syntax=docker/dockerfile:1

# The builder runs on the build machine and cross-compiles, so a multi-arch build needs no
# emulation. Keep the Go version in step with go.mod.
FROM --platform=$BUILDPLATFORM golang:1.27.3-bookworm AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=unknown
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath \
      -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.binName=screentime-server" \
      -o /out/screentime-server ./cmd/screentime-server
# A fresh named volume copies the owner of its mount point: /data must belong to the runtime user.
RUN mkdir /out/data && chown 65532:65532 /out/data

# static has the CA certificates (outbound Web Push) and tzdata (time zone names).
FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.title="screentime-server" \
      org.opencontainers.image.description="Server of screentime: the parents' web page and the API for the clients" \
      org.opencontainers.image.source="https://github.com/gentoomaniac/screentime" \
      org.opencontainers.image.licenses="MIT"
COPY --from=build /out/screentime-server /usr/bin/screentime-server
COPY --from=build --chown=65532:65532 /out/data /data
ENV SCREENTIME_DATA_DIR=/data
VOLUME /data
EXPOSE 8443
USER 65532:65532
ENTRYPOINT ["/usr/bin/screentime-server"]
CMD ["serve"]
