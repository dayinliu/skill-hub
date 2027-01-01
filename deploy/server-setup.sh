#!/usr/bin/env bash
# skill-hub 服务器一次性环境准备（单机 Docker Compose 部署）
# 以 root 在服务器上执行：bash deploy/server-setup.sh
set -euo pipefail

echo "== 1. 基础信息 =="
uname -a
free -m | head -2
df -h / | tail -1

echo "== 2. Docker 检查/安装 =="
if command -v docker >/dev/null 2>&1; then
  echo "docker already: $(docker --version)"
else
  # 阿里云内网 yum 源安装（CentOS/Alibaba Cloud Linux）
  if command -v dnf >/dev/null 2>&1 || command -v yum >/dev/null 2>&1; then
    yum install -y docker-ce docker-ce-cli containerd.io docker-compose-plugin \
      || dnf install -y docker-ce docker-ce-cli containerd.io docker-compose-plugin \
      || (curl -fsSL https://get.docker.com | sh)
  else
    curl -fsSL https://get.docker.com | sh
  fi
  systemctl enable --now docker
fi
docker compose version || docker-compose --version

echo "== 3. Docker Hub 加速镜像 =="
mkdir -p /etc/docker
if [ ! -f /etc/docker/daemon.json ] || ! grep -q registry-mirrors /etc/docker/daemon.json; then
  cat > /etc/docker/daemon.json <<'JSON'
{
  "registry-mirrors": [
    "https://docker.1ms.run",
    "https://docker.m.daocloud.io",
    "https://dockerproxy.net"
  ],
  "log-driver": "json-file",
  "log-opts": { "max-size": "10m", "max-file": "3" }
}
JSON
  systemctl restart docker
fi
docker info | grep -A3 -i mirrors || true

echo "== 4. 时区 =="
timedatectl set-timezone Asia/Shanghai 2>/dev/null || true

echo "== 5. 数据目录 =="
mkdir -p /opt/skill-hub/deploy
echo "上传源码到 /opt/skill-hub，按 README 配置证书和管理员环境变量后，在仓库根目录执行 bash deploy/deploy.sh"
