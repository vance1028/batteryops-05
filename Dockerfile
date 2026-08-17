# syntax=docker/dockerfile:1

# --- build stage ---
FROM golang:1.26-alpine AS builder

WORKDIR /src

# Cache module resolution. The module has no external dependencies yet, so this
# is a no-op today but keeps the layer cache valid as deps are added.
COPY go.mod ./
RUN go mod download

COPY . .

# Build a fully static, stripped binary from the server entry point.
RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags="-s -w" \
    -o /out/batteryops \
    ./cmd/server

# --- runtime stage ---
FROM alpine:3.20

RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S app \
    && adduser -S app -G app

WORKDIR /app
COPY --from=builder /out/batteryops /app/batteryops

USER app

# The service listens on 54467 by default (overridable via PORT).
ENV PORT=54467
EXPOSE 54467

ENTRYPOINT ["/app/batteryops"]
