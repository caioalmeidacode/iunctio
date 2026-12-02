@echo off
cd /d "%~dp0"
if not exist cmd\iunctio\rsrc_windows_amd64.syso go run tools/winres/main.go
set CGO_ENABLED=0
go build -trimpath -ldflags "-s -w -H windowsgui" -o dist\Iunctio.exe ./cmd/iunctio
if errorlevel 1 (
  echo.
  echo Build failed.
  pause
  exit /b 1
)
echo.
echo Done: dist\Iunctio.exe
pause
