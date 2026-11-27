# The gsm8k image: one static binary that runs as the space and coordinator
# (-serve) or as crews (-join). Build it from the repository root for the nodes' platform;
# Go cross-compiles, so building amd64 on an arm64 Mac needs no emulation:
#
#   docker buildx build --platform linux/amd64 -f apps/gsm8k/Dockerfile \
#     -t registry.digitalocean.com/<registry>/gsm8k:<tag> --push .
FROM --platform=$BUILDPLATFORM golang:1.27 AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -o /gsm8k ./apps/gsm8k

# debug-nonroot adds busybox, for the crew pod's wait-for-the-model script.
FROM gcr.io/distroless/static-debian12:debug-nonroot
COPY --from=build /gsm8k /gsm8k
ENTRYPOINT ["/gsm8k"]
