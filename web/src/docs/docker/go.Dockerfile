FROM golang:1.26 AS build
COPY --from=ghcr.io/udone-dev/udone:0.9 /usr/local/bin/udone /usr/local/bin/udone
WORKDIR /app
COPY . .
RUN --mount=type=cache,target=/root/.cache/udone udone build ./web
RUN go build -o /server ./cmd/server
