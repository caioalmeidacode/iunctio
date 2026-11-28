@echo off
REM Builds Iunctio.exe (requires Go 1.24+: https://go.dev/dl/)
cd /d "%~dp0"
if not exist rsrc_windows_amd64.syso go run tools/winres/main.go
set CGO_ENABLED=0
go build -trimpath -ldflags "-s -w -H windowsgui" -o dist\Iunctio.exe .
if errorlevel 1 (
  echo.
  echo Build failed.
  pause
  exit /b 1
)
echo.
echo Done: dist\Iunctio.exe
pause
