FROM golang:1.26.12-bookworm AS builder
WORKDIR /app

RUN apt-get update && apt-get install -y \
    libwebp-dev \
    webp \
    && rm -rf /var/lib/apt/lists/*

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o hara cmd/bot/main.go

# build final
FROM debian:bookworm-slim
WORKDIR /app

RUN apt-get update && apt-get install -y ca-certificates \
    neofetch \
    webp \
    ffmpeg \
    imagemagick \
    fonts-liberation \
    && rm -rf /var/lib/apt/lists/*

# Emojis of stickers: Noto Color Emoji 2.057 (Unicode 18). The one of Debian
# lacks the emojis since 2024.
ADD --checksum=sha256:15671215ab769fdc7162a045d56fd7d7e477c51b04e6b3c761d914d8fdd6cc44 --chmod=644 \
    https://raw.githubusercontent.com/googlefonts/noto-emoji/e20cbc2bbec1926686be9f9bee7d1d2cfa1fea0e/2D/fonts/NotoColorEmoji.ttf \
    /usr/local/share/fonts/NotoColorEmoji.ttf

COPY --from=builder /app/hara /app/hara

COPY --from=builder /app/configs /app/configs

COPY --from=docker.io/tailscale/tailscale:stable /usr/local/bin/tailscaled /app/tailscaled
COPY --from=docker.io/tailscale/tailscale:stable /usr/local/bin/tailscale /app/tailscale

RUN mkdir -p /var/run/tailscale /var/cache/tailscale /var/lib/tailscale /app/data
VOLUME ["/app/data"]
COPY tailscale.sh /app/tailscale.sh
RUN chmod +x /app/tailscale.sh

# Without an entry point, Heroku runs the command with a shell. That shell dies
# at SIGTERM and takes the bot with it, whatever it is still doing.
ENTRYPOINT ["/app/tailscale.sh"]
CMD ["/app/hara"]
