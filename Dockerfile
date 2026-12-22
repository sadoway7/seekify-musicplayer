FROM golang:1.26-alpine AS build
WORKDIR /build
COPY go.mod go.sum ./
COPY vendor/ vendor/
COPY *.go ./
COPY internal/ internal/
COPY extension/ extension/
# Embedded-SPA inputs for go:embed (spa_assets.go) - must be present at
# compile time or the build fails.
COPY index.html manifest.webmanifest apple-touch-icon.png icon.png icon-192.png favicon-32.png favicon-16.png icon-rounded.png record.png ./
COPY assets/ assets/
COPY css/ css/
COPY js/ js/
# Embedded helper scripts (helper_scripts.go go:embed) - same rule.
COPY scripts/soulseek_dl.py scripts/enrich.py scripts/
# Stamped into the binary so Settings > About can show the running version.
ARG VERSION=dev
RUN go build -mod=vendor -ldflags "-X main.Version=${VERSION}" -o server .

FROM alpine:latest
RUN apk add --no-cache python3 py3-pip ffmpeg \
    && pip install --no-cache-dir --break-system-packages --upgrade yt-dlp mutagen musicbrainzngs lyriq requests aioslsk
WORKDIR /app
COPY --from=build /build/server .
COPY index.html .
COPY assets/ assets/
COPY css/ css/
COPY js/ js/
COPY scripts/ scripts/
COPY apple-touch-icon.png icon.png icon-192.png favicon-32.png favicon-16.png manifest.webmanifest .
RUN mkdir -p /app/data
EXPOSE 8081
CMD ["./server"]
