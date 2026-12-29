# Start the software-opengl package the way a user does and check that its
# window opens. The runners have no OpenGL driver, so this really needs Mesa.

$ErrorActionPreference = 'Stop'
$dir = Join-Path $env:RUNNER_TEMP 'package test'  # with a space on purpose
Expand-Archive (Get-Item out/*-software-opengl.zip).FullName $dir
Start-Process (Get-ChildItem $dir -Recurse -Filter *.cmd).FullName

$title = ''
for ($i = 0; $i -lt 30 -and !$title; $i++) {
	Start-Sleep 1
	$p = Get-Process parcp-desktop -ErrorAction SilentlyContinue
	if ($p) { $title = $p.MainWindowTitle }
}
"window title: '$title'"
if ($title -notlike 'PARCP Desktop*') { throw 'the program window did not open' }
$p.Modules | Where-Object ModuleName -match 'opengl32|gallium' | ForEach-Object FileName
$null = $p.CloseMainWindow()
if (!$p.WaitForExit(10000)) { throw 'the program did not exit' }
