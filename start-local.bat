@echo off
cd /d "%~dp0"
if not exist data mkdir data
echo Starting Yabox on http://127.0.0.1:8080 (Console: http://127.0.0.1:8080/ops) ...
yabox.exe serve -c config.local.yaml
pause
