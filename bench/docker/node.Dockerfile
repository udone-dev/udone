FROM node:26-alpine AS web
WORKDIR /app
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund
COPY web .
RUN npx vite build

FROM golang:1.26-alpine AS server
WORKDIR /app
COPY go.mod *.go ./
COPY --from=web /app/dist web/dist
RUN --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 go build -o /server .

FROM scratch
COPY --from=server /server /server
USER 1000
ENTRYPOINT ["/server"]
