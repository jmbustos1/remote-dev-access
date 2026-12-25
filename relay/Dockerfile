# Imagen del relay. Se construye desde la raíz del repo (necesita core/):
#   docker build -f relay/Dockerfile -t rda-relay .
FROM golang:1.26-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY core ./core
COPY relay ./relay
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /rda-relay ./relay

# Alpine mínimo: solo hacen falta los certificados raíz (para hablar con DynamoDB).
FROM public.ecr.aws/docker/library/alpine:3.21
RUN apk add --no-cache ca-certificates && adduser -D -H -u 10001 relay
COPY --from=builder /rda-relay /usr/local/bin/rda-relay
USER relay
EXPOSE 47800/udp
ENTRYPOINT ["rda-relay"]
