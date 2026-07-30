# Multi-stage Dockerfile for API Gateway & Mock Upstream
FROM golang:alpine AS builder

ENV GOTOOLCHAIN=auto

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-w -s" -o /out/gateway ./cmd/gateway
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-w -s" -o /out/mockupstream ./cmd/mockupstream

FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata

WORKDIR /app

COPY --from=builder /out/gateway /app/gateway
COPY --from=builder /out/mockupstream /app/mockupstream
COPY configs /app/configs

EXPOSE 8080 9090 9000

CMD ["/app/gateway", "-config", "configs/gateway.docker.yaml"]
