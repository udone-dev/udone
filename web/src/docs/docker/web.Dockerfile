FROM --platform=$BUILDPLATFORM ghcr.io/udone-dev/udone:0.9 AS frontend
RUN apk add --no-cache chromium
ENV UDONE_BROWSER=/usr/bin/chromium
WORKDIR /app
COPY . .
RUN --mount=type=cache,target=/root/.cache/udone udone build

FROM nginx:alpine
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=frontend /app/dist /usr/share/nginx/html
