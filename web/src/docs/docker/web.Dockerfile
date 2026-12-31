# In a stage, to have the udone for this machine: COPY --from an image takes
# the one for the CPU that you build for.
FROM --platform=$BUILDPLATFORM ghcr.io/udone-dev/udone:0.8 AS udone

FROM --platform=$BUILDPLATFORM debian:stable-slim AS frontend
RUN apt-get update && apt-get install -y --no-install-recommends chromium-headless-shell
ENV UDONE_BROWSER=/usr/bin/chromium-headless-shell
COPY --from=udone /usr/local/bin/udone /usr/local/bin/udone
WORKDIR /app
COPY . .
RUN --mount=type=cache,target=/root/.cache/udone udone build

FROM nginx:alpine
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=frontend /app/dist /usr/share/nginx/html
