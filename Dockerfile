# syntax=docker/dockerfile:1
# GOSO Gateway — multi-stage, pure Go (no CGO). SPEC 012.

ARG GIT_COMMIT=unknown
ARG BUILD_DATE=unknown

FROM golang:1.25-alpine AS build
WORKDIR /src
RUN apk add --no-cache ca-certificates git
COPY go.mod go.sum ./
RUN go mod download
COPY gateway ./gateway
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/goso-gateway ./gateway/cmd/goso-gateway \
	&& CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/goso-backfill ./gateway/cmd/goso-backfill \
	&& CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/goso-parity ./gateway/cmd/goso-parity \
	&& CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/goso-zcrm-hub ./gateway/cmd/goso-zcrm-hub \
	&& CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/goso-vault-links-import ./gateway/cmd/goso-vault-links-import \
	&& CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/goso-hook-import ./gateway/cmd/goso-hook-import \
	&& CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/goso-mcp-import ./gateway/cmd/goso-mcp-import

FROM alpine:3.21
# Provenance: the running image names the commit it was built from, so
# docker inspect answers "which code is live?" without guessing (SPEC 190 T12).
ARG GIT_COMMIT=unknown
ARG BUILD_DATE=unknown
LABEL org.opencontainers.image.revision=$GIT_COMMIT \
	org.opencontainers.image.created=$BUILD_DATE \
	org.opencontainers.image.title="goso-gateway"
# python and node are installed so the package manager can install for real.
# The venv lives outside /data because a declared VOLUME hides build writes.
ARG WITH_BROWSER=0
# The browser tool runs a local Chromium. It is opt-in because it adds about a
# gigabyte to the image; production builds pass --build-arg WITH_BROWSER=1 and
# the tool stays not_configured in the lean image.
RUN apk add --no-cache ca-certificates tzdata wget python3 py3-pip nodejs npm \
	&& if [ "$WITH_BROWSER" = "1" ]; then apk add --no-cache chromium font-noto; fi \
	&& adduser -D -u 1000 goso \
	&& mkdir -p /data \
	&& python3 -m venv /opt/pyenv \
	&& chown -R goso:goso /data /opt/pyenv
ENV PATH="/opt/pyenv/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" \
	PIP_NO_CACHE_DIR=1 \
	PIP_DISABLE_PIP_VERSION_CHECK=1 \
	HOME=/tmp \
	GOSO_BROWSER_BIN=/usr/bin/chromium
COPY --from=build /out/goso-gateway /usr/local/bin/goso-gateway
COPY --from=build /out/goso-backfill /usr/local/bin/goso-backfill
COPY --from=build /out/goso-parity /usr/local/bin/goso-parity
COPY --from=build /out/goso-zcrm-hub /usr/local/bin/goso-zcrm-hub
COPY --from=build /out/goso-vault-links-import /usr/local/bin/goso-vault-links-import
COPY --from=build /out/goso-hook-import /usr/local/bin/goso-hook-import
COPY --from=build /out/goso-mcp-import /usr/local/bin/goso-mcp-import
USER goso
WORKDIR /data
VOLUME /data
EXPOSE 8080
ENV GOSO_PORT=8080 \
	GOSO_HOST=0.0.0.0 \
	GOSO_DB_PATH=/data/goso.db \
	GOSO_ENV=development
HEALTHCHECK --interval=15s --timeout=3s --start-period=8s --retries=3 \
	CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["goso-gateway"]
CMD ["gateway"]
