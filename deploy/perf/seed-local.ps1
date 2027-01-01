#!/usr/bin/env pwsh
<#
.SYNOPSIS
  skill-hub 本地基线验证配套：起隔离后端实例 + API 种子数据（perf 测试前置）。

.DESCRIPTION
  1. 清空 deploy/perf/.perf-data（SQLite + git 镜像 + 技能包全部隔离在这里）
  2. go build 出独立二进制并后台启动：PORT=18081 DATA_DIR=<.perf-data> GIN_MODE=test
  3. healthz 就绪后种数据：
     - 注册 perfuser（读场景详情链 owner）+ perf_1..perf_10（写场景登录账号），密码 Perf#Pass123
     - 用 deploy/sample-package.zip 发布 perf-skill-1/2/3（description 含常见英文词供搜索）
  4. 成功后后端保持运行（供 run-perf.ps1 压测）；失败时 try/catch 自动清理。

  ⚠️ 与任务书的差异说明：任务书写"结束时 kill 后端"，但压测必须接着跑，故成功时保持运行，
     用 `./seed-local.ps1 -Stop` 收尾（杀进程 + 删 .perf-data，即"用完即清"）。

  频控适配：register/login 共享按 IP 令牌桶（30次/分钟·burst 10），种子脚本所有认证调用
  之间 sleep 2s，避免 429。

.EXAMPLE
  ./seed-local.ps1              # 起实例 + 种子
  ./seed-local.ps1 -Stop        # 收尾：杀后端 + 删 .perf-data
#>
[CmdletBinding()]
param(
    [int]$Port = 18081,
    [string]$DataDir = '',
    [switch]$Stop
)

$ErrorActionPreference = 'Stop'
$perfDir  = $PSScriptRoot
$repoRoot = Split-Path -Parent (Split-Path -Parent $perfDir)   # 仓库根目录
$serverDir = Join-Path $repoRoot 'server'
$zipPath  = Join-Path $repoRoot 'deploy\sample-package.zip'
if (-not $DataDir) { $DataDir = Join-Path $perfDir '.perf-data' }
$Base = "http://localhost:$Port"
$SeedPassword = 'Perf#Pass123'

function Stop-Backend([string]$dir) {
    $pidFile = Join-Path $dir 'backend.pid'
    if (Test-Path $pidFile) {
        $procId = (Get-Content $pidFile -ErrorAction SilentlyContinue | Select-Object -First 1)
        if ($procId -match '^\d+$') {
            $proc = Get-Process -Id $procId -ErrorAction SilentlyContinue
            if ($proc) {
                Write-Host "停止后端进程 PID=$procId"
                Stop-Process -Id $procId -Force -ErrorAction SilentlyContinue
                Start-Sleep -Milliseconds 800
            }
        }
        Remove-Item $pidFile -Force -ErrorAction SilentlyContinue
    }
}

function Test-PortBusy([int]$p) {
    $client = New-Object Net.Sockets.TcpClient
    try {
        $ar = $client.BeginConnect('127.0.0.1', $p, $null, $null)
        $ok = $ar.AsyncWaitHandle.WaitOne(500) -and $client.Connected
        return $ok
    } finally { $client.Close() }
}

# ---------- 收尾模式 ----------
if ($Stop) {
    Stop-Backend $DataDir
    if (Test-Path $DataDir) {
        Remove-Item -Recurse -Force $DataDir
        Write-Host "已删除 $DataDir"
    }
    Write-Host "收尾完成。"
    exit 0
}

# ---------- 前置检查 ----------
foreach ($tool in 'go', 'curl.exe') {
    if (-not (Get-Command $tool -ErrorAction SilentlyContinue)) { Write-Error "缺少工具：$tool" }
}
if (-not (Test-Path $zipPath)) { Write-Error "找不到示例包：$zipPath" }
if (Test-PortBusy $Port) {
    Write-Error "端口 $Port 已被占用（可能上次实例未收尾）。先执行：./seed-local.ps1 -Stop"
}

