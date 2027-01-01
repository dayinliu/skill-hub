#!/usr/bin/env pwsh
<#
.SYNOPSIS
  skill-hub JMeter 性能基线运行器（读/写-隔离 两套计划）。

.DESCRIPTION
  流程：清理旧产物 → jmeter.bat -n -t <jmx> -l results.jtl -e -o report
        → 解析 report/statistics.json → 按场景断言 错误率<1% 且 P95<阈值 → 任一超标 exit 1。

  安全红线：
    - -Plan write-iso 只允许打本机回环目标（localhost / 127.x.x.x / ::1，不分大小写）——
      写场景会注册账号、发布技能包，指到远端实例即污染其数据。非回环目标默认拒绝启动，
      确认是自有隔离实例后可用 -AllowRemote 显式放行。
    - read 计划打远端不得超过 20 VU / 3min 且需项目负责人知情（本脚本不阻止，责任在使用者）。

  工具路径：JMeter 与 JDK 根目录默认取环境变量 JMETER_HOME / JAVA_HOME，
  也可分别用 -JMeterHome / -JavaHome 覆盖。

.EXAMPLE
  ./run-perf.ps1 -Plan read                                            # 完整 20/10/10 VU × 180s
  ./run-perf.ps1 -Plan read -VusOverride 5 -DurationOverride 60        # 冒烟
  ./run-perf.ps1 -Plan write-iso                                       # 写场景（默认 10 VU × 180s）
  ./run-perf.ps1 -Plan read -P95Ms 500 -MaxErrorPct 0.5                # 收紧阈值
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [ValidateSet('read', 'write-iso')]
    [string]$Plan,

    # 目标基址。默认本地隔离实例（seed-local.ps1 起的服务）。
    [string]$BaseUrl = 'http://localhost:18081',

    # 冒烟用：>0 时覆盖所有线程组 VU 数（read: list/search/detail 全部；write: register/publish 全部）
    [int]$VusOverride = 0,

    # 冒烟用：>0 时覆盖场景时长（秒），仅对持续型线程组生效
    [int]$DurationOverride = 0,

    # P95 阈值（毫秒）。0 = 默认：read 800 / write-iso 2000
    [int]$P95Ms = 0,

    # 错误率上限（百分比）。默认 1.0（严格小于）
    [double]$MaxErrorPct = 1.0,

    # JMeter / JDK 根目录：默认取环境变量 JMETER_HOME / JAVA_HOME，可在此覆盖
    [string]$JMeterHome = $env:JMETER_HOME,
    [string]$JavaHome   = $env:JAVA_HOME,

    # 显式放行 write-iso 打非本机回环目标（仅限自有隔离实例；远端库会被注册/发布污染）
    [switch]$AllowRemote
)

$ErrorActionPreference = 'Stop'
$perfDir = $PSScriptRoot

# ---------- 前置检查 ----------
if (-not $JMeterHome) { Write-Error "未指定 JMeter 目录：请设置环境变量 JMETER_HOME，或用 -JMeterHome <JMeter 根目录> 指定" }
if (-not $JavaHome)   { Write-Error "未指定 JDK 目录：请设置环境变量 JAVA_HOME，或用 -JavaHome <JDK 根目录> 指定" }
$jmeterBat = Join-Path $JMeterHome 'bin\jmeter.bat'
if (-not (Test-Path $jmeterBat)) { Write-Error "找不到 JMeter（bin\jmeter.bat 不存在）：请检查 JMETER_HOME / -JMeterHome" }
if (-not (Test-Path (Join-Path $JavaHome 'bin\java.exe'))) { Write-Error "找不到 JDK（bin\java.exe 不存在）：请检查 JAVA_HOME / -JavaHome" }

$jmx = Join-Path $perfDir "perf-$Plan.jmx"
if (-not (Test-Path $jmx)) { Write-Error "找不到计划文件: $jmx" }

# ---------- 目标解析 + 安全红线 ----------
$uri = [uri]$BaseUrl
$protocol = $uri.Scheme
$host_ = $uri.Host
$port = if ($uri.IsDefaultPort) { 80 } else { $uri.Port }
if ($protocol -notin @('http', 'https')) { Write-Error "BaseUrl 协议异常: $BaseUrl" }

