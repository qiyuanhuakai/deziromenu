; NSIS Per-User Installer for DeziroMenu v0.1.6 (Windows amd64 & arm64, zero elevation required).
; Built with makensis (native or via Docker):
;   makensis -DVERSION=0.1.6 -DARCH=amd64 -DSTAGE_DIR=... -DICON_PATH=... -DOUT_FILE=... deziromenu.nsi

Unicode True
!include "MUI2.nsh"

!ifndef VERSION
  !define VERSION "0.1.6"
!endif
!ifndef ARCH
  !define ARCH "amd64"
!endif
!ifndef STAGE_DIR
  !define STAGE_DIR "..\..\dist\win-stage-${ARCH}"
!endif
!ifndef ICON_PATH
  !define ICON_PATH "..\icons\deziromenu.ico"
!endif
!ifndef OUT_FILE
  !define OUT_FILE "..\..\dist\deziromenu-${VERSION}-windows-${ARCH}-setup.exe"
!endif

Name "DeziroMenu ${VERSION} (${ARCH})"
OutFile "${OUT_FILE}"
InstallDir "$LOCALAPPDATA\Programs\DeziroMenu"
InstallDirRegKey HKCU "Software\DeziroMenu" "InstallDir"
RequestExecutionLevel user
SetCompressor /SOLID lzma

Icon "${ICON_PATH}"
UninstallIcon "${ICON_PATH}"
!define MUI_ICON "${ICON_PATH}"
!define MUI_UNICON "${ICON_PATH}"
!define MUI_ABORTWARNING

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_RUN "$INSTDIR\deziromenu.exe"
!define MUI_FINISHPAGE_RUN_PARAMETERS "--search"
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "English"
!insertmacro MUI_LANGUAGE "SimpChinese"

; Cleanly stop any running DeziroMenu processes before upgrading or overwriting binaries (v0.1.6 REG-032).
Function .onInit
  nsExec::ExecToStack 'taskkill /F /IM deziromenu.exe'
  Pop $0
  Pop $1
  nsExec::ExecToStack 'taskkill /F /IM deziromenud.exe'
  Pop $0
  Pop $1
  nsExec::ExecToStack 'taskkill /F /IM deziromenu-extractor.exe'
  Pop $0
  Pop $1
  nsExec::ExecToStack 'taskkill /F /IM deziromenuctl.exe'
  Pop $0
  Pop $1
  nsExec::ExecToStack 'taskkill /F /IM deziromenu-ntfs-helper.exe'
  Pop $0
  Pop $1
  Sleep 400
FunctionEnd

Function un.onInit
  nsExec::ExecToStack 'taskkill /F /IM deziromenu.exe'
  Pop $0
  Pop $1
  nsExec::ExecToStack 'taskkill /F /IM deziromenud.exe'
  Pop $0
  Pop $1
  nsExec::ExecToStack 'taskkill /F /IM deziromenu-extractor.exe'
  Pop $0
  Pop $1
  nsExec::ExecToStack 'taskkill /F /IM deziromenuctl.exe'
  Pop $0
  Pop $1
  nsExec::ExecToStack 'taskkill /F /IM deziromenu-ntfs-helper.exe'
  Pop $0
  Pop $1
  Sleep 400
FunctionEnd

Section "DeziroMenu Core (Required)" SecCore
  SectionIn RO
  SetOutPath "$INSTDIR"

  File "${STAGE_DIR}\deziromenu.exe"
  File "${STAGE_DIR}\deziromenud.exe"
  File "${STAGE_DIR}\deziromenuctl.exe"
  File "${STAGE_DIR}\deziromenu-extractor.exe"
  File "${STAGE_DIR}\deziromenu-ntfs-helper.exe"
  File "${ICON_PATH}"
  File "${STAGE_DIR}\README.md"
  File /nonfatal "${STAGE_DIR}\LICENSE"
  File /nonfatal "${STAGE_DIR}\THIRD_PARTY_NOTICES.md"

  WriteUninstaller "$INSTDIR\Uninstall.exe"

  ; Start Menu shortcuts (Search + Launchpad + Uninstall)
  CreateDirectory "$SMPROGRAMS\DeziroMenu"
  CreateShortcut "$SMPROGRAMS\DeziroMenu\DeziroMenu.lnk" "$INSTDIR\deziromenu.exe" "--search" "$INSTDIR\deziromenu.ico" 0
  CreateShortcut "$SMPROGRAMS\DeziroMenu\DeziroMenu Launchpad.lnk" "$INSTDIR\deziromenu.exe" "--launchpad" "$INSTDIR\deziromenu.ico" 0
  CreateShortcut "$SMPROGRAMS\DeziroMenu\Uninstall DeziroMenu.lnk" "$INSTDIR\Uninstall.exe" "" "$INSTDIR\deziromenu.ico" 0

  ; Per-user Add/Remove Programs metadata
  WriteRegStr HKCU "Software\DeziroMenu" "InstallDir" "$INSTDIR"
  WriteRegStr HKCU "Software\DeziroMenu" "Version" "${VERSION}"
  WriteRegStr HKCU "Software\DeziroMenu" "Arch" "${ARCH}"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\DeziroMenu" "DisplayName" "DeziroMenu ${VERSION} (${ARCH})"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\DeziroMenu" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\DeziroMenu" "Publisher" "Deziro"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\DeziroMenu" "DisplayIcon" "$INSTDIR\deziromenu.ico"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\DeziroMenu" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\DeziroMenu" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegDWORD HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\DeziroMenu" "NoModify" 1
  WriteRegDWORD HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\DeziroMenu" "NoRepair" 1
SectionEnd

Section /o "Start DeziroMenu at sign-in" SecAutostart
  ; Single user-level autostart entry (Spec §17.2)
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "DeziroMenu" '"$INSTDIR\deziromenu.exe"'
SectionEnd

Section "Uninstall"
  ; Remove binaries, shortcuts, and autostart ONLY.
  ; Preserves %LOCALAPPDATA%\DeziroMenu user data by default and NEVER touches indexed user files (Spec §14.3).
  DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "DeziroMenu"
  DeleteRegKey HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\DeziroMenu"
  DeleteRegKey HKCU "Software\DeziroMenu"

  Delete "$SMPROGRAMS\DeziroMenu\DeziroMenu.lnk"
  Delete "$SMPROGRAMS\DeziroMenu\DeziroMenu Launchpad.lnk"
  Delete "$SMPROGRAMS\DeziroMenu\Uninstall DeziroMenu.lnk"
  RMDir "$SMPROGRAMS\DeziroMenu"

  Delete "$INSTDIR\deziromenu.exe"
  Delete "$INSTDIR\deziromenud.exe"
  Delete "$INSTDIR\deziromenuctl.exe"
  Delete "$INSTDIR\deziromenu-extractor.exe"
  Delete "$INSTDIR\deziromenu-ntfs-helper.exe"
  Delete "$INSTDIR\deziromenu.ico"
  Delete "$INSTDIR\README.md"
  Delete "$INSTDIR\LICENSE"
  Delete "$INSTDIR\THIRD_PARTY_NOTICES.md"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
SectionEnd
