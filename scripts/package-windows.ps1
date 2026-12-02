[CmdletBinding()]
param(
    [Parameter(Mandatory)]
    [string] $OutputDir,

    [string] $SourceDir = (Split-Path -Parent $PSScriptRoot),

    [ValidatePattern('^r[0-9]+$')]
    [string] $Revision
)

$ErrorActionPreference = 'Stop'
$source = (Resolve-Path -LiteralPath $SourceDir).ProviderPath
$output = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputDir)
$config = Get-Content -LiteralPath (Join-Path $source 'mygo.json') -Raw -Encoding UTF8 | ConvertFrom-Json
$version = [string] $config.version
if ($version -notmatch '^\d{1,5}\.\d{1,5}\.\d{1,5}$' -or
    @($version.Split('.') | Where-Object { [int] $_ -gt 65535 }).Count) {
    throw 'mygo.json must specify a stable version that fits a Windows version resource.'
}

$suffix = if ($Revision) { "-$Revision" } else { '' }
$zipName = "cloudy-$version-apple-lyrics-windows-amd64-portable$suffix.zip"
$setupName = "cloudy-setup-$version-apple-lyrics-amd64$suffix.exe"
foreach ($name in @($zipName, $setupName)) {
    if (Test-Path -LiteralPath (Join-Path $output $name)) {
        throw "Package already exists: $name"
    }
}

$scratchRoot = (Resolve-Path -LiteralPath ([IO.Path]::GetTempPath())).ProviderPath.TrimEnd([char]92, [char]47)
$scratch = Join-Path $scratchRoot ('cloudy-package-' + [guid]::NewGuid().ToString('N'))
$nsisConfig = Join-Path $scratch 'nsis'
$build = Join-Path $scratch 'build'
$null = New-Item -ItemType Directory -Path $nsisConfig

# MyGo sets the installed application's DisplayVersion. The isolated NSIS
# configuration also adds the version shown in Explorer for the setup EXE.
$previousEnvironment = @{
    NSISCONFDIR = $env:NSISCONFDIR
    GOWORK = $env:GOWORK
    GOFLAGS = $env:GOFLAGS
    CGO_ENABLED = $env:CGO_ENABLED
}
try {
    $metadata = @(
        '!include /NONFATAL "${NSISDIR}\nsisconf.nsh"'
        "VIProductVersion $version.0"
        "VIFileVersion $version.0"
        'VIAddVersionKey /LANG=1033 "ProductName" "Cloudy"'
        'VIAddVersionKey /LANG=1033 "FileDescription" "Cloudy Setup"'
        'VIAddVersionKey /LANG=1033 "LegalCopyright" "See LICENSE (AGPL-3.0)"'
        ('VIAddVersionKey /LANG=1033 "ProductVersion" "{0}"' -f $version)
        ('VIAddVersionKey /LANG=1033 "FileVersion" "{0}"' -f $version)
    )
    [IO.File]::WriteAllLines((Join-Path $nsisConfig 'nsisconf.nsh'), $metadata, [Text.Encoding]::ASCII)
    $env:NSISCONFDIR = $nsisConfig
    $env:GOWORK = 'off'
    $env:GOFLAGS = '-mod=readonly'
    $env:CGO_ENABLED = '0'
    Push-Location -LiteralPath $source
    try {
        go tool mygo build -platform windows/amd64 -o $build
        if ($LASTEXITCODE -ne 0) { throw "MyGo packaging failed with exit code $LASTEXITCODE." }
    } finally {
        Pop-Location
    }

    $platform = Join-Path $build 'windows-amd64'
    $app = Join-Path $platform 'Cloudy.exe'
    $installer = Join-Path $platform "cloudy-setup-$version-amd64.exe"
    foreach ($path in @($app, $installer)) {
        $info = (Get-Item -LiteralPath $path).VersionInfo
        if ($info.ProductVersion -ne $version -or $info.FileVersion -ne $version) {
            throw "Incorrect Windows version metadata: $path"
        }
    }

    $zipPath = Join-Path $scratch $zipName
    $setupPath = Join-Path $scratch $setupName
    $payload = @($app, (Join-Path $platform 'fonts'), (Join-Path $platform 'icon.png'), (Join-Path $source 'LICENSE'))
    Compress-Archive -LiteralPath $payload -DestinationPath $zipPath -CompressionLevel Optimal
    Copy-Item -LiteralPath $installer -Destination $setupPath
    $null = New-Item -ItemType Directory -Path $output -Force
    Copy-Item -LiteralPath $zipPath, $setupPath -Destination $output
    Get-Item -LiteralPath (Join-Path $output $zipName), (Join-Path $output $setupName)
} finally {
    foreach ($name in $previousEnvironment.Keys) {
        [Environment]::SetEnvironmentVariable($name, $previousEnvironment[$name], 'Process')
    }
    $cleanup = Get-Item -LiteralPath $scratch
    if ($cleanup.FullName -ne $scratch -or $cleanup.Parent.FullName -ne $scratchRoot -or
        ($cleanup.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        throw "Unexpected temporary packaging directory: $scratch"
    }
    Remove-Item -LiteralPath $cleanup.FullName -Recurse -Force
}
