# Installs udonecms: irm https://cms.udone.dev/install.ps1 | iex
#
# It downloads the Windows binary from the GitHub release, checks it against
# the release's SHA256SUMS, and puts it in ~\.udone\bin,
# where udone is.
#
#   $env:UDONE_CMS_VERSION   a version from 0.2.0 on (default: the latest release)
#   $env:UDONE_INSTALL       where to install (default: ~\.udone)

# iex runs this in the caller's session: the script block keeps its variables
# and preferences out of it.
& {
  $ErrorActionPreference = 'Stop'
  # Windows PowerShell draws progress for every chunk, which makes the download
  # many times slower.
  $ProgressPreference = 'SilentlyContinue'

  $repo = 'udone-dev/cms'
  $installDir = if ($env:UDONE_INSTALL) { $env:UDONE_INSTALL } else { Join-Path $HOME '.udone' }
  $binDir = Join-Path $installDir 'bin'

  $arch = switch ($env:PROCESSOR_ARCHITECTURE) {
    'AMD64' { 'amd64' }
    'ARM64' { 'arm64' }
    default { throw "udonecms install: unsupported processor $($env:PROCESSOR_ARCHITECTURE)" }
  }
  $asset = "udonecms-windows-$arch.exe"

  $base = if ($env:UDONE_CMS_VERSION) {
    "https://github.com/$repo/releases/download/v$($env:UDONE_CMS_VERSION.TrimStart('v'))"
  } else {
    "https://github.com/$repo/releases/latest/download"
  }

  $tmp = Join-Path ([IO.Path]::GetTempPath()) ("udonecms-" + [Guid]::NewGuid())
  New-Item -ItemType Directory -Path $tmp | Out-Null
  try {
    Write-Host "Downloading $asset from $base"
    $file = Join-Path $tmp $asset
    Invoke-WebRequest -UseBasicParsing -Uri "$base/$asset" -OutFile $file
    $sums = (Invoke-WebRequest -UseBasicParsing -Uri "$base/SHA256SUMS").Content
    if ($sums -is [byte[]]) { $sums = [Text.Encoding]::UTF8.GetString($sums) }

    $expected = $null
    foreach ($line in $sums -split "`n") {
      $parts = $line.Trim() -split '\s+'
      if ($parts.Count -eq 2 -and $parts[1].TrimStart('*') -eq $asset) { $expected = $parts[0] }
    }
    if (-not $expected) { throw "udonecms install: SHA256SUMS has no entry for $asset" }
    $actual = (Get-FileHash -Algorithm SHA256 -Path $file).Hash.ToLower()
    if ($actual -ne $expected.ToLower()) { throw "udonecms install: checksum mismatch for ${asset}: expected $expected, got $actual" }
    Write-Host 'Checksum OK'

    New-Item -ItemType Directory -Force -Path $binDir | Out-Null
    $target = Join-Path $binDir 'udonecms.exe'
    Move-Item -Force -Path $file -Destination $target
    Write-Host "Installed $(& $target version) to $target"
    Write-Host "To verify where it was built: gh attestation verify $target --repo $repo"
  } finally {
    Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
  }

  $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
  if (-not (($userPath -split ';') -contains $binDir)) {
    Write-Host "Adding $binDir to your user PATH"
    $newPath = if ($userPath) { "$userPath;$binDir" } else { $binDir }
    [Environment]::SetEnvironmentVariable('Path', $newPath, 'User')
    $env:Path = "$env:Path;$binDir"
    Write-Host 'Open a new terminal for other windows to see it.'
  }

  $old = Join-Path $binDir 'udone-cms.exe'
  if (Test-Path $old) { Write-Host "udone-cms is now udonecms; you can delete $old" }
  Write-Host 'Get started: cd my-site; udonecms serve'
}
