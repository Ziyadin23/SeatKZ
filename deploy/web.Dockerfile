# The image with Caddy and the built website. Build from the repository root:
#   docker build -f deploy/web.Dockerfile .

# The website's files are the same for every processor, so build them natively.
FROM --platform=$BUILDPLATFORM docker.io/library/node:26.15.1-alpine AS site
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web ./
RUN npm run build

FROM docker.io/library/caddy:2.11.9-alpine AS caddy

# The official binary carries a file capability for binding ports below 1024. A
# container that drops all capabilities cannot even start such a file. This one
# listens on 8080 and 8443, so it gets a plain copy. Runs on the building machine.
FROM --platform=$BUILDPLATFORM docker.io/library/alpine:3.25 AS files
COPY --from=caddy /usr/bin/caddy /caddy-with-capability
RUN mkdir -p /out/data /out/config && cp /caddy-with-capability /out/caddy

FROM docker.io/library/alpine:3.25
COPY --from=files /out/caddy /usr/bin/caddy
COPY --from=caddy /etc/mime.types /etc/mime.types
# Owned by the user below, and named volumes copy that when they are first made.
COPY --from=files --chown=65532:65532 /out/data /data
COPY --from=files --chown=65532:65532 /out/config /config
COPY deploy/Caddyfile /etc/caddy/Caddyfile
COPY --from=site /web/dist /srv
ENV XDG_DATA_HOME=/data XDG_CONFIG_HOME=/config
USER 65532:65532
CMD ["caddy", "run", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"]
