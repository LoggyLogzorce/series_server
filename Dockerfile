# ---- Build stage ----
FROM golang:1-alpine AS builder

WORKDIR /build

# Cache dependencies
COPY go.mod go.sum ./
RUN go mod download

# Copy source
COPY . .

# Build static binary (pure-Go SQLite, no CGO needed)
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /series_server ./cmd/series_server/

# ---- Runtime stage ----
FROM alpine:3.20

RUN apk add --no-cache ca-certificates tzdata

WORKDIR /app

COPY --from=builder /series_server /app/series_server

# Data volume: SQLite DB + media files
VOLUME ["/app/data"]

EXPOSE 8080

ENTRYPOINT ["/app/series_server"]
CMD ["-config", "/app/data/config.json"]
