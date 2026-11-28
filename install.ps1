# Install askx prebuilt binary on Windows from GitHub Releases.
#   irm https://raw.githubusercontent.com/muthuishere/askx/main/install.ps1 | iex
$ErrorActionPreference = "Stop"

$Repo = "muthuishere/askx"
$Version = $env:ASKX_VERSION
if (-not $Version) {
  $Release = Invoke-RestMethod -Uri "https://api.github.com/repos/$Repo/releases/latest" -Headers @{ "User-Agent" = "askx-installer" }
  $Version = $Release.tag_name
}
if (-not $Version) {
  throw "Could not determine latest askx release version."
}

$VerNoV = $Version.TrimStart("v")
$Asset = "askx_${VerNoV}_windows_amd64.zip"
$BaseUrl = "https://github.com/$Repo/releases/download/$Version"
$InstallDir = if ($env:ASKX_INSTALL_DIR) { $env:ASKX_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA "askx\bin" }

$Tmp = Join-Path ([System.IO.Path]::GetTempPath()) ("askx-install-" + [System.Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $Tmp | Out-Null

try {
  Write-Host "Downloading askx $Version (windows/amd64)..."
  $ZipPath = Join-Path $Tmp $Asset
  $SumPath = Join-Path $Tmp "checksums.txt"
  Invoke-WebRequest -Uri "$BaseUrl/$Asset" -OutFile $ZipPath -UseBasicParsing
  Invoke-WebRequest -Uri "$BaseUrl/checksums.txt" -OutFile $SumPath -UseBasicParsing

  $Line = Get-Content $SumPath | Where-Object { $_ -match "\s$([regex]::Escape($Asset))$" } | Select-Object -First 1
  if (-not $Line) { throw "Checksum for $Asset not found in checksums.txt" }
  $Expected = ($Line -split "\s+")[0].ToLowerInvariant()
  $Actual = (Get-FileHash -Path $ZipPath -Algorithm SHA256).Hash.ToLowerInvariant()
  if ($Actual -ne $Expected) {
    throw "Checksum mismatch for $Asset (expected $Expected, got $Actual)"
  }

  Expand-Archive -Path $ZipPath -DestinationPath $Tmp -Force
  New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
  Copy-Item -Path (Join-Path $Tmp "askx.exe") -Destination (Join-Path $InstallDir "askx.exe") -Force

  $UserPath = [Environment]::GetEnvironmentVariable("Path", "User")
  if (-not $UserPath -or ($UserPath -split ";" | Where-Object { $_ -ieq $InstallDir }).Count -eq 0) {
    $NewPath = if ($UserPath) { "$UserPath;$InstallDir" } else { $InstallDir }
    [Environment]::SetEnvironmentVariable("Path", $NewPath, "User")
    $env:Path = "$env:Path;$InstallDir"
    Write-Host "Added $InstallDir to your User PATH (open a new terminal if needed)."
  }

  Write-Host "Installed askx $Version -> $(Join-Path $InstallDir 'askx.exe')"
  Write-Host "Next: askx init && askx doctor"
} finally {
  Remove-Item -Path $Tmp -Recurse -Force -ErrorAction SilentlyContinue
}
