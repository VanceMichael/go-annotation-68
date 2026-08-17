# syntax=docker/dockerfile:1
# Build stage: compile the statically-linked Go binary using the Go 1.26 image.
# $BUILDPLATFORM allows buildx to run the compiler on the builder's native
# architecture while cross-compiling for the requested TARGET platform.
FROM --platform=$BUILDPLATFORM golang:1.26 AS builder

ARG TARGETOS=linux
ARG TARGETARCH=amd64

WORKDIR /src

# Cache module downloads.
COPY go.mod ./
RUN go mod download

# Copy source and build a fully static binary.
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
    -trimpath -ldflags="-s -w" -o /out/patrol-server ./cmd/server

# Runtime stage: minimal Alpine image with only the binary and timezone data.
FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata && \
    addgroup -S patrol && adduser -S -G patrol patrol

ENV TZ=Asia/Shanghai

COPY --from=builder /out/patrol-server /usr/local/bin/patrol-server

USER patrol
EXPOSE 54245

ENTRYPOINT ["/usr/local/bin/patrol-server"]
