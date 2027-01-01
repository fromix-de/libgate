# Functions of the build scripts of gateOS and the products.
$ErrorActionPreference = 'Stop'

function Invoke-Go {
    & go @args
    if ($LASTEXITCODE -ne 0) { throw "go $args failed" }
}

# Use-Target selects OpenBSD/amd64 or, without -OpenBSD, this computer.
function Use-Target([switch]$OpenBSD) {
    $env:CGO_ENABLED = '0'
    $env:GOOS = $(if ($OpenBSD) { 'openbsd' })
    $env:GOARCH = $(if ($OpenBSD) { 'amd64' })
}

# Test-Packages ends the build unless vet, the tests and govulncheck pass for
# the packages. It leaves OpenBSD selected.
function Test-Packages([string[]]$Packages) {
    Use-Target
    Invoke-Go vet @Packages
    Invoke-Go test @Packages
    Use-Target -OpenBSD
    Invoke-Go vet @Packages
    & govulncheck @Packages
    if ($LASTEXITCODE -ne 0) { throw 'Vulnerability check for OpenBSD failed.' }
}

# Get-Sum returns the line of sha256(1) for a file.
function Get-Sum([string]$Path) {
    $hash = (Get-FileHash -Algorithm SHA256 -LiteralPath $Path).Hash.ToLowerInvariant()
    "SHA256 ($(Split-Path $Path -Leaf)) = $hash`n"
}

# Write-Text writes UTF-8 without a byte order mark and keeps line feeds.
function Write-Text([string]$Path, [string]$Text) {
    [IO.File]::WriteAllText($Path, $Text)
}

# Invoke-Build runs a build in the folder of a module and restores the
# environment afterwards.
function Invoke-Build([string]$Root, [scriptblock]$Build) {
    $previous = @{}
    foreach ($key in 'GOOS', 'GOARCH', 'CGO_ENABLED') { $previous[$key] = [Environment]::GetEnvironmentVariable($key) }
    Push-Location $Root
    try { & $Build }
    finally {
        Pop-Location
        foreach ($key in $previous.Keys) { [Environment]::SetEnvironmentVariable($key, $previous[$key]) }
    }
}
