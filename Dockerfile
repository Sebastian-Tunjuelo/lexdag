# syntax=docker/dockerfile:1

FROM golang:1.27.5-alpine AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/

ARG LEXDAG_VERSION=0.4.0
RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags="-s -w -X main.version=${LEXDAG_VERSION}" \
    -o /out/lexdagd \
    ./cmd/lexdagd

FROM gcr.io/distroless/static-debian12:nonroot AS runtime

COPY --from=builder /out/lexdagd /usr/local/bin/lexdagd

USER nonroot:nonroot
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
    CMD ["/usr/local/bin/lexdagd", "healthcheck"]

ENTRYPOINT ["/usr/local/bin/lexdagd"]
