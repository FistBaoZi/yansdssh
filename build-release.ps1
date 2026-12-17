$ErrorActionPreference = 'Stop'
Push-Location -LiteralPath $PSScriptRoot
try {
    npm.cmd --prefix frontend ci --no-audit --no-fund
    if ($LASTEXITCODE -ne 0) { throw 'Dependency installation failed' }
    npm.cmd --prefix frontend run build
    if ($LASTEXITCODE -ne 0) { throw 'Frontend build failed' }
    $version = (Get-Content -LiteralPath 'frontend/package.json' -Raw -Encoding UTF8 | ConvertFrom-Json).version
    if ($version -notmatch '^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$') { throw 'Invalid frontend package version' }
    Push-Location -LiteralPath 'build/windows'
    $generatedFiles = @()
    try {
        $resourceConfig = Get-Content -LiteralPath 'winres.json' -Raw -Encoding UTF8 | ConvertFrom-Json
        $versionInfo = $resourceConfig.RT_VERSION.'#1'.'0000'
        $versionInfo.fixed.file_version = "$version.0"
        $versionInfo.fixed.product_version = "$version.0"
        $versionInfo.info.'0804'.FileVersion = $version
        $versionInfo.info.'0804'.ProductVersion = $version
        $manifestName = ".app-$PID.manifest"
        [xml]$manifestXml = Get-Content -LiteralPath 'app.manifest' -Raw -Encoding UTF8
        $identity = $manifestXml.SelectSingleNode("/*[local-name()='assembly']/*[local-name()='assemblyIdentity' and @name='YansdSSH']")
        if (-not $identity) { throw 'Windows manifest is missing the application identity' }
        $identity.SetAttribute('version', "$version.0")
        $manifest = $manifestXml.OuterXml
        $manifestPath = Join-Path (Get-Location) $manifestName
        [IO.File]::WriteAllText($manifestPath, $manifest)
        $generatedFiles += $manifestPath
        $resourceConfig.RT_MANIFEST.'#1'.'0409' = $manifestName
        $resourceConfigPath = Join-Path (Get-Location) ".winres-$PID.json"
        [IO.File]::WriteAllText($resourceConfigPath, (ConvertTo-Json -InputObject $resourceConfig -Depth 100))
        $generatedFiles += $resourceConfigPath
        go run github.com/tc-hib/go-winres@v0.3.3 make --in $resourceConfigPath --arch amd64 --out ../../resource
        if ($LASTEXITCODE -ne 0) { throw 'Windows resource generation failed' }
    } finally {
        if ($generatedFiles.Count) { Remove-Item -LiteralPath $generatedFiles -Force -ErrorAction SilentlyContinue }
        Pop-Location
    }
    go test -tags 'desktop,production' ./...
    if ($LASTEXITCODE -ne 0) { throw 'Tests failed' }
    $name = [string][char]0x70df + [char]0x795e + [char]0x6bbf + 'SSH'
    New-Item -ItemType Directory -Path 'output' -Force | Out-Null
    $exe = "output/$name.exe"
    $guide = 'output/' + [char]0x4f7f + [char]0x7528 + [char]0x8bf4 + [char]0x660e + '.txt'
    Copy-Item -LiteralPath ('docs/' + (Split-Path $guide -Leaf)) -Destination $guide -Force
    go build -trimpath -buildvcs=false -tags 'desktop,production' -ldflags '-s -w -H=windowsgui' -o $exe .
    if ($LASTEXITCODE -ne 0) { throw 'Build failed. Close the running app and retry.' }
    if ((Get-Item -LiteralPath $exe).VersionInfo.ProductVersion -cne $version) { throw 'Incorrect EXE version' }
    Compress-Archive -LiteralPath $exe,$guide,'THIRD_PARTY_NOTICES.txt' -DestinationPath "$name-Windows-x64.zip" -Force
    Get-Item -LiteralPath $exe
} finally {
    Pop-Location
}
