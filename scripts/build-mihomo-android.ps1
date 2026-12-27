#Requires -Version 7.0
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent
$go = Join-Path $root '.tools/go/bin/go.exe'
if (!(Test-Path $go)) { $go = (Get-Command go -CommandType Application | Select-Object -First 1).Source }
$ndk = $env:ANDROID_NDK_HOME
if (!$ndk) {
    $sdk = $env:ANDROID_HOME
    if (!$sdk) { $sdk = Join-Path $root '.tools/android/sdk' }
    $ndk = Join-Path $sdk 'ndk/28.2.13676358'
}
$platform = if ($IsWindows) { 'windows-x86_64' } else { 'linux-x86_64' }
$clang = Join-Path $ndk "toolchains/llvm/prebuilt/$platform/bin/clang"
if ($IsWindows) { $clang += '.exe' }
if (!(Test-Path $clang)) { throw "找不到 NDK 编译器 $clang" }
$dest = Join-Path $root 'native/android/vpn/src/main/jniLibs/arm64-v8a'
New-Item -ItemType Directory -Force $dest | Out-Null
Push-Location (Join-Path $root 'native/android/core')
try {
    $env:GOOS = 'android'
    $env:GOARCH = 'arm64'
    $env:CGO_ENABLED = '1'
    $env:CC = '"' + $clang + '" --target=aarch64-linux-android29'
    $env:CGO_LDFLAGS = '-Wl,-z,max-page-size=16384'
    & $go build -mod=readonly -buildmode=c-shared -tags with_gvisor -trimpath -buildvcs=false -ldflags '-s -w -X github.com/metacubex/mihomo/constant.Version=v1.19.36' -o "$dest/libmihomo.so" .
    if ($LASTEXITCODE) { throw 'Android Mihomo 编译失败' }
    foreach ($name in 'libmihomo.h','libbox.so') {
        $file = Join-Path $dest $name
        if (Test-Path -LiteralPath $file) { Remove-Item -LiteralPath $file }
    }
    Get-FileHash "$dest/libmihomo.so"
} finally { Pop-Location }
