#!/usr/bin/env bash
# skill-hub 服务器端全链路验收（工单 ACCEPTANCE 对应）
# 用法: bash deploy/acceptance.sh [BASE]   # BASE 默认 http://localhost:8088
# 依赖: bash, curl, git, python3；每步断言独立报 PASS/FAIL，绝不中途静默退出
#
# ⚠️ 本脚本会注册测试账号并上传示例技能。**不要直接指向生产库**（会留垃圾数据）。
#    标准做法：bash deploy/acceptance-iso.sh   （一次性容器承接全部写入，生产 /data 不动）
set -uo pipefail
BASE="${1:-http://localhost:8088}"
DIR="$(cd "$(dirname "$0")" && pwd)"
CJ=$(mktemp); T=$(mktemp -d)
trap 'rm -f "$CJ"; rm -rf "$T"' EXIT
PASS=0; FAIL=0
say() { echo "[$1] $2"; }
ok()  { PASS=$((PASS+1)); say PASS "$1"; }
bad() { FAIL=$((FAIL+1)); say FAIL "$1"; }
jget() { "$PY" -c "import sys,json;d=json.load(sys.stdin);print(eval('d'+sys.argv[1]))" "$1" 2>/dev/null; }
jtrue() { "$PY" -c "import sys,json;d=json.load(sys.stdin);sys.exit(0 if eval('d'+sys.argv[1]) else 1)" "$1" 2>/dev/null; }

command -v python3 >/dev/null 2>&1 || command -v python >/dev/null 2>&1 || { echo "need python3"; exit 2; }
# Windows 商店 python3 stub 兜底：能用则用，不能用换 python
PY=python3
echo '{}' | python3 -c 'import sys,json; json.load(sys.stdin)' 2>/dev/null || PY=python
echo '{}' | "$PY" -c 'import sys,json; json.load(sys.stdin)' 2>/dev/null || { echo "no usable python"; exit 2; }
say .. "BASE=$BASE (py=$PY)"

# 1 健康检查
H=$(curl -s "$BASE/api/v1/healthz")
echo "$H" | grep -q '"ok"' && ok "healthz" || bad "healthz: $H"

# 2 注册（随机用户）。AC1：注册一律普通 user，首注册不再自动成为管理员
U="acc$(date +%s)"
R=$(curl -s -c "$CJ" -X POST "$BASE/api/v1/auth/register" -H 'Content-Type: application/json' \
  -d "{\"username\":\"$U\",\"password\":\"accept-12345\"}")
echo "$R" | grep -q '"id"' && ok "register $U" || bad "register: $R"
echo "$R" | grep -q '"role":"user"' && ok "register role is user (no auto-admin)" || bad "register role must be user: $R"
REG_ADMIN=$(curl -s -b "$CJ" -o /dev/null -w '%{http_code}' "$BASE/api/v1/admin/stats")
[ "$REG_ADMIN" = "403" ] && ok "registered user admin API 403" || bad "registered user admin/stats expected 403 got $REG_ADMIN"

# 3 上传示例包
UP=$(curl -s -b "$CJ" -X POST "$BASE/api/v1/skills" -F "package=@$DIR/sample-package.zip" \
  -F name=sample-skill -F version=0.1.0 -F category=dev -F tags=acceptance -F changelog=验收首版)
echo "$UP" | grep -q '"latest_version":"0.1.0"' && ok "upload v0.1.0" || bad "upload: $UP"

# 4 公开搜索（total>=1 即可）
L=$(curl -s "$BASE/api/v1/skills?query=sample-skill")
echo "$L" | jtrue "['total']>=1" && ok "search hit (total=$(echo "$L" | jget "['total']"))" || bad "search: $L"

# 5 文件树 + 内容预览
F=$(curl -s "$BASE/api/v1/skills/$U/sample-skill/files")
echo "$F" | grep -q 'SKILL.md' && ok "files tree" || bad "files: $F"
RAW=$(curl -s "$BASE/api/v1/skills/$U/sample-skill/raw/SKILL.md")
echo "$RAW" | grep -q 'ACCEPTANCE-MARKER-42' && ok "raw preview" || bad "raw: $RAW"

# 6 下载 zip
curl -s "$BASE/api/v1/skills/$U/sample-skill/download?format=zip" -o "$T/acc.zip"
[ -f "$T/acc.zip" ] && [ $(stat -c%s "$T/acc.zip") -gt 100 ] \
  && ok "download zip $(stat -c%s "$T/acc.zip")B" || bad "download zip"

