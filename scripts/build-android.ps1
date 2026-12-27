#Requires -Version 7.0
param([string]$OutDir='')
. (Join-Path $PSScriptRoot 'toolchain.ps1')
if (!$OutDir) { $OutDir=Join-Path $root 'build/android-arm64' }
New-Item -ItemType Directory -Force $OutDir | Out-Null
$OutDir=(Resolve-Path $OutDir).Path
Push-Location $root
try {
    if (!(Test-Path node_modules/.bin/tauri)) { Invoke-HaloTool npm @('ci') }
    Invoke-HaloTool pwsh @('-NoProfile','-File','scripts/build-mihomo-android.ps1')
    Invoke-HaloTool npm @('run','tauri','--','android','build','--target','aarch64','--apk','--ci')
    $apk = 'src-tauri/gen/android/app/build/outputs/apk/universal/release/app-universal-release.apk'
    $zip=[IO.Compression.ZipFile]::OpenRead((Resolve-Path $apk).Path)
    try {
        foreach($item in 'lib/arm64-v8a/libhalo_lib.so','lib/arm64-v8a/libmihomo.so','assets/tauri.conf.json'){
            if (!$zip.GetEntry($item)) { throw "APK 缺少 $item" }
        }
    } finally { $zip.Dispose() }
    Copy-Item -LiteralPath $apk -Destination "$OutDir/app-release.apk" -Force
    $hash=(Get-FileHash $apk).Hash.ToLowerInvariant()
    Set-Content -LiteralPath "$OutDir/app-release.apk.sha256" -Value "$hash  app-release.apk" -Encoding ascii
    Write-Output "APK $OutDir/app-release.apk $hash"
} finally { Pop-Location }
