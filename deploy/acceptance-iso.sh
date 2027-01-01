#!/usr/bin/env bash
# 隔离验收：起一次性容器（独立数据目录，不挂生产卷），跑完即销毁。
#
# 为什么需要它：
#   acceptance.sh 会注册测试账号、上传示例技能，直接对着生产库跑会在生产数据里留垃圾。
#   本脚本用一次性容器承接全部测试写入，生产 /data 一个字节都不会动。
#
# 用法：
#   bash deploy/acceptance-iso.sh              # 用当前 compose 在跑的 app 镜像
#   IMAGE=skill-hub-app:v0.2.0 bash deploy/acceptance-iso.sh
#   ISO_PORT=18099 bash deploy/acceptance-iso.sh
#
# 管理员：启动容器时通过 BOOTSTRAP_ADMIN_USERNAME/PASSWORD 注入随机预置管理员（注册不再
# 自动提权），并作为 ADMIN_USER/ADMIN_PASS 传给 acceptance.sh 跑管理后台断言；口令不回显。
set -euo pipefail

DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PORT="${ISO_PORT:-18088}"
NAME="skillhub-accept-$$"
IMAGE="${IMAGE:-}"

# 默认复用生产正在运行的 app 镜像（保证测的就是线上这版代码）
if [ -z "$IMAGE" ]; then
  CID="$(docker ps --filter 'label=com.docker.compose.service=app' --format '{{.ID}}' | head -1)"
  if [ -n "$CID" ]; then
    IMAGE="$(docker inspect -f '{{.Config.Image}}' "$CID")"
  fi
fi
if [ -z "$IMAGE" ]; then
  echo "[ERR] 未找到 app 镜像：请先 docker compose build，或用 IMAGE=... 指定" >&2
  exit 1
fi

cleanup() { docker rm -f "$NAME" >/dev/null 2>&1 || true; }
trap cleanup EXIT INT TERM

echo "[..] 一次性容器 $NAME ← $IMAGE"
# 注意：不挂任何生产卷 —— /data 用 tmpfs，数据只在内存里，容器销毁即彻底消失
ADMIN_USER="admin"
ADMIN_PASS="Adm-$(date +%s)-$$-$RANDOM"
docker run -d --name "$NAME" \
  -p "127.0.0.1:${PORT}:8080" \
  --tmpfs /data:rw,size=256m,uid=1000,gid=1000,mode=0755 \
  -e PORT=8080 -e DATA_DIR=/data -e GIN_MODE=release -e TZ=Asia/Shanghai \
  -e BOOTSTRAP_ADMIN_USERNAME="$ADMIN_USER" -e BOOTSTRAP_ADMIN_PASSWORD="$ADMIN_PASS" \
  "$IMAGE" >/dev/null

ready=0
for _ in $(seq 1 60); do
  if curl -fsS "http://127.0.0.1:${PORT}/api/v1/healthz" >/dev/null 2>&1; then ready=1; break; fi
  # 容器若已退出，立即失败并输出日志
  if [ -z "$(docker ps -q --filter "name=^${NAME}$")" ]; then break; fi
  sleep 0.5
done
if [ "$ready" != 1 ]; then
  echo "[ERR] 一次性容器未就绪，日志尾部：" >&2
  docker logs "$NAME" 2>&1 | tail -20 >&2
  exit 1
fi

echo "[OK] 隔离实例就绪：http://127.0.0.1:${PORT}（数据不落盘）"
echo

set +e
ADMIN_USER="$ADMIN_USER" ADMIN_PASS="$ADMIN_PASS" bash "$DIR/acceptance.sh" "http://127.0.0.1:${PORT}"
RC=$?
set -e

echo
echo "[..] 销毁一次性容器（测试数据随之消失，生产库未受影响）"
exit "$RC"