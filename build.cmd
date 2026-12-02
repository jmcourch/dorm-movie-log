@echo off
rem Builds Dorm Movie Log and updates the copy installed on this laptop (see build.ps1).
rem Double-click it, or run "build.cmd" (add -NoUpdate to only build).
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0build.ps1" %*
exit /b %errorlevel%
