# Build stage — compiles the three TunAPI binaries (pure Go, no CGO).
FROM golang:1.21-alpine AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ENV CGO_ENABLED=0
RUN go build -ldflags="-s -w" -o /out/tuna-server ./cmd/tunapi \
 && go build -ldflags="-s -w" -o /out/tuna-agent  ./cmd/tunagent \
 && go build -ldflags="-s -w" -o /out/tuna         ./cmd/tunctl

# Runtime stage — minimal image running TunaHub (the server).
FROM alpine:3.20

RUN apk add --no-cache ca-certificates \
 && adduser -D -u 10001 tunapi \
 && mkdir -p /etc/tunapi && chown tunapi /etc/tunapi

COPY --from=build /out/tuna-server /usr/local/bin/tuna-server
COPY --from=build /out/tuna-agent  /usr/local/bin/tuna-agent
COPY --from=build /out/tuna        /usr/local/bin/tuna

USER tunapi

ENV TUNAPI_PORT=8443
EXPOSE 8443

ENTRYPOINT ["/usr/local/bin/tuna-server"]
