@echo off
REM Install askx prebuilt binary on Windows from GitHub Releases (pure CMD, no PowerShell).
REM   curl -fsSL https://raw.githubusercontent.com/muthuishere/askx/main/install.cmd -o install.cmd && install.cmd
REM It then runs askx install, which adds the askx skill and your askx agents to the coding agents it finds.
REM Set ASKX_NO_HOSTS=1 to leave them alone.
setlocal enabledelayedexpansion

set "REPO=muthuishere/askx"
set "INSTALL_DIR=%ASKX_INSTALL_DIR%"
if "%INSTALL_DIR%"=="" set "INSTALL_DIR=%LOCALAPPDATA%\askx\bin"
set "VERSION=%ASKX_VERSION%"

where curl.exe >nul 2>&1 || (echo askx install: curl.exe is required >&2 & exit /b 1)
where tar.exe >nul 2>&1 || (echo askx install: tar.exe is required >&2 & exit /b 1)

set "TMPDIR=%TEMP%\askx-install-%RANDOM%%RANDOM%"
mkdir "%TMPDIR%" || exit /b 1

if "%VERSION%"=="" (
  curl.exe -fsSL "https://api.github.com/repos/%REPO%/releases/latest" -o "%TMPDIR%\release.json" || goto :fail
  for /f "tokens=2 delims=:," %%A in ('findstr /C:"\"tag_name\"" "%TMPDIR%\release.json"') do (
    set "RAW=%%~A"
    set "RAW=!RAW: =!"
    set "RAW=!RAW:"=!"
    if "!VERSION!"=="" set "VERSION=!RAW!"
  )
)
if "%VERSION%"=="" (
  echo askx install: could not determine latest release tag >&2
  goto :fail
)

set "VER_NO_V=%VERSION%"
if "!VER_NO_V:~0,1!"=="v" set "VER_NO_V=!VER_NO_V:~1!"
set "ASSET=askx_%VER_NO_V%_windows_amd64.zip"
set "BASE_URL=https://github.com/%REPO%/releases/download/%VERSION%"

echo Downloading askx %VERSION% (windows/amd64)...
curl.exe -fsSL "%BASE_URL%/%ASSET%" -o "%TMPDIR%\%ASSET%" || goto :fail
curl.exe -fsSL "%BASE_URL%/checksums.txt" -o "%TMPDIR%\checksums.txt" || goto :fail

REM no /E: findstr matches the end of a line only when it ends in CRLF, and checksums.txt ends in LF
set "EXPECTED="
for /f "tokens=1,2" %%H in ('findstr /C:" %ASSET%" "%TMPDIR%\checksums.txt"') do (
  set "EXPECTED=%%H"
)
if "%EXPECTED%"=="" (
  echo askx install: checksum for %ASSET% not found in checksums.txt >&2
  goto :fail
)

set "ACTUAL="
for /f "skip=1 delims=" %%L in ('certutil -hashfile "%TMPDIR%\%ASSET%" SHA256') do (
  if "!ACTUAL!"=="" set "ACTUAL=%%L"
)
set "ACTUAL=!ACTUAL: =!"
if /I not "!ACTUAL!"=="!EXPECTED!" (
  echo askx install: checksum mismatch for %ASSET% ^(expected !EXPECTED!, got !ACTUAL!^) >&2
  goto :fail
)

tar.exe -xf "%TMPDIR%\%ASSET%" -C "%TMPDIR%" || goto :fail
if not exist "%INSTALL_DIR%" mkdir "%INSTALL_DIR%" || goto :fail
copy /Y "%TMPDIR%\askx.exe" "%INSTALL_DIR%\askx.exe" >nul || goto :fail

echo ;%PATH%; | findstr /I /C:";%INSTALL_DIR%;" >nul 2>&1
if errorlevel 1 (
  echo Add to your PATH: setx PATH "%%PATH%%;%INSTALL_DIR%"
)

echo Installed askx %VERSION% -^> %INSTALL_DIR%\askx.exe
if "%ASKX_NO_HOSTS%"=="" (
  "%INSTALL_DIR%\askx.exe" install <nul || echo The askx skill was not added to your coding agents. Try again with: askx install
)
echo Next: askx init ^&^& askx doctor
rmdir /S /Q "%TMPDIR%" >nul 2>&1
exit /b 0

:fail
rmdir /S /Q "%TMPDIR%" >nul 2>&1
exit /b 1
