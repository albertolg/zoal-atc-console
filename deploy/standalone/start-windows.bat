@echo off
rem Starts the ZOAL ATC console with the config.yaml in this folder.
cd /d "%~dp0"
echo Starting the ZOAL ATC console. It reads X-Plane's airports first, which
echo can take a minute. It is ready when it prints a line that starts
echo with "aircraft". Keep this window open. Press Control-C to stop.
echo.
"%~dp0programs\console-windows.exe" -config config.yaml %*
rem Keeps the window, so that the reason it stopped can be read.
pause
