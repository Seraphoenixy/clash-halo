#Requires -Version 7.0
param([string]$OutDir='', [switch]$Sign, [switch]$SelfSigned, [switch]$TrustSelfSigned,
      [string]$PfxPath='', [string]$PfxPassword='', [string]$Thumbprint='')
. (Join-Path $PSScriptRoot 'toolchain.ps1')
if (!$OutDir) { $OutDir = Join-Path $root 'build/windows-x64' }
if (Get-Process -Name 'clash-halo','halo-host' -ErrorAction SilentlyContinue) {
    throw '请先退出 Clash Halo 界面及后台，再构建。'
}
New-Item -ItemType Directory -Force $OutDir | Out-Null
$OutDir=(Resolve-Path $OutDir).Path
Push-Location $root
try {
    & ./scripts/fetch-mihomo.ps1 -VerifyOnly
    if (!(Test-Path node_modules/.bin/tauri.cmd)) { Invoke-HaloTool npm @('ci') }
    Invoke-HaloTool npm @('run','build')
    Invoke-HaloTool cargo @('build','--locked','--release','--bins','--manifest-path','src-tauri/Cargo.toml','--features','tauri/custom-protocol')
    $version=(Get-Content src-tauri/tauri.conf.json -Raw | ConvertFrom-Json).version
    $hash=(Get-FileHash prototype/bin/mihomo.exe).Hash.ToLowerInvariant()
    Invoke-HaloTool $go @('-C','native/windows','build','-trimpath','-ldflags',"-H=windowsgui -X main.hostVersion=$version",'-o',"$OutDir/halo-host.exe",'./cmd/halo-host')
    Invoke-HaloTool $go @('-C','native/windows','build','-trimpath','-ldflags',"-X=clash-halo/native/windows/internal/tunservice.approvedCoreSHA256=$hash",'-o',"$OutDir/halo-tun-service.exe",'./cmd/halo-tun-service')
    Copy-Item -LiteralPath 'src-tauri/target/release/clash-halo.exe','src-tauri/target/release/halo-cli.exe','prototype/bin/mihomo.exe','LICENSE' -Destination $OutDir -Force
    if ($Sign -or $SelfSigned) {
        & ./scripts/sign-windows.ps1 -BuildDir $OutDir -SelfSigned:$SelfSigned -TrustSelfSigned:$TrustSelfSigned -PfxPath $PfxPath -PfxPassword $PfxPassword -Thumbprint $Thumbprint
    }
    Write-Output "Windows $version 已生成于 $OutDir"
} finally { Pop-Location }
