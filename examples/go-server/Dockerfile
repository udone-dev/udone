# In a stage, to have the udone for this machine: COPY --from an image takes
# the one for the CPU that you build for.
FROM --platform=$BUILDPLATFORM ghcr.io/udone-dev/udone:0.8 AS udone

FROM --platform=$BUILDPLATFORM debian:stable-slim AS web
RUN apt-get update && apt-get install -y --no-install-recommends chromium-headless-shell
ENV UDONE_BROWSER=/usr/bin/chromium-headless-shell
COPY --from=udone /usr/local/bin/udone /usr/local/bin/udone
WORKDIR /app
COPY web .
RUN --mount=type=cache,target=/root/.cache/udone udone build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS server
ARG TARGETOS TARGETARCH
WORKDIR /app
COPY go.mod *.go ./
COPY --from=web /app/dist web/dist
RUN --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -o /server .

FROM scratch
COPY --from=server /server /server
USER 1000
ENTRYPOINT ["/server"]
