#Requires -Version 7.0
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent
$go = Join-Path $root '.tools/go/bin/go.exe'
if (!(Test-Path $go)) { $go = (Get-Command go -CommandType Application | Select-Object -First 1).Source }
if (Test-Path "$root/.tools/cargo/bin/cargo.exe") {
    $env:CARGO_HOME = "$root/.tools/cargo"
    $env:RUSTUP_HOME = "$root/.tools/rustup"
    $env:PATH = "$env:CARGO_HOME/bin;$env:PATH"
}
$env:CARGO_BUILD_JOBS = 6
if (Test-Path "$root/.tools/jdk-17.0.21+9") { $env:JAVA_HOME = "$root/.tools/jdk-17.0.21+9" }
if (Test-Path "$root/.tools/android/sdk") { $env:ANDROID_HOME = "$root/.tools/android/sdk" }
if ($env:JAVA_HOME) { $env:PATH = "$env:JAVA_HOME/bin;$env:PATH" }
if ($env:ANDROID_HOME) {
    if (!$env:ANDROID_NDK_HOME) { $env:ANDROID_NDK_HOME = "$env:ANDROID_HOME/ndk/28.2.13676358" }
    $env:NDK_HOME = $env:ANDROID_NDK_HOME
}
if ($IsWindows) { $env:CFLAGS_aarch64_linux_android = '-save-temps=obj' }
function Invoke-HaloTool {
    param([string]$Program, [string[]]$Arguments)
    & $Program @Arguments
    if ($LASTEXITCODE) { throw "$Program 执行失败，退出码 $LASTEXITCODE" }
}
