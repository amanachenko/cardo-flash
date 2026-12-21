# Builds cardo-flash from this repository: the release for developer machines, the server image,
# and the Caddy image that serves both over HTTPS. compose.yaml picks the targets; see README.md.
#
# The server runs the same binary that developer machines download, taken from the release
# tarball for the host's architecture.

FROM golang:1.26-alpine AS build
ARG VERSION
ARG PUBLIC_URL
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN test -n "$VERSION" && test -n "$PUBLIC_URL" \
    && sh scripts/release.sh "$VERSION" "$PUBLIC_URL/releases" \
    && rm -rf dist/.stage

FROM alpine:3.22 AS server
ARG VERSION
ARG TARGETARCH
RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -H -u 10001 cardo \
    && mkdir /data && chown cardo:cardo /data && chmod 700 /data
COPY --from=build /src/dist/cardo-flash_${VERSION}_linux_${TARGETARCH}.tar.gz /tmp/cf.tgz
RUN tar -xzf /tmp/cf.tgz -C /usr/local/bin cardo-flash && rm /tmp/cf.tgz \
    && /usr/local/bin/cardo-flash version
USER cardo
ENV CARDO_FLASH_DATA_DIR=/data
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/cardo-flash"]
CMD ["serve"]

FROM caddy:2-alpine AS web
COPY --from=build /src/dist /srv/releases
COPY deploy/Caddyfile /etc/caddy/Caddyfile
