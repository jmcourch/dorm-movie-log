# Builds Dorm Movie Log and updates the copy installed on this laptop.
#
#   build.cmd             check the code, build the app and installer, then update the
#                         installed app and restart it in the background (Windows asks for
#                         admin permission once, because it's installed in Program Files)
#   build.cmd -NoUpdate   only build
#
# Pages that friends have open reload into the new version by themselves.
param([switch]$NoUpdate)

$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot
# The installer is a 32-bit program, so on 64-bit Windows its entry lands under WOW6432Node
$key = 'HKLM:\Software\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\DormMovieLog',
       'HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\DormMovieLog' |
       Where-Object { Test-Path $_ } | Select-Object -First 1

function Step($text) { Write-Host "`n==> $text" -ForegroundColor Cyan }
function Check($what) { if ($LASTEXITCODE -ne 0) { throw "$what failed (exit code $LASTEXITCODE)" } }

# Started by double-clicking build.cmd? Then keep the window open at the end so the result can be read.
Add-Type -Namespace DML -Name Console -MemberDefinition '[DllImport("kernel32.dll")] public static extern uint GetConsoleProcessList(uint[] list, uint count);'
$attached = [DML.Console]::GetConsoleProcessList((New-Object 'UInt32[]' 8), 8) # 1-2 = only us (and build.cmd)
$ownWindow = $attached -ge 1 -and $attached -le 2

$failed = $false
try {
    Step 'Checking the code (go vet)'
    go vet ./...; Check 'go vet'

    Step 'Building build\DormMovieLog.exe'
    $oldGOOS, $oldCGO = $env:GOOS, $env:CGO_ENABLED
    $env:GOOS = 'windows'; $env:CGO_ENABLED = '0'
    go build -trimpath -ldflags '-H windowsgui -s -w' -o build/DormMovieLog.exe .
    $built = $LASTEXITCODE
    $env:GOOS, $env:CGO_ENABLED = $oldGOOS, $oldCGO
    if ($built -ne 0) { throw "go build failed (exit code $built)" }

    Step 'Building the installer (build\DormMovieLog-Setup.exe)'
    $nsis = (Get-Command makensis -ErrorAction SilentlyContinue).Source
    foreach ($dir in ${env:ProgramFiles(x86)}, $env:ProgramFiles) {
        if (-not $nsis -and $dir -and (Test-Path "$dir\NSIS\makensis.exe")) { $nsis = "$dir\NSIS\makensis.exe" }
    }
    if (-not $nsis) { throw 'NSIS (makensis) is not installed. Get it from https://nsis.sourceforge.io/' }
    & $nsis /V2 build/installer.nsi; Check 'makensis'

    if ($NoUpdate) {
        Write-Host "`nBuilt. Not updating the installed app (-NoUpdate)." -ForegroundColor Green
    } elseif (-not $key) {
        Write-Host "`nBuilt. Dorm Movie Log isn't installed on this laptop yet: run build\DormMovieLog-Setup.exe once." -ForegroundColor Yellow
        Write-Host 'After that, every build updates it automatically.'
    } else {
        Step 'Updating the installed app (click Yes when Windows asks)'
        $setup = Start-Process -FilePath (Resolve-Path 'build\DormMovieLog-Setup.exe') -ArgumentList '/S' -Verb RunAs -Wait -PassThru
        if ($null -ne $setup.ExitCode -and $setup.ExitCode -ne 0) { throw "The installer stopped with exit code $($setup.ExitCode)" }
        $reg = Get-ItemProperty $key
        $dir = $reg.InstallLocation
        if (-not $dir -and $reg.UninstallString) { $dir = Split-Path ($reg.UninstallString -replace '"', '') }
        if (-not $dir) { $dir = Join-Path $env:ProgramFiles 'Dorm Movie Log' }
        # Start it as you (not as administrator), quietly, like it does at Windows startup. Windows
        # starts it (WMI), not this window: run from an app's own terminal (the Claude desktop app's,
        # say), a program started from here would share that app's private copy of AppData, and the
        # list would be saved there instead of in %LOCALAPPDATA%\DormMovieLog, then seem lost after
        # the next restart, when Windows starts the app the usual way.
        $exe = Join-Path $dir 'DormMovieLog.exe'
        $run = Invoke-CimMethod -ClassName Win32_Process -MethodName Create -Arguments @{ CommandLine = "`"$exe`" -background"; CurrentDirectory = $dir }
        if ($run.ReturnValue -ne 0) { throw "Updated, but couldn't start it (error $($run.ReturnValue)). Open Dorm Movie Log from the Start menu." }
        Write-Host "`nUpdated and running. Pages your friends have open switch to the new version by themselves." -ForegroundColor Green
    }
} catch {
    $failed = $true
    Write-Host "`n$($_.Exception.Message)" -ForegroundColor Red
}
if ($ownWindow) { try { Read-Host "`nPress Enter to close" | Out-Null } catch {} } # no keyboard (run by a tool): just finish
if ($failed) { exit 1 }