# 7 在线编辑 → 新版本（stdin 传 MD，避免引号地狱）
MD=$(curl -s "$BASE/api/v1/skills/$U/sample-skill/raw/SKILL.md")
printf '%s' "$MD" | "$PY" -c 'import sys,json; print(json.dumps({"version":"0.2.0","changelog":"acc-edit","skill_md":sys.stdin.read()}))' > "$T/ed.json"
E=$(curl -s -b "$CJ" -X POST "$BASE/api/v1/skills/$U/sample-skill/versions" \
  -H 'Content-Type: application/json' --data @"$T/ed.json")
echo "$E" | grep -q '"version":"0.2.0"' && ok "online edit v0.2.0" || bad "edit: $E"

# 8 回滚（自动 patch+1）
RB=$(curl -s -b "$CJ" -X POST "$BASE/api/v1/skills/$U/sample-skill/rollback/0.1.0" -H 'Content-Type: application/json' -d '{}')
V=$(echo "$RB" | jget "['version']")
[ -n "$V" ] && ok "rollback -> v$V" || bad "rollback: $RB"

# 9 git clone（经 nginx → 网关全链路）
git clone -q "$BASE/git/$U/sample-skill.git" "$T/s" 2>/dev/null \
  && [ -f "$T/s/SKILL.md" ] && ok "git clone single" || bad "git clone single"
git -C "$T/s" tag 2>/dev/null | grep -q "v0.2.0" && ok "tags present" || bad "tags: $(git -C "$T/s" tag 2>/dev/null | tr '\n' ' ')"
git clone -q "$BASE/git/hub.git" "$T/h" 2>/dev/null \
  && [ -d "$T/h/skills/$U" ] && ok "git clone hub" || bad "git clone hub"

# 10 统计
S=$(curl -s "$BASE/api/v1/skills/$U/sample-skill/stats")
echo "$S" | jtrue "['total']>=1" && ok "stats total=$(echo "$S" | jget "['total']")" || bad "stats: $S"

# 11 CLI 一键安装（仓库自带 cli/skillhub.py）
if [ -f "$DIR/../cli/skillhub.py" ]; then
  SKILLHUB_URL="$BASE" "$PY" "$DIR/../cli/skillhub.py" install "$U/sample-skill" --dir "$T/acc-cli" \
    >/dev/null 2>&1 && [ -f "$T/acc-cli/sample-skill/SKILL.md" ] && ok "CLI install" || bad "CLI install"
else
  say SKIP "CLI check（无 cli/ 时跳过）"
fi

# 12 管理后台（admin API）
# 管理员唯一来源是启动环境（BOOTSTRAP_ADMIN_USERNAME/PASSWORD，云端为 admin.env），
# 注册一律创建普通用户，永不产生管理员；管理员只由启动环境指定。
# 由 ADMIN_USER/ADMIN_PASS 提供预置管理员凭据
# （acceptance-iso.sh 启动隔离容器时随机生成并注入）；未提供则跳过管理断言（不判失败）。
ADM_CJ="$T/cj_admin"
ADM_SESSION=""
if [ -n "${ADMIN_USER:-}" ] && [ -n "${ADMIN_PASS:-}" ]; then
  "$PY" -c 'import sys,json; print(json.dumps({"username":sys.argv[1],"password":sys.argv[2]}))' \
    "$ADMIN_USER" "$ADMIN_PASS" > "$T/adm.json"
  ADM_LOGIN=$(curl -s -c "$ADM_CJ" -X POST "$BASE/api/v1/auth/login" -H 'Content-Type: application/json' --data @"$T/adm.json")
  : > "$T/adm.json"
  echo "$ADM_LOGIN" | grep -q '"role":"admin"' && ADM_SESSION="$ADM_CJ" && say INFO "使用预置管理员验证管理后台" \
    || bad "admin login failed: $ADM_LOGIN"
  if [ -n "$ADM_SESSION" ]; then
    # 已配置的管理员用户名不可被注册抢注（应 409）
    SQ=$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/v1/auth/register" -H 'Content-Type: application/json' \
      -d "{\"username\":\"$ADMIN_USER\",\"password\":\"accept-12345\"}")
    [ "$SQ" = "409" ] && ok "configured admin username not squattable (409)" || bad "squat register expected 409 got $SQ"
  fi
fi

if [ -n "$ADM_SESSION" ]; then
  ADM_ST=$(curl -s -b "$ADM_SESSION" "$BASE/api/v1/admin/stats")
  echo "$ADM_ST" | jtrue "['users']>=1" && ok "admin stats users=$(echo "$ADM_ST" | jget "['users']")" || bad "admin stats: $ADM_ST"
  ADM_US=$(curl -s -b "$ADM_SESSION" "$BASE/api/v1/admin/users")
  echo "$ADM_US" | grep -q '"username"' && ok "admin users list" || bad "admin users list: $ADM_US"
  ADM_SK=$(curl -s -b "$ADM_SESSION" "$BASE/api/v1/admin/skills")
  echo "$ADM_SK" | jtrue "['total']>=1" && ok "admin skills list total=$(echo "$ADM_SK" | jget "['total']")" || bad "admin skills: $ADM_SK"