# ---------- 主流程（失败自动清理） ----------
$procObj = $null
try {
    # 1. 清空数据目录（隔离基线：每次种子都是干净库）
    if (Test-Path $DataDir) { Remove-Item -Recurse -Force $DataDir }
    New-Item -ItemType Directory -Force -Path $DataDir | Out-Null

    # 2. 编译独立二进制（不用 go run：其子进程无法被 Stop-Process 直接杀掉）
    $exe = Join-Path $DataDir 'skillhub-perf.exe'
    Write-Host "[1/5] 编译后端 → $exe"
    Push-Location $serverDir
    try { go build -o $exe . } finally { Pop-Location }
    if ($LASTEXITCODE -ne 0) { throw "go build 失败（exit=$LASTEXITCODE）" }

    # 3. 后台启动
    Write-Host "[2/5] 启动后端 PORT=$Port DATA_DIR=$DataDir GIN_MODE=test"
    $logOut = Join-Path $DataDir 'backend.stdout.log'
    $logErr = Join-Path $DataDir 'backend.stderr.log'
    $env:PORT = "$Port"; $env:DATA_DIR = $DataDir; $env:GIN_MODE = 'test'
    try {
        $procObj = Start-Process -FilePath $exe -PassThru -WindowStyle Hidden `
            -RedirectStandardOutput $logOut -RedirectStandardError $logErr
    } finally {
        Remove-Item Env:PORT, Env:DATA_DIR, Env:GIN_MODE -ErrorAction SilentlyContinue
    }
    Set-Content -Path (Join-Path $DataDir 'backend.pid') -Value $procObj.Id
    Write-Host "      后端 PID=$($procObj.Id)（已记入 backend.pid；收尾用 ./seed-local.ps1 -Stop）"

    # 4. 等待 healthz 就绪
    Write-Host "[3/5] 等待 healthz 就绪（最多 120s）..."
    $ready = $false
    for ($i = 0; $i -lt 120; $i++) {
        if ($procObj.HasExited) {
            Get-Content $logErr -Tail 20 -ErrorAction SilentlyContinue | ForEach-Object { Write-Host "      | $_" }
            throw "后端进程提前退出（exit=$($procObj.ExitCode)），日志见 $logErr"
        }
        try {
            $h = Invoke-RestMethod -Uri "$Base/api/v1/healthz" -TimeoutSec 2
            if ($h.status -eq 'ok') { $ready = $true; break }
        } catch { Start-Sleep -Milliseconds 900 }
    }
    if (-not $ready) { throw "healthz 120s 未就绪" }
    Write-Host "      就绪。"

    # 5. API 种子（认证调用之间 sleep 2s，避开 IP 限流 30/min·burst 10）
    Write-Host "[4/5] 种子数据..."
    $jar = Join-Path $DataDir 'cookies-perfuser.txt'
    $tmp = Join-Path $DataDir 'seed-tmp'
    New-Item -ItemType Directory -Force -Path $tmp | Out-Null

    function Invoke-JsonPost([string]$Path, [hashtable]$Body, [string]$CookieJar) {
        $file = Join-Path $tmp ("req-" + [guid]::NewGuid().ToString('N') + ".json")
        ($Body | ConvertTo-Json -Compress) | Set-Content -Path $file -Encoding utf8NoBOM
        $curlArgs = @('-s','-S','--max-time','30','-X','POST','-H','Content-Type: application/json','--data',"@$file","$Base$Path")
        if ($CookieJar) { $curlArgs += @('-c', $CookieJar, '-b', $CookieJar) }
        $raw = & curl.exe @curlArgs
        if ($LASTEXITCODE -ne 0) { throw "POST $Path curl exit=$LASTEXITCODE out=$raw" }
        Remove-Item $file -Force -ErrorAction SilentlyContinue
        try { return $raw | ConvertFrom-Json } catch { throw "POST $Path 响应非 JSON: $raw" }
    }

    # 5a. perfuser（读场景详情链 owner；任务书写的 u1 不满足服务端用户名正则 ≥3 位，改用 perfuser）
    Write-Host "      注册 perfuser ..."
    $r = Invoke-JsonPost '/api/v1/auth/register' @{ username = 'perfuser'; password = $SeedPassword } $null
    if (-not $r.id) { throw "注册 perfuser 失败: $($r | ConvertTo-Json -Compress)" }
    Start-Sleep -Seconds 2

    # 5b. perf_1..perf_10（写场景 TG-B 登录账号，用户名 perf_${__threadNum}）
    foreach ($n in 1..10) {
        Write-Host "      注册 perf_$n ..."
        $r = Invoke-JsonPost '/api/v1/auth/register' @{ username = "perf_$n"; password = $SeedPassword } $null
        if (-not $r.id) { throw "注册 perf_$n 失败: $($r | ConvertTo-Json -Compress)" }
        Start-Sleep -Seconds 2
    }

    # 5c. 登录 perfuser 拿会话 Cookie
    Write-Host "      登录 perfuser ..."
    $r = Invoke-JsonPost '/api/v1/auth/login' @{ username = 'perfuser'; password = $SeedPassword } $jar
    if (-not $r.id) { throw "登录 perfuser 失败: $($r | ConvertTo-Json -Compress)" }
    Start-Sleep -Seconds 2

    # 5d. 发布 3 个种子技能（description 含常见英文词，供随机搜索有几率 LIKE/FTS 命中）
    $seedSkills = @(
        @{ name = 'perf-skill-1'; desc = 'code review workflow notes for pull request automation' },
        @{ name = 'perf-skill-2'; desc = 'deployment runbook for release checklist and testing' },
        @{ name = 'perf-skill-3'; desc = 'database query optimization guide for api performance' }
    )
    foreach ($s in $seedSkills) {
        Write-Host "      发布 $($s.name) ..."
        $raw = & curl.exe -s -S --max-time 120 -b $jar -X POST "$Base/api/v1/skills" `
            -F "package=@$zipPath;type=application/zip" `
            -F "name=$($s.name)" -F "version=0.1.0" `
            -F "display_name=$($s.name)" -F "description=$($s.desc)" `
            -F "visibility=public" -F "changelog=perf seed"
        if ($LASTEXITCODE -ne 0) { throw "发布 $($s.name) curl exit=$LASTEXITCODE" }
        $pub = $raw | ConvertFrom-Json
        if (-not $pub.skill.id) { throw "发布 $($s.name) 失败: $raw" }
        Start-Sleep -Seconds 2
    }

    # 6. 种子自检：列表 total>=3、详情 200、raw 含验收标记
    Write-Host "[5/5] 种子自检 ..."
    $list = Invoke-RestMethod -Uri "$Base/api/v1/skills?page=1&size=50" -TimeoutSec 10
    if ($list.total -lt 3) { throw "种子后列表 total=$($list.total) < 3" }
    $det = Invoke-RestMethod -Uri "$Base/api/v1/skills/perfuser/perf-skill-1" -TimeoutSec 10
    if ($det.name -ne 'perf-skill-1') { throw "详情接口异常: $($det | ConvertTo-Json -Compress)" }
    $rawMd = & curl.exe -s --max-time 10 "$Base/api/v1/skills/perfuser/perf-skill-1/raw/SKILL.md"
    if ("$rawMd" -notmatch 'ACCEPTANCE-MARKER-42') { throw "raw/SKILL.md 未含验收标记" }

    Write-Host ""
    Write-Host "✅ 本地实例就绪：" -ForegroundColor Green
    Write-Host "    Base       : $Base"
    Write-Host "    种子技能    : perfuser/perf-skill-1..3（公开）"
    Write-Host "    登录账号    : perf_1..perf_10 / perfuser，密码 $SeedPassword"
    Write-Host "    数据目录    : $DataDir（收尾 -Stop 时删除）"
    Write-Host ""
    Write-Host "下一步："
    Write-Host "  ./run-perf.ps1 -Plan read -VusOverride 5 -DurationOverride 60     # 读冒烟"
    Write-Host "  ./run-perf.ps1 -Plan read                                         # 读完整"
    Write-Host "  ./run-perf.ps1 -Plan write-iso -VusOverride 5 -DurationOverride 60 # 写冒烟"
    Write-Host "  ./run-perf.ps1 -Plan write-iso                                    # 写完整"
    Write-Host "  ./seed-local.ps1 -Stop                                            # 收尾（杀进程+删数据）"
    exit 0
}
catch {
    Write-Host "❌ 种子失败：$($_.Exception.Message)" -ForegroundColor Red
    if ($procObj -and -not $procObj.HasExited) { Stop-Process -Id $procObj.Id -Force -ErrorAction SilentlyContinue }
    Stop-Backend $DataDir
    if (Test-Path $DataDir) { Remove-Item -Recurse -Force $DataDir -ErrorAction SilentlyContinue }
    exit 1
}
