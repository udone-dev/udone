# The build image with a browser, in which udone build prerenders, published to
# ghcr.io/udone-dev/udone as <version>-chromium. The build context is that of
# Dockerfile. Debian's Chromium, as Chrome for Testing has none for Linux on
# ARM, and Alpine's comes to a larger image with an older Chromium.
FROM debian:trixie-slim

ARG TARGETARCH

RUN apt-get update \
	&& apt-get install -y --no-install-recommends ca-certificates chromium-headless-shell \
	&& rm -rf /var/lib/apt/lists/*

ENV UDONE_BROWSER=/usr/bin/chromium-headless-shell

COPY --chmod=0755 udone-linux-${TARGETARCH} /usr/local/bin/udone

ENTRYPOINT ["udone"]
CMD ["help"]
