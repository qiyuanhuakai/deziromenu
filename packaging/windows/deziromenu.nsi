; NSIS Per-User Installer for DeziroMenu (Windows amd64 & arm64, zero elevation required).
; Built with makensis (native or via Docker):
;   makensis -DVERSION=<semver> -DNUMERIC_VERSION=<PE> -DARCH=amd64 -DSTAGE_DIR=... -DICON_PATH=... -DOUT_FILE=... deziromenu.nsi

Unicode True
!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "WordFunc.nsh"

!ifndef VERSION
  !error "Pass VERSION and NUMERIC_VERSION via build-installer.ps1"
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
VIProductVersion "${NUMERIC_VERSION}"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "ProductName" "DeziroMenu"
VIAddVersionKey "FileDescription" "DeziroMenu Setup"
VIAddVersionKey "FileVersion" "${NUMERIC_VERSION}"
VIAddVersionKey "LegalCopyright" "Copyright (c) 2026 DeziroMenu Contributors (MITNC-1.0)"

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

; A quit message is asynchronous. Probe existing files without truncating
; them. Windows rejects GENERIC_WRITE while an executable is still mapped.
; Never start deleting files, removing shortcuts or replacing the launcher
; while an old GUI, CLI or helper is still using this installation.
!macro WaitForMenuImage image
  ${If} ${FileExists} "$INSTDIR\${image}"
    StrCpy $2 120
    ${Do}
      System::Call 'kernel32::CreateFileW(w "$INSTDIR\${image}", i 0x40000000, i 7, p 0, i 3, i 0, p 0) p.r1'
      ${If} $1 P<> -1
        System::Call 'kernel32::CloseHandle(p r1)'
        ${ExitDo}
      ${EndIf}
      ${IfNot} ${FileExists} "$INSTDIR\${image}"
        ${ExitDo}
      ${EndIf}
      IntOp $2 $2 - 1
      ${If} $2 == 0
        MessageBox MB_OK|MB_ICONSTOP "Cannot replace ${image}. Close DeziroMenu and check file permissions before trying again." /SD IDOK
        SetErrorLevel 3
        Abort
      ${EndIf}
      Sleep 100
    ${Loop}
  ${EndIf}
!macroend

; Do this only when the user actually installs into the registered
; directory or uninstalls. Cancelling the wizard must not stop anything.
!macro CloseLauncher
  ReadRegStr $0 HKCU "Software\DeziroMenu" "InstallDir"
  ${If} $0 == "$INSTDIR"
  ${AndIf} ${FileExists} "$INSTDIR\deziromenu.exe"
    nsExec::ExecToStack /TIMEOUT=4000 '"$INSTDIR\deziromenu.exe" --quit-installation "$INSTDIR\deziromenu.exe"'
    Pop $0
    Pop $1
  ${EndIf}
  !insertmacro WaitForMenuImage "deziromenu.exe"
  !insertmacro WaitForMenuImage "deziromenuctl.exe"
  !insertmacro WaitForMenuImage "deziromenu-worker.exe"
!macroend

; The installer may be upgrading an older, still-running controller. Windows allows an image to
; continue running under its old name while the next version is installed.
; Retry cleanup of the old images on the next installation or uninstall.
!macro InstallEngineImage image
  Delete "$INSTDIR\${image}.previous"
  Rename "$INSTDIR\${image}" "$INSTDIR\${image}.previous"
  ClearErrors
  File "${STAGE_DIR}\${image}"
  Delete "$INSTDIR\${image}.previous"
  ClearErrors
!macroend