if ($Plan -eq 'write-iso') {
    # 回环判定（通用规则，从严）：主机名为 localhost（不分大小写），或主机是回环 IP 字面量（用 IPAddress.IsLoopback 判定，兼容 PowerShell 5.1 把 ::1 展开成长写的形式）
    $hostLower = $host_.ToLowerInvariant()
    $loopIp = $null
    $isLoopback = ($hostLower -eq 'localhost') -or ([System.Net.IPAddress]::TryParse($hostLower.Trim('[', ']'), [ref]$loopIp) -and [System.Net.IPAddress]::IsLoopback($loopIp))
    if (-not $isLoopback -and -not $AllowRemote) {
        Write-Host ''
        Write-Host '⛔ 安全红线：write-iso 计划禁止指向非本机回环目标！' -ForegroundColor Red
        Write-Host "   目标 = $BaseUrl（host = $host_，不是 localhost / 127.x.x.x / ::1）" -ForegroundColor Red
        Write-Host '   写场景会注册账号、发布技能包，直接污染目标实例的数据。' -ForegroundColor Red
        Write-Host '   本地隔离实例请用默认 http://localhost:18081（先跑 ./seed-local.ps1）。' -ForegroundColor Red
        Write-Host '   如确认目标是自有隔离实例，可用 -AllowRemote 显式放行。' -ForegroundColor Red
        exit 1
    }
    if (-not $isLoopback) {
        Write-Host "⚠️  -AllowRemote 已放行非回环目标 $BaseUrl —— 请确认这是自有隔离实例！" -ForegroundColor Yellow
    }
    else {
        Write-Host "⚠️  write-iso 计划目标 = $BaseUrl —— 请再次确认这是隔离实例！" -ForegroundColor Yellow
    }
}

# ---------- 阈值 ----------
$defaultP95 = if ($Plan -eq 'read') { 800 } else { 2000 }
$p95Threshold = if ($P95Ms -gt 0) { $P95Ms } else { $defaultP95 }

# ---------- 参数映射到 -J 属性 ----------
$jProps = @(
    "-Jprotocol=$protocol", "-Jhost=$host_", "-Jport=$port"
)
if ($Plan -eq 'write-iso') {
    # 发布采样器的上传包：自动指向仓库内 deploy/sample-package.zip（jmx 的 pkgfile 属性可覆盖）
    $pkg = Join-Path $perfDir '..\sample-package.zip'
    if (Test-Path $pkg) { $jProps += "-Jpkgfile=$pkg" }
}
$duration = if ($DurationOverride -gt 0) { $DurationOverride } else { 0 }
$rampup = 30
if ($duration -gt 0 -and $duration -lt 120) { $rampup = [Math]::Min(15, [int][Math]::Floor($duration / 2)) }

if ($Plan -eq 'read') {
    $vusList = if ($VusOverride -gt 0) { $VusOverride } else { 20 }
    $vusSearch = if ($VusOverride -gt 0) { $VusOverride } else { 10 }
    $vusDetail = if ($VusOverride -gt 0) { $VusOverride } else { 10 }
    $jProps += "-JvusList=$vusList", "-JvusSearch=$vusSearch", "-JvusDetail=$vusDetail"
    if ($duration -gt 0) { $jProps += "-Jduration=$duration" }
    Write-Host "read 计划: list=$vusList VU, search=$vusSearch VU, detail=$vusDetail VU, duration=$(if($duration -gt 0){$duration}else{'180(默认)'})s, rampup=${rampup}s"
}
else {
    $vusReg = if ($VusOverride -gt 0) { $VusOverride } else { 10 }
    $vusPub = if ($VusOverride -gt 0) { $VusOverride } else { 10 }
    if ($vusPub -gt 10) { Write-Warning "vusPub=$vusPub > 10：登录账号只有 perf_1..perf_10（seed-local.ps1 种子），多出的线程登录会 401 拉高错误率。" }
    $jProps += "-JvusReg=$vusReg", "-JvusPub=$vusPub", "-Jrampup=$rampup"
    if ($duration -gt 0) { $jProps += "-Jduration=$duration" }
    Write-Host "write-iso 计划: register=$vusReg VU(每线程1次), publish=$vusPub VU, duration=$(if($duration -gt 0){$duration}else{'180(默认)'})s, rampup=${rampup}s"
}

# ---------- 清理旧产物（jtl 删旧、report 目录先清空） ----------
$outDir = Join-Path $perfDir "results\$Plan"
$jtl = Join-Path $outDir 'results.jtl'
$reportDir = Join-Path $outDir 'report'
New-Item -ItemType Directory -Force -Path $outDir | Out-Null
if (Test-Path $jtl) { Remove-Item -Force $jtl }
if (Test-Path $reportDir) { Remove-Item -Recurse -Force $reportDir }

