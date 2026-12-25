@echo off
rem ASCII only on purpose (see the identity launcher). Panel output is UTF-8 from the Go binary.
chcp 65001 >nul
title YunRemote - Server Panel
if not exist "%~dp0server" mkdir "%~dp0server"
cd /d "%~dp0server"
echo Starting local panel on http://127.0.0.1:8088/
start "" http://127.0.0.1:8088/
"%~dp0yunremote-hub.exe"
echo.
echo Panel stopped. Press any key to close.
pause >nul
