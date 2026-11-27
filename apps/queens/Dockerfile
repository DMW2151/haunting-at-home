# The queens image: one static binary that runs as the space (-serve) or as a
# worker (-join). Build it from the repository root for the nodes' platform;
# Go cross-compiles, so building amd64 on an arm64 Mac needs no emulation:
#
#   docker buildx build --platform linux/amd64 -f apps/queens/Dockerfile \
#     -t registry.digitalocean.com/<registry>/queens:<tag> --push .
FROM --platform=$BUILDPLATFORM golang:1.27 AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -o /queens ./apps/queens

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /queens /queens
ENTRYPOINT ["/queens"]
