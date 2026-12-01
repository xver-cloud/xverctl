@echo off
rem xverctl for the Claude Code plugin on Windows; see bin/xverctl (macOS and Linux). It runs
rem XVERCTL_BIN, else the xverctl.exe that xverctl.ps1 picks: a recent one on PATH, or a checked download.
setlocal
if defined XVERCTL_BIN (
  "%XVERCTL_BIN%" %*
  exit /b
)
set "XVERCTL_EXE="
for /f "usebackq delims=" %%i in (`powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "%~dp0xverctl.ps1"`) do set "XVERCTL_EXE=%%i"
if not defined XVERCTL_EXE exit /b 1
"%XVERCTL_EXE%" %*
