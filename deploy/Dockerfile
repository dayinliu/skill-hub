# skill-hub app 镜像：多阶段构建 → alpine 运行层（03-架构设计 §10）
# 构建：docker build -f deploy/Dockerfile -t skill-hub-app:vX.Y.Z ..（context=仓库根）

# ---- 后端编译（纯 Go，免 CGO）
FROM golang:1.27-alpine AS server
WORKDIR /src
# 国内构建默认走 goproxy.cn；海外构建传 --build-arg GOPROXY=https://proxy.golang.org,direct
ARG GOPROXY=https://goproxy.cn,direct
ENV GOPROXY=${GOPROXY}
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/skillhub .

# ---- 运行层
FROM alpine:3.21
# 注意：alpine 把 git-http-backend 拆进了 git-daemon 子包（pkgs.alpinelinux.org 文件索引确认）
RUN apk add --no-cache git git-daemon ca-certificates tzdata && adduser -D -u 1000 skillhub
COPY --from=server /out/skillhub /usr/local/bin/skillhub
USER skillhub
WORKDIR /app
EXPOSE 8080
ENV PORT=8080 DATA_DIR=/data GIN_MODE=release TZ=Asia/Shanghai
VOLUME ["/data"]
ENTRYPOINT ["/usr/local/bin/skillhub"]
