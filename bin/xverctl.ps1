# Called by xverctl.cmd: makes sure a checked copy of xverctl.exe is in the cache folder and prints
# its path (the only line on standard output). Messages go to standard error.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
$repo = 'xver-cloud/xverctl'
function Say($m) { [Console]::Error.WriteLine("xverctl (plugin): $m") }

$dir = $env:XVERCTL_CACHE_DIR
if (-not $dir) { $dir = $env:CLAUDE_PLUGIN_DATA }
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
