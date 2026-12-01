# Called by xverctl.cmd: prints the path of the xverctl.exe to run (the only line on standard output):
# one on PATH when it is 1.2.0 or newer, else a checked copy in the cache folder, downloaded when
# missing and refreshed weekly. Messages go to standard error.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
$repo = 'xver-cloud/xverctl'
function Say($m) { [Console]::Error.WriteLine("xverctl (plugin): $m") }

foreach ($c in @(Get-Command xverctl.exe -All -CommandType Application -ErrorAction SilentlyContinue)) {
    $v = (& $c.Source version 2>$null | Select-Object -First 1)
    if ($v -match '^xverctl v?(\d+)\.(\d+)\.' -and ([int]$Matches[1] -gt 1 -or ([int]$Matches[1] -eq 1 -and [int]$Matches[2] -ge 2))) {
        Write-Output $c.Source
        exit 0
    }
}

$dir = $env:XVERCTL_CACHE_DIR
if (-not $dir) { $dir = Join-Path $env:LOCALAPPDATA 'xver' }
$binDir = Join-Path $dir 'bin'
$bin = Join-Path $binDir 'xverctl.exe'
$stamp = Join-Path $binDir '.checked'
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64' -or $env:PROCESSOR_ARCHITEW6432 -eq 'ARM64') { 'arm64' } else { 'amd64' }

function Get-Latest {
    $tmp = Join-Path ([IO.Path]::GetTempPath()) ("xverctl-plugin-" + [Guid]::NewGuid())
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        $sums = Join-Path $tmp 'checksums.txt'
        Invoke-WebRequest -UseBasicParsing -Uri "https://github.com/$repo/releases/latest/download/checksums.txt" -OutFile $sums
        $line = Get-Content $sums | Where-Object { $_ -match "^([0-9a-f]{64})\s+(xverctl_([^_]+)_windows_$arch\.zip)$" } | Select-Object -First 1
        if (-not $line) { throw "no windows/$arch build in the latest release" }
        $null = $line -match "^([0-9a-f]{64})\s+(xverctl_([^_]+)_windows_$arch\.zip)$"
        $want = $Matches[1]; $archive = $Matches[2]; $version = $Matches[3]
        if ((Test-Path $bin) -and ((& $bin version 2>$null) -match "^xverctl $([regex]::Escape($version)) ")) { return }
        Say "downloading xverctl $version for windows/$arch (once) into $dir"
        $zip = Join-Path $tmp $archive
        Invoke-WebRequest -UseBasicParsing -Uri "https://github.com/$repo/releases/download/v$version/$archive" -OutFile $zip
        $got = (Get-FileHash -Algorithm SHA256 $zip).Hash.ToLower()
        if ($got -ne $want) { throw "checksum mismatch for $archive; not using it" }
        Expand-Archive -Path $zip -DestinationPath (Join-Path $tmp 'x') -Force
        New-Item -ItemType Directory -Force -Path $binDir | Out-Null
        Move-Item -Force (Join-Path $tmp 'x\xverctl.exe') "$bin.new"
        Move-Item -Force "$bin.new" $bin
    } finally {
        Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
    }
}

if (-not (Test-Path $bin)) {
    try { Get-Latest } catch { Say "could not download xverctl ($($_.Exception.Message)); install it from https://github.com/xver-cloud/xverctl#install"; exit 1 }
    New-Item -ItemType File -Force -Path $stamp | Out-Null
} elseif (-not (Test-Path $stamp) -or ((Get-Item $stamp).LastWriteTime -lt (Get-Date).AddDays(-7))) {
    try { Get-Latest } catch { }
    New-Item -ItemType File -Force -Path $stamp | Out-Null
}
Write-Output $bin
