Unicode true
!include "MUI2.nsh"

!define APP "Dorm Movie Log"
!define EXE "DormMovieLog.exe"
!define UNKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\DormMovieLog"
!define VERSION "2.0"

Name "${APP}"
OutFile "DormMovieLog-Setup.exe"
InstallDir "$PROGRAMFILES64\${APP}"
; An update (build.ps1 runs this with /S) goes to wherever it was installed before
InstallDirRegKey HKLM "${UNKEY}" "InstallLocation"
RequestExecutionLevel admin
BrandingText "${APP}"

!define MUI_ICON "app.ico"
!define MUI_UNICON "app.ico"
!define MUI_WELCOMEPAGE_TITLE "Dorm Movie Log"
!define MUI_WELCOMEPAGE_TEXT "Installs the dorm movie list on this laptop.$\r$\n$\r$\nIt starts automatically with Windows, saves everything on this PC, and lets Jake, Liam and Owen add movies from their own phones or laptops, on the same Wi-Fi or from anywhere with Tailscale.$\r$\n$\r$\nPassword: 1234"
!define MUI_FINISHPAGE_RUN
!define MUI_FINISHPAGE_RUN_TEXT "Open Dorm Movie Log now"
!define MUI_FINISHPAGE_RUN_FUNCTION LaunchApp
!define MUI_FINISHPAGE_SHOWREADME "$INSTDIR\README.txt"
!define MUI_FINISHPAGE_SHOWREADME_TEXT "Show the quick guide"
!define MUI_FINISHPAGE_SHOWREADME_NOTCHECKED

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Function LaunchApp
  ; Start through Explorer so the app runs as you, not as administrator.
  Exec '"$WINDIR\explorer.exe" "$INSTDIR\${EXE}"'
FunctionEnd

Section "Install"
  nsExec::Exec 'taskkill /F /IM ${EXE}'
  Sleep 500
  SetOutPath "$INSTDIR"
  File "${EXE}"
  File "app.ico"
  File "README.txt"
  WriteUninstaller "$INSTDIR\Uninstall.exe"

  SetShellVarContext current
  CreateDirectory "$SMPROGRAMS\${APP}"
  CreateShortcut "$SMPROGRAMS\${APP}\${APP}.lnk" "$INSTDIR\${EXE}" "" "$INSTDIR\app.ico"
  ; opens settings.txt in Notepad: password, names, TMDB key
  CreateShortcut "$SMPROGRAMS\${APP}\${APP} settings.lnk" "$INSTDIR\${EXE}" "-settings" "$INSTDIR\app.ico"
  CreateShortcut "$SMPROGRAMS\${APP}\Uninstall ${APP}.lnk" "$INSTDIR\Uninstall.exe"
  CreateShortcut "$DESKTOP\${APP}.lnk" "$INSTDIR\${EXE}" "" "$INSTDIR\app.ico"
  ; Start quietly with Windows
  CreateShortcut "$SMSTARTUP\${APP}.lnk" "$INSTDIR\${EXE}" "-background" "$INSTDIR\app.ico"

  ; Let friends on the network reach port 8080
  nsExec::Exec 'netsh advfirewall firewall delete rule name="${APP}"'
  nsExec::Exec 'netsh advfirewall firewall add rule name="${APP}" dir=in action=allow program="$INSTDIR\${EXE}" protocol=TCP localport=8080 profile=any enable=yes'
  ; Tailscale's connections (UDP), so turning on "friends from anywhere" doesn't pop up a firewall prompt
  nsExec::Exec 'netsh advfirewall firewall delete rule name="${APP} (Tailscale)"'
  nsExec::Exec 'netsh advfirewall firewall add rule name="${APP} (Tailscale)" dir=in action=allow program="$INSTDIR\${EXE}" protocol=UDP profile=any enable=yes'

  WriteRegStr HKLM "${UNKEY}" "DisplayName" "${APP}"
  WriteRegStr HKLM "${UNKEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKLM "${UNKEY}" "DisplayIcon" "$INSTDIR\app.ico"
  WriteRegStr HKLM "${UNKEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKLM "${UNKEY}" "Publisher" "Jacob Courchaine"
  WriteRegStr HKLM "${UNKEY}" "DisplayVersion" "${VERSION}"
  WriteRegDWORD HKLM "${UNKEY}" "NoModify" 1
  WriteRegDWORD HKLM "${UNKEY}" "NoRepair" 1
SectionEnd

Section "Uninstall"
  nsExec::Exec 'taskkill /F /IM ${EXE}'
  Sleep 500
  SetShellVarContext current
  Delete "$SMSTARTUP\${APP}.lnk"
  Delete "$DESKTOP\${APP}.lnk"
  RMDir /r "$SMPROGRAMS\${APP}"
  Delete "$INSTDIR\${EXE}"
  Delete "$INSTDIR\app.ico"
  Delete "$INSTDIR\README.txt"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
  nsExec::Exec 'netsh advfirewall firewall delete rule name="${APP}"'
  nsExec::Exec 'netsh advfirewall firewall delete rule name="${APP} (Tailscale)"'
  DeleteRegKey HKLM "${UNKEY}"
  ; Your list in %LOCALAPPDATA%\DormMovieLog is kept on purpose.
SectionEnd
