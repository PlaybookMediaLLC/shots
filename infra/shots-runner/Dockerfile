FROM golang:1.26-bookworm AS builder
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/shots-runner ./cmd/shots-runner

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    chromium \
    fonts-liberation \
    fonts-noto-color-emoji \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --create-home --shell /usr/sbin/nologin shotsrunner

ENV SHOTS_RUNNER_CHROME_BIN=/usr/bin/chromium
USER shotsrunner
WORKDIR /home/shotsrunner
COPY --from=builder /out/shots-runner /usr/local/bin/shots-runner

ENTRYPOINT ["/usr/local/bin/shots-runner"]
