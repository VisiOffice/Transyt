FROM node:22-alpine AS web-builder
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.24-alpine AS go-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/transyt ./cmd/transyt

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app

COPY --from=go-builder /out/transyt /usr/local/bin/transyt
COPY --from=web-builder /web/dist /app/web

ENV STATIC_UI_DIR=/app/web
EXPOSE 8080 8081
USER nobody:nobody
ENTRYPOINT ["/usr/local/bin/transyt"]
