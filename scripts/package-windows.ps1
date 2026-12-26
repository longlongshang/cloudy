[CmdletBinding()]
param(
    [Parameter(Mandatory)]
    [string] $OutputDir,

    [string] $SourceDir,

    [ValidatePattern('^r[0-9]+$')]
    [string] $Revision
)

$ErrorActionPreference = 'Stop'
if (!$SourceDir) { $SourceDir = Split-Path -Parent $PSScriptRoot }
$source = (Resolve-Path -LiteralPath $SourceDir).ProviderPath
$output = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputDir)
$config = Get-Content -LiteralPath (Join-Path $source 'mygo.json') -Raw -Encoding UTF8 | ConvertFrom-Json
$version = [string] $config.version
if ($version -cnotmatch '^(?<numbers>[0-9]{1,5}(?:\.[0-9]{1,5}){2,3})(?:-preview\.(?<preview>[1-9][0-9]{0,9}))?\z') {
    throw 'mygo.json must specify X.Y.Z or X.Y.Z.W, optionally followed by -preview.N.'
}
$versionParts = @($Matches.numbers.Split('.') | ForEach-Object { [int] $_ })
if (@($versionParts | Where-Object { $_ -gt 65535 }).Count -or [uint64] $Matches.preview -gt [uint32]::MaxValue) {
    throw 'The version components do not fit the Windows version resource or the update channel.'
}
if ($versionParts.Count -eq 3) { $versionParts += 0 }
$fixedVersion = $versionParts -join '.'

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
    MYGO_INSPECTOR = $env:MYGO_INSPECTOR
    GOWORK = $env:GOWORK
    GOFLAGS = $env:GOFLAGS
    CGO_ENABLED = $env:CGO_ENABLED
}
try {
    $metadata = @(
        '!include /NONFATAL "${NSISDIR}\nsisconf.nsh"'
        "VIProductVersion $fixedVersion"
        "VIFileVersion $fixedVersion"
        'VIAddVersionKey /LANG=1033 "ProductName" "Cloudy"'
        'VIAddVersionKey /LANG=1033 "FileDescription" "Cloudy Setup"'
        'VIAddVersionKey /LANG=1033 "LegalCopyright" "See LICENSE (AGPL-3.0)"'
        ('VIAddVersionKey /LANG=1033 "ProductVersion" "{0}"' -f $version)
        ('VIAddVersionKey /LANG=1033 "FileVersion" "{0}"' -f $version)
    )
    [IO.File]::WriteAllLines((Join-Path $nsisConfig 'nsisconf.nsh'), $metadata, [Text.Encoding]::ASCII)
    $env:NSISCONFDIR = $nsisConfig
    # Match upstream release.yml. Keep the native UI hooks for cloudy-dev.
    # MyGo still disables the interactive inspector in production.
    $env:MYGO_INSPECTOR = '1'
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
        $fixedFile = @($info.FileMajorPart, $info.FileMinorPart, $info.FileBuildPart, $info.FilePrivatePart) -join '.'
        $fixedProduct = @($info.ProductMajorPart, $info.ProductMinorPart, $info.ProductBuildPart, $info.ProductPrivatePart) -join '.'
        if ($info.FileVersion -ne $version -or $info.ProductVersion -ne $version -or
            $fixedFile -ne $fixedVersion -or $fixedProduct -ne $fixedVersion) {
            throw "Incorrect Windows version metadata: $path"
        }
    }

    $zipPath = Join-Path $scratch $zipName
    $setupPath = Join-Path $scratch $setupName
    # The 1.5.2.1 updater requires the regular font in a portable ZIP.
    # Keep the original font and its license there only. The new installer
    # gets fonts on demand, just like upstream.
    $fontArchive = Join-Path $scratch 'legacy-fonts.zip'
    $fonts = Join-Path $scratch 'fonts'
    $fontTree = '8a22621fd4e71203e12767d70159a2dd76055ad3:resources/fonts'
    git -C $source archive --format=zip "--output=$fontArchive" $fontTree LXGWWenKai-Regular.ttf OFL.txt
    if ($LASTEXITCODE -ne 0) { throw 'Fetch the upstream v1.5.2 history for the portable font and its license.' }
    Expand-Archive -LiteralPath $fontArchive -DestinationPath $fonts
    $fontHash = (Get-FileHash -LiteralPath (Join-Path $fonts 'LXGWWenKai-Regular.ttf') -Algorithm SHA256).Hash
    if ($fontHash -ne '2d73eea94ad808999d90c0000c239a84a33b09d4bc6ab6c5b8bbf1eda8a7fc8b') {
        throw 'Unexpected portable font checksum.'
    }
    $payload = @($app, $fonts, (Join-Path $source 'resources/icon.png'), (Join-Path $source 'LICENSE'))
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