Section "DeziroMenu Core (Required)" SecCore
  SectionIn RO
  ; Compare numeric PE versions before asking the old launcher to exit.
  ReadRegStr $0 HKCU "Software\DeziroMenu" "NumericVersion"
  ${If} $0 != ""
    ${VersionCompare} $0 "${NUMERIC_VERSION}" $1
    ${If} $1 == 1
      MessageBox MB_OK|MB_ICONSTOP "A newer DeziroMenu is installed. Back up data and check the schema before downgrading." /SD IDOK
      SetErrorLevel 2
      Abort
    ${EndIf}
  ${EndIf}
  !insertmacro CloseLauncher
  SetOutPath "$INSTDIR"

  File "${STAGE_DIR}\deziromenu.exe"
  !insertmacro InstallEngineImage "deziromenud.exe"
  !insertmacro InstallEngineImage "seekfs.exe"
  !insertmacro InstallEngineImage "deziromenu-worker.exe"
  File "${STAGE_DIR}\deziromenuctl.exe"
  File "${STAGE_DIR}\seekfs-LICENSE"
  File "${STAGE_DIR}\seekfs-NOTICE.md"
  Delete "$INSTDIR\deziromenu-extractor.exe"
  Delete "$INSTDIR\deziromenu-ntfs-helper.exe"
  File "${ICON_PATH}"
  !include "${STAGE_DIR}\install-guides.nsh"
  File "${STAGE_DIR}\README.md"
  File "${STAGE_DIR}\LICENSE"
  File "${STAGE_DIR}\THIRD_PARTY_NOTICES.md"

  ; Retire the private controller only after copying the new binaries.
  ; The next primary launch obtains the new UAC grant, including after /S.
  ReadRegStr $0 HKCU "Software\DeziroMenu" "InstallDir"
  ${If} $0 == "$INSTDIR"
    nsExec::ExecToStack /TIMEOUT=10000 '"$INSTDIR\deziromenud.exe" retire-seekfs-for-upgrade'
    Pop $0
    Pop $1
    ${If} $0 != 0
      DetailPrint "SeekFS session busy. The launcher will retry the handoff."
    ${EndIf}
    Delete "$INSTDIR\deziromenud.exe.previous"
    Delete "$INSTDIR\seekfs.exe.previous"
  ${EndIf}

  WriteUninstaller "$INSTDIR\Uninstall.exe"

  ; Start Menu shortcuts (Search + Launchpad + Uninstall)
  CreateDirectory "$SMPROGRAMS\DeziroMenu"
  CreateShortcut "$SMPROGRAMS\DeziroMenu\DeziroMenu.lnk" "$INSTDIR\deziromenu.exe" "--search" "$INSTDIR\deziromenu.ico" 0
  CreateShortcut "$SMPROGRAMS\DeziroMenu\DeziroMenu Launchpad.lnk" "$INSTDIR\deziromenu.exe" "--launchpad" "$INSTDIR\deziromenu.ico" 0
  CreateShortcut "$SMPROGRAMS\DeziroMenu\Uninstall DeziroMenu.lnk" "$INSTDIR\Uninstall.exe" "" "$INSTDIR\deziromenu.ico" 0

  ; Per-user Add/Remove Programs metadata
  WriteRegStr HKCU "Software\DeziroMenu" "InstallDir" "$INSTDIR"
  WriteRegStr HKCU "Software\DeziroMenu" "NumericVersion" "${NUMERIC_VERSION}"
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
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "DeziroMenu" '"$INSTDIR\deziromenu.exe" --background'
SectionEnd

Section /o "Explorer - Search in this folder" SecSearchHere
  WriteRegStr HKCU "Software\Classes\Directory\shell\DeziroMenu.Search" "" "Search in DeziroMenu"
  WriteRegStr HKCU "Software\Classes\Directory\shell\DeziroMenu.Search" "Icon" '"$INSTDIR\deziromenu.exe",0'
  WriteRegStr HKCU "Software\Classes\Directory\shell\DeziroMenu.Search\command" "" '"$INSTDIR\deziromenu.exe" --search --in "%1\."'
  WriteRegStr HKCU "Software\Classes\Directory\Background\shell\DeziroMenu.Search" "" "Search in DeziroMenu"
  WriteRegStr HKCU "Software\Classes\Directory\Background\shell\DeziroMenu.Search" "Icon" '"$INSTDIR\deziromenu.exe",0'
  WriteRegStr HKCU "Software\Classes\Directory\Background\shell\DeziroMenu.Search\command" "" '"$INSTDIR\deziromenu.exe" --search --in "%V\."'
SectionEnd

Function .onInit
  ReadRegStr $0 HKCU "Software\Classes\Directory\shell\DeziroMenu.Search\command" ""
  ${If} $0 != ""
    SectionSetFlags ${SecSearchHere} 1
  ${EndIf}
FunctionEnd

Section -ExplorerCleanup
  SectionGetFlags ${SecSearchHere} $0
  IntOp $0 $0 & 1
  ${If} $0 == 0
    DeleteRegKey HKCU "Software\Classes\Directory\shell\DeziroMenu.Search"
    DeleteRegKey HKCU "Software\Classes\Directory\Background\shell\DeziroMenu.Search"
  ${EndIf}
SectionEnd

Section "Uninstall"
  !insertmacro CloseLauncher
  DeleteRegKey HKCU "Software\Classes\Directory\shell\DeziroMenu.Search"
  DeleteRegKey HKCU "Software\Classes\Directory\Background\shell\DeziroMenu.Search"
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
  Delete "$INSTDIR\deziromenud.exe.previous"
  Delete "$INSTDIR\seekfs.exe"
  Delete "$INSTDIR\seekfs.exe.previous"
  Delete "$INSTDIR\seekfs-LICENSE"
  Delete "$INSTDIR\seekfs-NOTICE.md"
  Delete "$INSTDIR\deziromenu-worker.exe"
  Delete "$INSTDIR\deziromenu-worker.exe.previous"
  Delete "$INSTDIR\deziromenuctl.exe"
  Delete "$INSTDIR\deziromenu-extractor.exe"
  Delete "$INSTDIR\deziromenu-ntfs-helper.exe"
  Delete "$INSTDIR\deziromenu.ico"
  !include "${STAGE_DIR}\remove-guides.nsh"
  Delete "$INSTDIR\README.md"
  Delete "$INSTDIR\LICENSE"
  Delete "$INSTDIR\THIRD_PARTY_NOTICES.md"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
SectionEnd
