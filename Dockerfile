# Mr. Servicer website image (free-hosting friendly, tiny final image)
FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY *.go index.html catalog.js icon-192.png icon-512.png ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /mrservicer .

FROM alpine:3.20
RUN adduser -D -h /app mrservicer && mkdir -p /app/data && chown -R mrservicer /app
WORKDIR /app
COPY --from=build /mrservicer /app/mrservicer
USER mrservicer
ENV DATA_DIR=/app/data
# Hosting gives PORT automatically. 10000 is only a local default.
ENV PORT=10000
EXPOSE 10000
HEALTHCHECK --interval=30s --timeout=5s --retries=3 CMD wget -qO- http://127.0.0.1:${PORT}/healthz || exit 1
CMD ["/app/mrservicer"]
