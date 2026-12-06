# Build the displayd image.
#
#   docker buildx build --platform linux/amd64 -t ghcr.io/csubj/displays:0.1.0 .
#
# The binary is static (CGO off), so the runtime stage is distroless/static.
FROM golang:1.27-alpine AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY assets ./assets

ENV CGO_ENABLED=0 GOOS=linux
RUN go build -trimpath -ldflags="-s -w" -o /out/displayd ./cmd/displayd

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/displayd /usr/local/bin/displayd
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/displayd"]
