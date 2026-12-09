# syntax=docker/dockerfile:1

# ---------- 1. 前端构建 ----------
FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json* ./
RUN npm ci --registry=https://registry.npmmirror.com || npm install --registry=https://registry.npmmirror.com
COPY web/ ./
# vite outDir 为 ../internal/web/dist
RUN npm run build

# ---------- 2. 后端构建 ----------
FROM golang:1.26-alpine AS api
WORKDIR /src
ENV CGO_ENABLED=0 GOOS=linux
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=web /src/internal/web/dist ./internal/web/dist
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/booksaver ./cmd/booksaver

# ---------- 3. 运行镜像 ----------
FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /
COPY --from=api /out/booksaver /booksaver
ENV BOOKSAVER_ADDR=:8080 \
    BOOKSAVER_DB=/data/booksaver.db \
    BOOKSAVER_WEB_DIR=
EXPOSE 8080
VOLUME ["/data"]
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
  CMD ["/booksaver", "healthcheck"]
ENTRYPOINT ["/booksaver"]
CMD ["serve"]
