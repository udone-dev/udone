FROM ghcr.io/udone-dev/udone:0.9 AS frontend
WORKDIR /app
COPY . .
RUN udone build

FROM nginx:alpine
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=frontend /app/dist /usr/share/nginx/html
