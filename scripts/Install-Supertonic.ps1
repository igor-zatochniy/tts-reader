# Run once with 64-bit Python 3.11+ on Windows. No admin privileges needed.
$ErrorActionPreference = 'Stop'
$root = $env:FOLIO_SUPERTONIC_HOME
if (-not $root) { $root = Join-Path $env:LOCALAPPDATA 'Folio\Supertonic3' }
if ($root -notmatch '^[A-Za-z]:[\\/]') { throw 'Use an absolute local FOLIO_SUPERTONIC_HOME.' }
$python = Join-Path $root 'Scripts\python.exe'
if (-not (Test-Path -LiteralPath $python)) {
    python -I -m venv $root
    if ($LASTEXITCODE -ne 0) { throw 'Install 64-bit Python 3.11 or later and retry.' }
}
& $python -I -m pip install --disable-pip-version-check --only-binary=:all: 'supertonic==1.3.1'
if ($LASTEXITCODE -ne 0) { throw 'Could not install Supertonic.' }
$setup = @'
import os
import sys
os.environ["HF_HUB_DISABLE_XET"] = "1"
os.environ["HF_HUB_DISABLE_TELEMETRY"] = "1"
os.environ["HF_HUB_DOWNLOAD_TIMEOUT"] = "120"
from huggingface_hub import snapshot_download
from supertonic import TTS

snapshot_download("Supertone/supertonic-3", revision="3cadd1ee6394adea1bd021217a0e650ede09a323",
                  local_dir=sys.argv[1], max_workers=3,
                  allow_patterns=["onnx/*", "voice_styles/*", "LICENSE", "config.json"])
model = TTS(model="supertonic-3", model_dir=sys.argv[1], auto_download=False)
for prefix in ("M", "F"):
    for index in range(1, 6):
        model.get_voice_style(voice_name=prefix+str(index))
'@
$setup | & $python -I - (Join-Path $root 'model')
if ($LASTEXITCODE -ne 0) { throw 'Could not load Supertonic 3. Check the connection and try again.' }
Write-Host "Offline voices ready in $root. In Folio choose Voice and speed > Supertonic 3."
