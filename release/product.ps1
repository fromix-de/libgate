# Builds the release of a product for OpenBSD/amd64: the archive with the
# program and its installer, the bill of materials and the checksum list that
# sign-release.ksh signs offline. Called by build.ps1 of the product.
param(
    [Parameter(Mandatory)][string]$Root,
    [Parameter(Mandatory)][string]$Product,
    [ValidatePattern('^[a-zA-Z0-9][a-zA-Z0-9._+-]*$')][string]$Version = 'dev',
    [string]$DevelopmentOutput
)
. (Join-Path $PSScriptRoot 'common.ps1')
$program = $Product.ToLowerInvariant()
$name = "$program-openbsd-amd64"
$release = Join-Path $Root 'build\release'
if ($DevelopmentOutput) {
    if ($Version -ne 'dev') { throw 'DevelopmentOutput requires version dev.' }
    $release = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($DevelopmentOutput)
}
$bundle = Join-Path $release $name
$archive = Join-Path $release "$name.tar.gz"

Invoke-Build $Root {
    Test-Packages './...', 'github.com/fromix-de/libgate/...'
    # Release notes of the version, shown before a web update; they travel in
    # the signed archive. A release needs them, with the statement on the
    # OpenBSD project.
    $notes = Join-Path $Root "release-notes\$Version.md"
    if ($Version -ne 'dev') {
        if (-not (Test-Path -LiteralPath $notes)) { throw "Release notes missing: $notes" }
        if (-not (Select-String -Quiet -LiteralPath $notes -SimpleMatch 'nicht mit dem OpenBSD-Projekt verbunden')) {
            throw "Release notes must state that $Product is not affiliated with the OpenBSD project."
        }
    }
    # Never mix stale files into a bundle or replace a previous release.
    if (Test-Path -LiteralPath $release) { throw "Archive the previous output first: $release" }
    New-Item -ItemType Directory -Path $bundle -Force | Out-Null
    Invoke-Go build -trimpath -ldflags "-s -w -X main.version=$Version" -o (Join-Path $bundle $program) "./cmd/$program"
    Copy-Item -Recurse -Path (Join-Path $Root 'deploy\*') -Destination $bundle
    # The published installer is one file, with the common part in place of
    # the line that reads it.
    $include = ". `"`$HERE/install-lib.sh`"`n"
    $script = [IO.File]::ReadAllText((Join-Path $Root 'deploy\install.sh'))
    if (($script -split [regex]::Escape($include)).Count -ne 2) { throw 'deploy\install.sh does not read install-lib.sh.' }
    $installer = $script.Replace($include, [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'install-lib.sh')))
    Write-Text (Join-Path $bundle 'install.sh') $installer
    Write-Text (Join-Path $bundle 'VERSION') "$Version`n"
    if (Test-Path -LiteralPath $notes) { Copy-Item -LiteralPath $notes -Destination (Join-Path $bundle 'RELEASE-NOTES.md') }
    & "$env:SystemRoot\System32\tar.exe" -czf $archive -C $release $name
    if ($LASTEXITCODE -ne 0) { throw 'tar failed' }
    # Bill of materials of the program, read from the program.
    Use-Target
    $bill = Join-Path $release "$name.cdx.json"
    Invoke-Go run github.com/fromix-de/libgate/cmd/sbom program -name $Product -version $Version -out $bill (Join-Path $bundle $program)
    # VERSION next to the archive: the daily update check of gateOS reads it,
    # verified through the signed list, without loading the archive.
    Copy-Item -LiteralPath (Join-Path $bundle 'install.sh'), (Join-Path $bundle 'VERSION') -Destination $release
    Write-Text "$archive.sha256" (Get-Sum $archive)
    $files = $archive, (Join-Path $release 'install.sh'), (Join-Path $release 'VERSION'), $bill
    Write-Text (Join-Path $release 'SHA256') (-join ($files | ForEach-Object { Get-Sum $_ }))
    Write-Host "Release asset: $archive"
}
