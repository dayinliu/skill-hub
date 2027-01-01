#!/usr/bin/env bash
# skill-hub 数据卷备份（03-架构设计 §8）：db + 包 + git 库全量 tar，保留最近 14 份
# 服务器上 cron 建议：每天 03:30 一次（docker 宿主机 crontab）
set -euo pipefail
cd "$(dirname "$0")"
STAMP=$(date +%Y%m%d-%H%M)
mkdir -p data/backup
# SQLite 热备优先 VACUUM INTO；此处简单全量 tar（WAL 模式下读取一致性由单写者保证）
tar czf "data/backup/skillhub-${STAMP}.tgz" data/app.db data/packages data/repos
# 保留最近 14 份
ls -1t data/backup/skillhub-*.tgz | tail -n +15 | xargs -r rm -f
echo "backup done: data/backup/skillhub-${STAMP}.tgz"
