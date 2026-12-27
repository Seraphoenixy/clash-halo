#Requires -Version 7.0
param([string]$BinDir = '', [string]$CacheDir = '', [switch]$VerifyOnly)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent
if (!$BinDir) { $BinDir = Join-Path $root 'prototype/bin' }
if (!$CacheDir) { $CacheDir = Join-Path $root 'prototype/runtime' }
$version = '1.19.36'
$archiveHash = 'a8d1ed596cf647bcc6075a4b277c75b5a11335e4c8d894efc3d663c412f99da1'
$exeHash = '2f36ba5c4168001334f949a3017a6baed7a31dafe106a0d5ac3f492eb1cebcad'
$exe = Join-Path $BinDir 'mihomo.exe'
function Test-MihomoHash([string]$File, [string]$Expected) {
    (Test-Path -LiteralPath $File -PathType Leaf) -and
        (Get-FileHash -LiteralPath $File -Algorithm SHA256).Hash -eq $Expected
}
if (!(Test-MihomoHash $exe $exeHash)) {
    if ($VerifyOnly) { throw "Mihomo $version 文件缺失或摘要不符" }
    New-Item -ItemType Directory -Force $BinDir,$CacheDir | Out-Null
    $archive = Join-Path $CacheDir "mihomo-$version.zip"
    if (!(Test-MihomoHash $archive $archiveHash)) {
        $url = "https://github.com/MetaCubeX/mihomo/releases/download/v$version/mihomo-windows-amd64-v1-v$version.zip"
        & curl.exe --fail --location --retry 3 --output $archive $url
        if ($LASTEXITCODE -or !(Test-MihomoHash $archive $archiveHash)) { throw 'Mihomo 下载或校验失败' }
    }
    $dir = Join-Path $CacheDir "mihomo-$version"
    Expand-Archive -LiteralPath $archive -DestinationPath $dir -Force
    $source = Join-Path $dir 'mihomo-windows-amd64-v1.exe'
    if (!(Test-MihomoHash $source $exeHash)) { throw 'Mihomo 程序摘要不符' }
    Copy-Item -LiteralPath $source -Destination $exe -Force
}
Write-Output "Mihomo $version SHA-256 校验通过"
