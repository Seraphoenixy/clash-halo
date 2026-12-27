#Requires -Version 7.0
param([ValidateSet('all','ui','rust','go')][string]$Suite='all',[string[]]$Target,[string]$Filter)
. (Join-Path $PSScriptRoot 'toolchain.ps1')
Push-Location $root
try {
    if ($Suite -in 'all','ui') {
        Invoke-HaloTool npm @('run','build')
        Invoke-HaloTool npm (@('test','--') + $Target)
    }
    if ($Suite -in 'all','rust') {
        $tests = @('test','--locked','--manifest-path','src-tauri/Cargo.toml','--lib')
        if ($Filter) { $tests += $Filter }
        Invoke-HaloTool cargo $tests
    }
    if ($Suite -in 'all','go') {
        & ./scripts/fetch-mihomo.ps1 -VerifyOnly
        $env:HALO_MIHOMO = (Resolve-Path 'prototype/bin/mihomo.exe').Path
        Invoke-HaloTool $go @('-C','native/mihomo','test','-count=1','./...')
        $packages = if ($Target) { $Target } else { './...' }
        Invoke-HaloTool $go (@('-C','native/windows','vet') + $packages)
        $tests = @('-C','native/windows','test','-count=1','-timeout','10m')
        if ($Filter) { $tests += @('-run',$Filter) }
        Invoke-HaloTool $go ($tests + $packages)
    }
} finally { Pop-Location }
