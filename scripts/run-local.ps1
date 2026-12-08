# 本地一键启动（Windows）。用法：
#   powershell -ExecutionPolicy Bypass -File .\scripts\run-local.ps1
#   powershell -ExecutionPolicy Bypass -File .\scripts\run-local.ps1 -Mock      # 不连夸克，写 data/mockdrive
#   powershell -ExecutionPolicy Bypass -File .\scripts\run-local.ps1 -Port 8080
#
# 做三件事：探测本机代理（抓 t.me 用）、后台起服务、等健康检查通过再打印地址。
# 不设 BOOKSAVER_SECRET 时用内置开发密钥：够本地用，但别这么上线。

param(
    [int]$Port = 18231,
    [string]$DB = './data/big.db',
    [string]$Proxy = '',
    [switch]$Mock
)

$ErrorActionPreference = 'Stop'
Set-Location (Split-Path $PSScriptRoot -Parent)

# 已经有实例在监听就直接报地址，不重复起
$busy = Get-NetTCPConnection -LocalPort $Port -State Listen -ErrorAction SilentlyContinue
if ($busy) {
    Write-Host "端口 $Port 已被占用（PID $($busy.OwningProcess)），可能已经在跑： http://127.0.0.1:$Port"
    return
}

if (-not (Test-Path .\bin\booksaver.exe)) {
    Write-Host '没有找到 bin\booksaver.exe，先编译： go build -o .\bin\booksaver.exe ./cmd/booksaver'
    return
}

# 代理：抓 Telegram 用。本机常见 7890/7897，探测到哪个用哪个
if (-not $Proxy) {
    foreach ($p in 7897, 7890, 10809, 1080) {
        $ok = Test-NetConnection -ComputerName 127.0.0.1 -Port $p -InformationLevel Quiet -WarningAction SilentlyContinue
        if ($ok) { $Proxy = "http://127.0.0.1:$p"; break }
    }
}

$env:BOOKSAVER_ADDR = ":$Port"
$env:BOOKSAVER_DB = $DB
# 注意：Windows PowerShell 5.1 里 if 不能当表达式赋值，必须分开写
if ($Mock) {
    $env:BOOKSAVER_DRIVE_MOCK = '1'
} else {
    $env:BOOKSAVER_DRIVE_MOCK = '0'
}
$env:BOOKSAVER_TG_BASE = 'https://t.me'
$env:BOOKSAVER_TG_PROXY = $Proxy
$env:BOOKSAVER_LOG_LEVEL = 'info'

Start-Process -FilePath '.\bin\booksaver.exe' -ArgumentList 'serve' `
    -RedirectStandardOutput '.\data\srv.out.log' -RedirectStandardError '.\data\srv.err.log' -WindowStyle Hidden

$ready = $false
for ($i = 0; $i -lt 20; $i++) {
    Start-Sleep -Milliseconds 500
    try {
        $r = Invoke-WebRequest -Uri "http://127.0.0.1:$Port/healthz" -TimeoutSec 2 -UseBasicParsing
        if ($r.StatusCode -eq 200) { $ready = $true; break }
    } catch { }
}

if ($ready) {
    Write-Host "已启动： http://127.0.0.1:$Port"
    Write-Host "数据库： $DB   夸克： $(if ($Mock) { '模拟盘（写 data/mockdrive）' } else { '真实模式（需绑定自己的 Cookie）' })"
    Write-Host "Telegram 代理： $(if ($Proxy) { $Proxy } else { '未探测到，抓频道会失败' })"
    Write-Host '日志： data\srv.err.log  停止： Get-Process booksaver | Stop-Process'
} else {
    Write-Host '启动超时，看日志：'
    Get-Content .\data\srv.err.log -Tail 20 -ErrorAction SilentlyContinue
}
