FROM ghcr.io/udone-dev/udone:0.9 AS udone

FROM golang:1.26-alpine AS build
# For Tailwind, if you use it.
RUN apk add --no-cache libstdc++
COPY --from=udone /usr/local/bin/udone /usr/local/bin/udone
WORKDIR /app
COPY . .
RUN --mount=type=cache,target=/root/.cache/udone udone build ./web
RUN go build -o /server .
