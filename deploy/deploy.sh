#!/usr/bin/env bash
# 服务器端一键部署 + 验收（上传源码后在 /opt/skill-hub 执行）
# 用法: bash deploy/deploy.sh [TAG] [WEB_PORT]   # 默认 v0.1.0 / 8088
set -euo pipefail
cd "$(dirname "$0")"
TAG="${1:-v0.1.0}"
WEB_PORT="${2:-8088}"

echo "== 前置检查 =="
docker info >/dev/null 2>&1 || { echo "docker 未运行 —— 先执行: bash deploy/server-setup.sh"; exit 2; }
docker compose version >/dev/null 2>&1 || { echo "缺少 docker compose 插件"; exit 2; }
# 数据卷预置：容器内以 uid 1000 运行，宿主机目录须可写
mkdir -p data
chown 1000:1000 data

echo "== 构建并启动（TAG=$TAG WEB_PORT=$WEB_PORT，首次构建约 3-5 分钟）=="
TAG="$TAG" WEB_PORT="$WEB_PORT" docker compose up -d --build

echo "== 等待健康检查 =="
HEALTHY=0
for i in $(seq 1 60); do
  # 站点证书通常不含 localhost。仅本机无凭据探测跳过证书校验，禁止经过代理。
  if curl --noproxy '*' -ksf --max-time 3 "https://localhost:${WEB_PORT}/api/v1/healthz" | grep -q '"ok"'; then
    HEALTHY=1; break
  fi
  sleep 3
done
[ "$HEALTHY" = "1" ] || { echo "服务未就绪，查看日志: docker compose -f deploy/docker-compose.yml logs"; exit 3; }
echo "healthz OK"

echo "== 全链路验收（一次性隔离容器，绝不碰生产库）=="
# 验收会创建测试账号并发布示例包，禁止直接对生产端口运行 acceptance.sh。
# acceptance-iso.sh 会自动复用刚部署的 app 镜像，在独立数据卷上跑完即销毁。
IMAGE="skill-hub-app:$TAG" bash acceptance-iso.sh

echo
echo "== 部署完成 =="
echo "访问: https://<证书域名>:${WEB_PORT}  （安全组/防火墙需放行 TCP ${WEB_PORT}）"
