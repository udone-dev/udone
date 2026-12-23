# Official udone build image, published to ghcr.io/udone-dev/udone on each v*
# release. The build context is the release dist/ directory holding udone-linux-*.
# libstdc++ is needed by Tailwind's standalone binary when the tailwind plugin is on.
FROM alpine:3.21

ARG TARGETOS
ARG TARGETARCH

RUN apk add --no-cache ca-certificates libstdc++

COPY --chmod=0755 udone-${TARGETOS}-${TARGETARCH} /usr/local/bin/udone

ENTRYPOINT ["udone"]
CMD ["help"]
