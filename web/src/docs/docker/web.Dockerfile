FROM ghcr.io/udone-dev/udone:0.8-chromium AS frontend
WORKDIR /app
COPY . .
RUN --mount=type=cache,target=/root/.cache/udone udone build

FROM nginx:alpine
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=frontend /app/dist /usr/share/nginx/html
