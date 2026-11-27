# The archive image: one static binary that runs as the space and coordinator
# (-serve), a worker (-join) or the storage shim (-store). Build it from the
# repository root for the nodes' platform; Go cross-compiles, so building
# amd64 on an arm64 Mac needs no emulation:
#
#   docker buildx build --platform linux/amd64 -f apps/archive/Dockerfile \
#     -t registry.digitalocean.com/<registry>/archive:<tag> --push .
FROM --platform=$BUILDPLATFORM golang:1.27 AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -o /archive ./apps/archive

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /archive /archive
ENTRYPOINT ["/archive"]
