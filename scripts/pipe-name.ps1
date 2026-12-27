#Requires -Version 7.0
# Matches contract.PipeNameFor for normalized Windows data paths.
# BigInteger preserves all 64 bits of the FNV-1a multiplication.
function Get-HaloPipeName([string]$Base) {
    $s = ($Base -replace '\\', '/') -replace '/+', '/'
    $s = $s.ToLowerInvariant()
    if ($s -notmatch '^(?:[a-z]:)?/$') { $s = $s.TrimEnd('/') }
    if ([string]::IsNullOrEmpty($s)) { return 'clash-halo-host-v1' }
    $h = [System.Numerics.BigInteger]14695981039346656037
    $prime = [System.Numerics.BigInteger]1099511628211
    $mask = [System.Numerics.BigInteger]::Pow(2, 64) - 1
    foreach ($b in [System.Text.Encoding]::UTF8.GetBytes($s)) {
        $h = $h -bxor [System.Numerics.BigInteger]$b
        $h = ($h * $prime) -band $mask
    }
    $hex = $h.ToString('x').TrimStart('0')
    if ([string]::IsNullOrEmpty($hex)) { $hex = '0' }
    return 'clash-halo-host-v1-' + $hex
}
