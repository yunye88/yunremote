@echo off
rem ASCII only on purpose: cmd.exe parses .cmd in the OEM codepage,
rem UTF-8 Chinese in the file would break the quoted path below.
chcp 65001 >nul
title YunRemote - Device Identity
"%~dp0yunremote-id.exe" show
echo.
echo Press any key to close.
pause >nul