else
  say SKIP "admin 数据断言（未提供 ADMIN_USER/ADMIN_PASS）"
fi

# 权限边界断言（不依赖管理员凭据）
ADM_ANON=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/api/v1/admin/stats")
[ "$ADM_ANON" = "401" ] && ok "admin anonymous 401" || bad "admin anonymous expected 401 got $ADM_ANON"
# 普通用户访问 admin 必须 403（用第二个账号验证）
U2="accuser2$$"
curl -s -o /dev/null -X POST "$BASE/api/v1/auth/register" -H 'Content-Type: application/json' \
  -d "{\"username\":\"$U2\",\"password\":\"accept-12345\"}"
CJ2="$T/cj2"
curl -s -c "$CJ2" -o /dev/null -X POST "$BASE/api/v1/auth/login" -H 'Content-Type: application/json' \
  -d "{\"username\":\"$U2\",\"password\":\"accept-12345\"}"
ADM_403=$(curl -s -o /dev/null -w '%{http_code}' -b "$CJ2" "$BASE/api/v1/admin/stats")
[ "$ADM_403" = "403" ] && ok "admin forbidden for normal user (403)" || bad "admin normal-user expected 403 got $ADM_403"

# 记住我：登录带 remember=true，Cookie Max-Age 必须是 30 天（2592000s）
CJ3="$T/cj3"
RM_HDRS=$(curl -s -D - -c "$CJ3" -o /dev/null -X POST "$BASE/api/v1/auth/login" \
  -H 'Content-Type: application/json' -d "{\"username\":\"$U2\",\"password\":\"accept-12345\",\"remember\":true}")
echo "$RM_HDRS" | grep -qi 'max-age=2592000' && ok "remember-me cookie Max-Age=30d" \
  || bad "remember-me expected Max-Age=2592000, got: $(echo "$RM_HDRS" | grep -i 'set-cookie' | head -1)"
# 不勾选记住我：默认 12h（43200s）
DF_HDRS=$(curl -s -D - -o /dev/null -X POST "$BASE/api/v1/auth/login" \
  -H 'Content-Type: application/json' -d "{\"username\":\"$U2\",\"password\":\"accept-12345\"}")
echo "$DF_HDRS" | grep -qi 'max-age=43200' && ok "default cookie Max-Age=12h" \
  || bad "default expected Max-Age=43200, got: $(echo "$DF_HDRS" | grep -i 'set-cookie' | head -1)"

# 自助修改密码：旧密码错 → 400；正确 → 200 且全部会话失效；新密码可登录
# 新口令每次运行动态生成（满足 ≥8 位校验，避免固定口令字面量被密钥扫描误报）
NEWPW="Np$(date +%s)$$$((RANDOM))"
BAD_OLD=$(curl -s -b "$CJ3" -o /dev/null -w '%{http_code}' -X POST "$BASE/api/v1/auth/password" \
  -H 'Content-Type: application/json' -d "{\"old_password\":\"wrong-pass-000\",\"new_password\":\"$NEWPW\"}")
[ "$BAD_OLD" = "400" ] && ok "change password wrong old (400)" || bad "change pwd wrong-old expected 400 got $BAD_OLD"
CHG=$(curl -s -b "$CJ3" -o /dev/null -w '%{http_code}' -X POST "$BASE/api/v1/auth/password" \
  -H 'Content-Type: application/json' -d "{\"old_password\":\"accept-12345\",\"new_password\":\"$NEWPW\"}")
[ "$CHG" = "200" ] && ok "change password success (200)" || bad "change pwd expected 200 got $CHG"
OLD_DEAD=$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/v1/auth/login" \
  -H 'Content-Type: application/json' -d "{\"username\":\"$U2\",\"password\":\"accept-12345\"}")
[ "$OLD_DEAD" = "401" ] && ok "old password rejected after change (401)" || bad "old pwd expected 401 got $OLD_DEAD"
NEW_OK=$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/v1/auth/login" \
  -H 'Content-Type: application/json' -d "{\"username\":\"$U2\",\"password\":\"$NEWPW\"}")
[ "$NEW_OK" = "200" ] && ok "new password login (200)" || bad "new pwd login expected 200 got $NEW_OK"
# 旧会话必须已失效（改密即全端下线）
CJ3_DEAD=$(curl -s -b "$CJ3" -o /dev/null -w '%{http_code}' "$BASE/api/v1/my/skills")
[ "$CJ3_DEAD" = "401" ] && ok "old session invalidated after change (401)" || bad "old session expected 401 got $CJ3_DEAD"

echo; echo "===== ACCEPTANCE: PASS=$PASS FAIL=$FAIL ====="
[ "$FAIL" -eq 0 ]
