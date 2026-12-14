# syntax=docker/dockerfile:1

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/dudu ./cmd/dudu \
 && mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/dudu /dudu
# Pasta do banco SQLite, já com dono "nonroot" para o volume herdar a permissão.
COPY --from=build --chown=65532:65532 /out/data /data
ENV DB_PATH=/data/dudu.db
VOLUME ["/data"]
USER nonroot:nonroot
ENTRYPOINT ["/dudu"]
