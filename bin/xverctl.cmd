@echo off
rem xverctl for the Claude Code plugin on Windows; see bin/xverctl (macOS and Linux). It runs
rem XVERCTL_BIN, else another xverctl.exe on PATH, else a copy that xverctl.ps1 downloads and checks.
setlocal
if defined XVERCTL_BIN (
  "%XVERCTL_BIN%" %*
  exit /b
)
for /f "delims=" %%p in ('where xverctl.exe 2^>nul') do (
  "%%p" %*
  exit /b
)
set "XVERCTL_EXE="
for /f "usebackq delims=" %%i in (`powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "%~dp0xverctl.ps1"`) do set "XVERCTL_EXE=%%i"
if not defined XVERCTL_EXE exit /b 1
"%XVERCTL_EXE%" %*