# ---------- 运行 JMeter ----------
$env:JAVA_HOME = $JavaHome
Write-Host "JAVA_HOME = $env:JAVA_HOME"
Write-Host "jmeter -n -t $(Split-Path $jmx -Leaf) -l results\$Plan\results.jtl -e -o results\$Plan\report $($jProps -join ' ')"
Write-Host ""

& $jmeterBat -n -t $jmx -l $jtl -e -o $reportDir @jProps
$jmeterExit = $LASTEXITCODE
if ($jmeterExit -ne 0) {
    Write-Error "JMeter 进程异常退出（exit=$jmeterExit），请查看上方日志与 results\$Plan\ 目录。"
}

# ---------- 解析 statistics.json ----------
$statsPath = Join-Path $reportDir 'statistics.json'
if (-not (Test-Path $statsPath)) { Write-Error "未生成 $statsPath（报告可能未完成）" }
$stats = Get-Content $statsPath -Raw | ConvertFrom-Json

$rows = @()
$overall = $null
foreach ($prop in $stats.PSObject.Properties) {
    $r = $prop.Value
    if ($null -eq $r.transaction) { continue }
    if ($r.transaction -eq 'Total') { $overall = $r; continue }
    $rows += [pscustomobject]@{
        Label      = $r.transaction
        Samples    = [long]$r.sampleCount
        ErrorPct   = [math]::Round([double]$r.errorPct, 3)
        Rps        = [math]::Round([double]$r.throughput, 2)
        P50Ms      = [math]::Round([double]$r.medianResTime, 1)
        P95Ms      = [math]::Round([double]$r.pct2ResTime, 1)
        P99Ms      = [math]::Round([double]$r.pct3ResTime, 1)
        MeanMs     = [math]::Round([double]$r.meanResTime, 1)
    }
}
$rows = $rows | Sort-Object Label
if ($rows.Count -eq 0) { Write-Error "statistics.json 中无场景数据" }

# ---------- 输出表格 + 阈值判定 ----------
Write-Host ""
Write-Host "================ 基线结果（目标 $BaseUrl，P95 阈值 ${p95Threshold}ms，错误率上限 ${MaxErrorPct}%） ================" -ForegroundColor Cyan
$fmt = '{0,-22} {1,9} {2,9} {3,9} {4,9} {5,9} {6,9} {7,10} {8,6}'
Write-Host ($fmt -f '场景', '样本数', '错误率%', 'RPS', 'P50(ms)', 'P95(ms)', 'P99(ms)', '均值(ms)', '判定')
Write-Host ('-' * 105)
$failed = @()
foreach ($r in $rows) {
    $errOk = $r.ErrorPct -lt $MaxErrorPct
    $p95Ok = $r.P95Ms -lt $p95Threshold
    $verdict = if ($errOk -and $p95Ok) { 'PASS' } else { 'FAIL' }
    if ($verdict -eq 'FAIL') { $failed += "$($r.Label)(err=$($r.ErrorPct)% p95=$($r.P95Ms)ms)" }
    Write-Host ($fmt -f $r.Label, $r.Samples, $r.ErrorPct, $r.Rps, $r.P50Ms, $r.P95Ms, $r.P99Ms, $r.MeanMs, $verdict) -ForegroundColor $(if ($verdict -eq 'PASS') { 'Green' } else { 'Red' })
}
if ($overall) {
    Write-Host ('-' * 105)
    Write-Host ($fmt -f 'Total(汇总)', [long]$overall.sampleCount, [math]::Round([double]$overall.errorPct, 3), [math]::Round([double]$overall.throughput, 2), [math]::Round([double]$overall.medianResTime, 1), [math]::Round([double]$overall.pct2ResTime, 1), [math]::Round([double]$overall.pct3ResTime, 1), [math]::Round([double]$overall.meanResTime, 1), '-')
}
Write-Host ""

# ---------- 判定结论 ----------
if ($failed.Count -gt 0) {
    Write-Host "❌ 未达标场景：$($failed -join '; ')" -ForegroundColor Red
    Write-Host "   调整阈值：-P95Ms / -MaxErrorPct；HTML 报告：$reportDir\index.html"
    exit 1
}
Write-Host "✅ 全部场景达标（错误率<$MaxErrorPct% 且 P95<${p95Threshold}ms）。HTML 报告：$reportDir\index.html" -ForegroundColor Green
exit 0
