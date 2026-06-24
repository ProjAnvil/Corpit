# ─── 阶段 1: 构建前端 ──────────────────────────────────────
FROM node:22-slim AS web-builder

WORKDIR /build/web
RUN npm install -g bun@latest
COPY web/package.json web/bun.lock ./
RUN bun install --frozen-lockfile
COPY web/ ./
RUN bun run build-only

# ─── 阶段 2: 编译 Go 二进制 ──────────────────────────────────
FROM golang:1.26-bookworm AS go-builder

WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# 覆盖前端构建产物
COPY --from=web-builder /build/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /corpit ./cmd/corpit

# ─── 阶段 3: 精简运行镜像 ──────────────────────────────────
FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata
COPY --from=go-builder /corpit /usr/local/bin/corpit
COPY configs/example.yaml /etc/corpit/example.yaml

# 数据目录
RUN mkdir -p /data
VOLUME /data

# 环境变量默认值
ENV CORPIT_HOME=/data
EXPOSE 8080

ENTRYPOINT ["corpit"]
CMD ["start", "-c", "/etc/corpit/example.yaml"]
