@echo off
rem Draw with the CPU (Mesa llvmpipe) instead of the OpenGL graphics driver.
set GALLIUM_DRIVER=llvmpipe
start "" "%~dp0bin\parcp-desktop.exe"
