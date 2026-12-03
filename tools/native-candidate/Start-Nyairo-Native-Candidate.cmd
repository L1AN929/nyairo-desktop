@echo off
setlocal
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "%~dp0Start-Nyairo-Native-Candidate.ps1" %*
exit /b %ERRORLEVEL%
