# The image with SeatKZ's three Go programs. Build from the repository root:
#   docker build -f deploy/server.Dockerfile .
#
# The compiler runs on the building machine and cross-compiles, and the last stage
# only copies files. So an arm64 image can be built on amd64 without emulation.
FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.26.12-alpine AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY internal internal
COPY migrations migrations
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags='-s -w' -o /out/ ./cmd/...

# Alpine, not an empty image, so a health check has wget and nc to run.
# No RUN lines here: they would need emulation.
FROM docker.io/library/alpine:3.24
COPY --from=build /out/ /usr/local/bin/
# The server takes these out of the image it is about to run, so the files that
# start a version always belong to that version.
COPY deploy/compose.yml deploy/*.sh /usr/local/share/seatkz/deploy/
USER 65532:65532
CMD ["api"]
