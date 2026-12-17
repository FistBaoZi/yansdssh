$ErrorActionPreference = 'Stop'
Push-Location -LiteralPath $PSScriptRoot
try {
    $build = $env:APP_BUILD
    if (!$build) { $build = '0' }
    if ($build -notmatch '^(0|[1-9][0-9]*)\z') { throw 'Invalid APP_BUILD' }
    $build = [uint64]$build
    npm.cmd --prefix frontend ci --no-audit --no-fund
    if ($LASTEXITCODE -ne 0) { throw 'Dependency installation failed' }
    npm.cmd --prefix frontend run build
    if ($LASTEXITCODE -ne 0) { throw 'Frontend build failed' }
    Push-Location -LiteralPath 'build/windows'
    try {
        go run github.com/tc-hib/go-winres@v0.3.3 make --in winres.json --arch amd64 --out ../../resource
        if ($LASTEXITCODE -ne 0) { throw 'Windows resource generation failed' }
    } finally {
        Pop-Location
    }
    # go test generates its own main and links the app under its import path.
    go test -tags 'desktop,production' -ldflags "-X github.com/FistBaoZi/yansdssh.appBuild=$build" ./...
    if ($LASTEXITCODE -ne 0) { throw 'Tests failed' }
    $name = [string][char]0x70df + [char]0x795e + [char]0x6bbf + 'SSH'
    New-Item -ItemType Directory -Path 'output' -Force | Out-Null
    $exe = "output/$name.exe"
    $guide = 'output/' + [char]0x4f7f + [char]0x7528 + [char]0x8bf4 + [char]0x660e + '.txt'
    Copy-Item -LiteralPath ('docs/' + (Split-Path $guide -Leaf)) -Destination $guide -Force
    go build -trimpath -buildvcs=false -tags 'desktop,production' -ldflags "-s -w -H=windowsgui -X main.appBuild=$build" -o $exe .
    if ($LASTEXITCODE -ne 0) { throw 'Build failed. Close the running app and retry.' }
    Compress-Archive -LiteralPath $exe,$guide,'THIRD_PARTY_NOTICES.txt' -DestinationPath "$name-Windows-x64.zip" -Force
    Get-Item -LiteralPath $exe
} finally {
    Pop-Location
}
