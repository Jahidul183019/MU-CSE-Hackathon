<#
.SYNOPSIS
  CHA-BAGAN OPS AI developer commands for Windows PowerShell (mirrors the Makefile). Owner M1.
.EXAMPLE
  .\scripts\dev.ps1 up
  .\scripts\dev.ps1 demo-reset
  .\scripts\dev.ps1 test
#>
param([Parameter(Position = 0)][ValidateSet('up', 'down', 'restart', 'logs', 'ps', 'seed', 'demo-reset', 'smoke', 'failover-demo', 'ai-eval', 'ai-record', 'test', 'lint', 'help')][string]$Command = 'help')

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root
$compose = @('compose')
if (Test-Path '.env') { $compose += @('--env-file', '.env') }
$compose += @('-f', 'deploy/docker-compose.yml')
$goRun = @('run', '--rm', '-v', "$root\backend:/src", '-v', 'chabagan-gomod:/go/pkg/mod', '-v', 'chabagan-gocache:/root/.cache/go-build',
  '-e', 'GOFLAGS=-buildvcs=false', '-e', 'SSL_CERT_DIR=/etc/ssl/certs:/src/certs', '-w', '/src', 'golang:1.26-alpine')

switch ($Command) {
  'up'            { docker @compose up -d --build; docker @compose ps }
  'down'          { docker @compose down }
  'restart'       { docker @compose restart api-1 api-2 worker }
  'logs'          { docker @compose logs -f --tail=50 api-1 api-2 worker }
  'ps'            { docker @compose ps }
  'seed'          { docker @compose --profile tools run --rm seed /app/seed }
  'demo-reset'    { docker @compose --profile tools run --rm seed /app/seed -reset; docker @compose restart api-1 api-2 worker }
  'smoke'         { python scripts/smoke_test.py }
  'ai-eval'       { python scripts/ai_eval.py --runs 3 --report }
  'ai-record'     { python scripts/ai_eval.py --runs 2 --record }
  'failover-demo' {
    docker @compose stop api-1
    1..6 | ForEach-Object { $r = Invoke-WebRequest -UseBasicParsing http://localhost:8080/api/incidents; "GET /api/incidents -> $($r.StatusCode) served by $($r.Headers['X-Instance'])" }
    docker @compose start api-1
  }
  'test'          { docker @goRun go test -count=1 ./... }
  'lint'          { docker @goRun sh -c 'test -z "$(gofmt -l .)" && go vet ./...' }
  default         { Get-Content $PSCommandPath | Select-String "ValidateSet" | ForEach-Object { $_.Line } }
}
