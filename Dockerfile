# Build stage
FROM golang:1.25-alpine AS builder

WORKDIR /app

# Install build dependencies
RUN apk add --no-cache git

# Copy go mod files
COPY go.mod go.sum ./
RUN go mod download

# Copy source code
COPY . .

# Build the binary
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o break-glass ./cmd/break-glass

# Runtime stage
FROM alpine:3.19

WORKDIR /app

# Install CA certificates for HTTPS
RUN apk add --no-cache ca-certificates tzdata

# Copy binary + the declarative policy (the service reads config/policy.yaml at startup)
COPY --from=builder /app/break-glass .
COPY --from=builder /app/config ./config

# Run as non-root user
RUN adduser -D -g '' appuser
USER appuser

HEALTHCHECK --interval=30s --timeout=5s --retries=3 --start-period=15s \
    CMD wget -q --spider http://localhost:8080/health || exit 1

ENTRYPOINT ["./break-glass"]
