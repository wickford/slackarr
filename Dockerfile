FROM golang:1.27.4-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -buildvcs=false \
    -ldflags="-s -w -X github.com/wickford/slackarr/internal/cli.version=${VERSION}" \
    -o /out/slackarr ./cmd/slackarr

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -g 10001 slackarr \
    && adduser -D -u 10001 -G slackarr -h /home/slackarr slackarr \
    && mkdir -p /home/slackarr/.slackarr \
    && chown slackarr:slackarr /home/slackarr/.slackarr \
    && chmod 700 /home/slackarr/.slackarr
COPY --from=build /out/slackarr /usr/local/bin/slackarr
USER slackarr
WORKDIR /home/slackarr
EXPOSE 8787
HEALTHCHECK --interval=30s --timeout=10s --start-period=15s --retries=3 \
    CMD slackarr status | grep -q '^Daemon:  running'
CMD ["slackarr", "daemon"]
