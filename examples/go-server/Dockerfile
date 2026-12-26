FROM ghcr.io/udone-dev/udone:0.9-chromium AS web
WORKDIR /app
COPY web .
RUN --mount=type=cache,target=/root/.cache/udone udone build

FROM golang:1.26-alpine AS server
WORKDIR /app
COPY go.mod *.go ./
COPY --from=web /app/dist web/dist
RUN --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 go build -o /server .

FROM scratch
COPY --from=server /server /server
USER 1000
ENTRYPOINT ["/server"]
