param(
    [switch]$BuildOnly
)

$ErrorActionPreference = "Stop"

Write-Host "1/3 Generating templ views..." -ForegroundColor Cyan
templ generate

Write-Host "2/3 Building Tailwind CSS..." -ForegroundColor Cyan
npm.cmd run css:build

if ($BuildOnly) {
    Write-Host "3/3 Building Go binary..." -ForegroundColor Cyan
    go build -o bin\famframe.exe ./cmd/famframe
    Write-Host "Done -> bin\famframe.exe" -ForegroundColor Green
} else {
    Write-Host "3/3 Starting FamFrame..." -ForegroundColor Cyan
    go run ./cmd/famframe
}
