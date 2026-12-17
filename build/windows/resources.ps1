# Regenerate the icon and Windows executable resources from logo.svg.
# Wails looks up icon group #3 when creating a Windows desktop window.
$ErrorActionPreference = 'Stop'
Push-Location -LiteralPath $PSScriptRoot
try {
    npx.cmd --yes --ignore-scripts --prefer-offline svg-to-ico@2.0.0 logo.svg icon.ico
    if ($LASTEXITCODE -ne 0) { throw 'SVG conversion failed' }

    # svg-to-ico 2.0 records bits per channel instead of bits per pixel.
    # Each PNG is RGBA with 8 bits per channel, so advertise 32-bit icons.
    $icon = Join-Path $PSScriptRoot 'icon.ico'
    $bytes = [System.IO.File]::ReadAllBytes($icon)
    $count = [BitConverter]::ToUInt16($bytes, 4)
    for ($i = 0; $i -lt $count; $i++) {
        $entry = 6 + 16 * $i
        $png = [BitConverter]::ToUInt32($bytes, $entry + 12)
        if ($bytes[$png + 24] -ne 8 -or $bytes[$png + 25] -ne 6) {
            throw 'Expected an 8-bit RGBA PNG'
        }
        $bytes[$entry + 6] = 32
    }
    [System.IO.File]::WriteAllBytes($icon, $bytes)

    go run github.com/tc-hib/go-winres@v0.3.3 make --in winres.json --arch amd64 --out ../../resource
    if ($LASTEXITCODE -ne 0) { throw 'Windows resource generation failed' }
} finally {
    Pop-Location
}
