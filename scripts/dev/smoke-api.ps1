param([string]$Base = "http://127.0.0.1:8080")
$ErrorActionPreference = "Stop"
$session = New-Object Microsoft.PowerShell.Commands.WebRequestSession

function Call($method, $path, $body = $null, [switch]$NoAuth) {
    $headers = @{}
    $csrf = ($session.Cookies.GetCookies($Base) | Where-Object { $_.Name -eq "lk_csrf" } | Select-Object -First 1).Value
    if ($csrf) { $headers["X-CSRF-Token"] = $csrf }
    $params = @{ Method = $method; Uri = "$Base$path"; WebSession = $session; Headers = $headers; ContentType = "application/json"; UseBasicParsing = $true }
    if ($body -ne $null) { $params["Body"] = ($body | ConvertTo-Json -Depth 10) }
    try {
        $r = Invoke-WebRequest @params
        return @{ ok = $true; status = [int]$r.StatusCode; data = ($r.Content | ConvertFrom-Json) }
    } catch {
        $resp = $_.Exception.Response
        $status = if ($resp) { [int]$resp.StatusCode } else { 0 }
        $content = ""
        if ($_.ErrorDetails) { $content = $_.ErrorDetails.Message }
        return @{ ok = $false; status = $status; data = $content }
    }
}

$h = Call GET "/api/v1/healthz"
"healthz: $($h.status) $($h.data.status) v$($h.data.version)"

$s = Call GET "/api/v1/auth/setup-status"
"setup-status: $($s.data.needs_setup)"
if ($s.data.needs_setup) {
    $r = Call POST "/api/v1/auth/setup" @{ name = "Owner"; email = "owner@lowkey.test"; password = "CorrectHorseBattery99!" }
    "setup: $($r.status) (ok=$($r.ok))"
    if (-not $r.ok) { $r.data; exit 1 }
}

$l = Call POST "/api/v1/auth/login" @{ email = "owner@lowkey.test"; password = "CorrectHorseBattery99!" }
"login: $($l.status)"
if (-not $l.ok) { $l.data; exit 1 }

$me = Call GET "/api/v1/auth/me"
"me: $($me.data.admin.email) role=$($me.data.admin.role) perms=$($me.data.permissions -join ',')"

# CSRF should be rejected without the header
try {
    Invoke-WebRequest -Method POST -Uri "$Base/api/v1/projects" -WebSession $session -ContentType "application/json" -Body '{"name":"csrf-test"}' -UseBasicParsing | Out-Null
    "csrf-check: FAILED (request accepted without CSRF token)"
} catch { "csrf-check: rejected without token (status $([int]$_.Exception.Response.StatusCode))" }

$p = Call POST "/api/v1/projects" @{ name = "Smoke Project"; description = "smoke" }
"create project: $($p.status) id=$($p.data.project.id)"

$apps = Call GET "/api/v1/applications"
"list applications: $($apps.status) count=$($apps.data.applications.Count)"
$nodes = Call GET "/api/v1/nodes"
"list nodes: $($nodes.status) count=$($nodes.data.nodes.Count)"
$tpl = Call GET "/api/v1/templates"
"templates: $($tpl.status) count=$($tpl.data.templates.Count)"
$sum = Call GET "/api/v1/dashboard/summary"
"dashboard: $($sum.status) apps=$($sum.data.stats.applications_total) nodes=$($sum.data.stats.nodes_total)"
$set = Call GET "/api/v1/settings"
"settings: $($set.status) platform=$($set.data.settings.platform_name)"

# API token flow
$tok = Call POST "/api/v1/auth/api-tokens" @{ name = "smoke-cli"; scopes = @("read") }
"api token create: $($tok.status)"
if ($tok.ok) {
    $bearer = $tok.data.token
    $r2 = Invoke-WebRequest -Uri "$Base/api/v1/applications" -Headers @{ Authorization = "Bearer $bearer" } -UseBasicParsing
    "api token read: $([int]$r2.StatusCode)"
    try {
        Invoke-WebRequest -Method POST -Uri "$Base/api/v1/projects" -Headers @{ Authorization = "Bearer $bearer" } -ContentType "application/json" -Body '{"name":"nope"}' -UseBasicParsing | Out-Null
        "api token scope check: FAILED"
    } catch { "api token scope check: read-only token rejected for create (status $([int]$_.Exception.Response.StatusCode))" }
    Call DELETE "/api/v1/auth/api-tokens/$($tok.data.api_token.id)" | Out-Null
}
