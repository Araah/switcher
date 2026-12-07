$ErrorActionPreference = 'Stop'
$dir = (wsl wslpath -a ($PSScriptRoot -replace '\\', '/')).Trim()
$flags = "-trimpath -ldflags '-s -w'"
$guiFlags = "-trimpath -ldflags '-H windowsgui -s -w'"
$goEnv = "GOOS=windows GOARCH=amd64"

# -unsafeptr=false: vet не любит uintptr из WinAPI, тут так и задумано
wsl -e bash -lc "cd '$dir' && gofmt -l . | (! grep .) && go test ./internal/detect/ ./internal/layout/ ./internal/config/ && $goEnv go vet -unsafeptr=false ./... && $goEnv go build $guiFlags -o lsw.exe ./cmd/lsw && $goEnv go build $flags -o check.exe ./cmd/check"
if ($LASTEXITCODE -ne 0) { throw "build failed" }

$upx = Join-Path $PSScriptRoot 'tools\upx.exe'
$exe = Join-Path $PSScriptRoot 'lsw.exe'
if (Test-Path $upx) {
    & $upx --best --lzma -q $exe | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "upx failed" }
} else {
    Write-Host "tools\upx.exe нет, lsw.exe не сжат"
}
$size = [math]::Round((Get-Item $exe).Length / 1KB)
Write-Host "OK: $exe ($size КБ)"
