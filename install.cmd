@echo off
REM Install askx prebuilt binary on Windows from GitHub Releases.
REM   curl -fsSL https://raw.githubusercontent.com/muthuishere/askx/main/install.cmd -o install.cmd && install.cmd
setlocal
powershell -NoProfile -ExecutionPolicy Bypass -Command "irm https://raw.githubusercontent.com/muthuishere/askx/main/install.ps1 | iex"
exit /b %ERRORLEVEL%
