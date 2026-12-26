$ErrorActionPreference = 'Stop'
Push-Location (Split-Path $PSScriptRoot -Parent)
try {
    New-Item -ItemType Directory -Force -Path dist | Out-Null
    windres -i ui/folio.rc -O coff -o folio_windows_amd64.syso
    if ($LASTEXITCODE -ne 0) { throw 'Windows resource compilation failed.' }
    go test -tags desktop ./...
    if ($LASTEXITCODE -ne 0) { throw 'Desktop tests failed.' }
    go build -trimpath -tags desktop -ldflags "-H=windowsgui -s -w" -o dist/Folio.exe .
    if ($LASTEXITCODE -ne 0) { throw 'Desktop build failed.' }
    go build -trimpath -ldflags "-s -w" -o dist/tts-reader-windows-amd64.exe .
    if ($LASTEXITCODE -ne 0) { throw 'CLI build failed.' }
    foreach ($name in 'Folio.exe', 'tts-reader-windows-amd64.exe') {
        $file = (Resolve-Path -LiteralPath "dist/$name").Path
        $hash = (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash.ToLowerInvariant()
        [IO.File]::WriteAllText("$file.sha256", "$hash  $name", [Text.Encoding]::ASCII)
        Write-Host "$hash  $name"
    }
} finally {
    Pop-Location
}
