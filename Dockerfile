# syntax=docker/dockerfile:1
FROM node:22-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.27-alpine AS app
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /web/dist ./web/dist
ARG VERSION=dev
# Coolify passes the commit it builds.
ARG SOURCE_COMMIT=
RUN v="$VERSION"; [ -n "$SOURCE_COMMIT" ] && v="$(printf %.8s "$SOURCE_COMMIT")"; \
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$v" -o /coretube .

FROM denoland/deno:bin AS deno

FROM python:3.13-slim
RUN apt-get update && apt-get install -y --no-install-recommends ffmpeg tini && rm -rf /var/lib/apt/lists/*
# yt-dlp needs a JavaScript runtime for YouTube.
COPY --from=deno /deno /usr/local/bin/deno
# The engines shipped here are the starting point; the app installs updates
# into /data/engines and picks whichever version is newer.
RUN pip install --no-cache-dir --target /opt/engines/yt-dlp "yt-dlp[default,curl-cffi]" \
 && pip install --no-cache-dir --target /opt/engines/gallery-dl gallery-dl
# Runs the AI that sharpens snapshots, on the processor.
RUN pip install --no-cache-dir --target /opt/engines/ai onnxruntime==1.32.0 numpy==2.6.0 pillow==13.0.0
COPY --from=app /coretube /usr/local/bin/coretube
RUN useradd --uid 1000 --create-home coretube && install -d -o coretube -g coretube /data
USER coretube
ENV DATA_DIR=/data ENGINES_DIR=/opt/engines PORT=8080
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s CMD ["coretube", "healthcheck"]
ENTRYPOINT ["tini", "--", "coretube"]
