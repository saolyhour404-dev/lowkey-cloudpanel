# Dev helper: start the control plane locally against WSL PostgreSQL/Redis.
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$exe = Join-Path $root "bin\lowkey-api.exe"
if (-not (Test-Path $exe)) { throw "Build bin/lowkey-api.exe first (go build -o ../../bin/lowkey-api.exe ./cmd/lowkey-api)" }
$logDir = Join-Path $root ".lowkey\logs"
New-Item -ItemType Directory -Force -Path $logDir | Out-Null

$env:LOWKEY_ENV = "development"
$env:LOWKEY_HTTP_ADDR = "127.0.0.1:8080"
$env:LOWKEY_PUBLIC_URL = if ($env:LOWKEY_PUBLIC_URL) { $env:LOWKEY_PUBLIC_URL } else { "http://localhost:3000" }
$env:LOWKEY_DATABASE_URL = if ($env:LOWKEY_DATABASE_URL) { $env:LOWKEY_DATABASE_URL } else { "postgres://lowkey:lowkey_dev_pw@127.0.0.1:5432/lowkey?sslmode=disable" }
$env:LOWKEY_REDIS_URL = if ($env:LOWKEY_REDIS_URL) { $env:LOWKEY_REDIS_URL } else { "redis://127.0.0.1:6379/0" }
$env:LOWKEY_AGENT_GATEWAY_ADDR = if ($env:LOWKEY_AGENT_GATEWAY_ADDR) { $env:LOWKEY_AGENT_GATEWAY_ADDR } else { "127.0.0.1:8443" }
$env:LOWKEY_AUTO_MIGRATE = "true"
$env:LOWKEY_INSTALL_DIR = Join-Path $root ".lowkey"

$out = Join-Path $logDir "api.out.log"
$err = Join-Path $logDir "api.err.log"
$p = Start-Process -FilePath $exe -WorkingDirectory $root -RedirectStandardOutput $out -RedirectStandardError $err -PassThru -WindowStyle Hidden
$p.Id | Set-Content (Join-Path $logDir "api.pid")
Write-Output "started lowkey-api pid=$($p.Id) logs=$out"
Start-Sleep -Seconds 2
Get-Content $out -Tail 12 -ErrorAction SilentlyContinue
Get-Content $err -Tail 12 -ErrorAction SilentlyContinue
