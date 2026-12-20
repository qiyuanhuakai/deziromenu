; Inno Setup script for DeziroMenu Windows User Installer (no elevation required).
; Spec §14.3 / §17.2: User-level install, matching binaries, single optional login autostart,
; preserves %LOCALAPPDATA%\DeziroMenu on uninstall by default and never touches indexed user files.

#ifndef MyAppVersion
  #error Pass MyAppVersion (full version) and MyNumericVersion (PE version)
#endif

#ifndef MyAppArch
  #define MyAppArch "amd64"
#endif

#define MyAppName "DeziroMenu"
#define MyAppPublisher "Deziro"
#define MyAppExeName "deziromenu.exe"

[Setup]
AppId={{8D6B4F43-2C1B-4C0E-9E2E-8B57C98F01A1}
AppName={#MyAppName}
AppVersion={#MyAppVersion}
VersionInfoVersion={#MyNumericVersion}
VersionInfoProductTextVersion={#MyAppVersion}
AppPublisher={#MyAppPublisher}
AppCopyright=Copyright (c) 2026 DeziroMenu Contributors (MITNC-1.0)
DefaultDirName={localappdata}\Programs\{#MyAppName}
DefaultGroupName={#MyAppName}
PrivilegesRequired=lowest
#if MyAppArch == "arm64"
ArchitecturesAllowed=arm64
ArchitecturesInstallIn64BitMode=arm64
#else
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
#endif
OutputDir=..\..\dist
OutputBaseFilename=deziromenu-{#MyAppVersion}-windows-{#MyAppArch}-setup
SetupIconFile=..\icons\deziromenu.ico
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
DisableProgramGroupPage=yes
UninstallDisplayIcon={app}\deziromenu.ico
CloseApplications=no

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "searchhere"; Description: "Explorer - Search in this folder"; Flags: unchecked
Name: "desktopicon"; Description: "Create a desktop shortcut"; GroupDescription: "Additional shortcuts:"; Flags: unchecked
Name: "autostart"; Description: "Start DeziroMenu at sign-in (single user-level entry)"; GroupDescription: "Startup:"; Flags: unchecked

[Files]
Source: "..\..\dist\win-stage-{#MyAppArch}\deziromenu.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\dist\win-stage-{#MyAppArch}\deziromenud.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\dist\win-stage-{#MyAppArch}\deziromenuctl.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\dist\win-stage-{#MyAppArch}\deziromenu-worker.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\dist\win-stage-{#MyAppArch}\seekfs.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\dist\win-stage-{#MyAppArch}\seekfs-LICENSE"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\dist\win-stage-{#MyAppArch}\seekfs-NOTICE.md"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\dist\win-stage-{#MyAppArch}\THIRD_PARTY_NOTICES.md"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\icons\deziromenu.ico"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\dist\win-stage-{#MyAppArch}\LICENSE"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\dist\win-stage-{#MyAppArch}\docs\*"; DestDir: "{app}\docs"; Flags: ignoreversion recursesubdirs createallsubdirs
Source: "..\README.md"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"; Parameters: "--search"; IconFilename: "{app}\deziromenu.ico"
Name: "{autoprograms}\{#MyAppName} Launchpad"; Filename: "{app}\{#MyAppExeName}"; Parameters: "--launchpad"; IconFilename: "{app}\deziromenu.ico"
Name: "{autodesktop}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"; Parameters: "--search"; IconFilename: "{app}\deziromenu.ico"; Tasks: desktopicon

[Registry]
Root: HKCU; Subkey: "Software\Classes\Directory\shell\DeziroMenu.Search"; ValueType: string; ValueData: "Search in DeziroMenu"; Flags: uninsdeletekey; Tasks: searchhere
Root: HKCU; Subkey: "Software\Classes\Directory\shell\DeziroMenu.Search\command"; ValueType: string; ValueData: """{app}\{#MyAppExeName}"" --search --in ""%1\."""; Tasks: searchhere
Root: HKCU; Subkey: "Software\Classes\Directory\Background\shell\DeziroMenu.Search"; ValueType: string; ValueData: "Search in DeziroMenu"; Flags: uninsdeletekey; Tasks: searchhere
Root: HKCU; Subkey: "Software\Classes\Directory\Background\shell\DeziroMenu.Search\command"; ValueType: string; ValueData: """{app}\{#MyAppExeName}"" --search --in ""%V\."""; Tasks: searchhere
Root: HKCU; Subkey: "Software\DeziroMenu"; ValueType: string; ValueName: "NumericVersion"; ValueData: "{#MyNumericVersion}"; Flags: uninsdeletevalue uninsdeletekeyifempty
Root: HKCU; Subkey: "Software\DeziroMenu"; ValueType: string; ValueName: "InstallDir"; ValueData: "{app}"; Flags: uninsdeletevalue uninsdeletekeyifempty
; Single user-level autostart entry (Spec §17.2)
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "DeziroMenu"; ValueData: """{app}\{#MyAppExeName}"" --background"; Flags: uninsdeletevalue; Tasks: autostart

[Run]
Filename: "{app}\{#MyAppExeName}"; Parameters: "--search"; Description: "Launch {#MyAppName}"; Flags: nowait postinstall skipifsilent

[InstallDelete]
Type: files; Name: "{app}\deziromenu-extractor.exe"
Type: files; Name: "{app}\deziromenu-ntfs-helper.exe"

[UninstallDelete]
Type: files; Name: "{app}\deziromenud.exe.previous"
Type: files; Name: "{app}\seekfs.exe.previous"

[Code]
var
  UpgradeExisting: Boolean;

procedure CloseLauncher;
var
  AppFile, RegisteredDir: string;
  ExitCode: Integer;
begin
  AppFile := ExpandConstant('{app}\{#MyAppExeName}');
  if RegQueryStringValue(HKCU, 'Software\DeziroMenu', 'InstallDir', RegisteredDir)
    and (CompareText(RegisteredDir, ExpandConstant('{app}')) = 0) and FileExists(AppFile) then
  begin
    UpgradeExisting := True;
    Exec(AppFile, '--quit-installation "' + AppFile + '"', '', SW_HIDE, ewWaitUntilTerminated, ExitCode);
    Sleep(450);
  end;
end;

procedure ReplaceServiceImage(Name: string);
var
  FileName: string;
begin
  FileName := ExpandConstant('{app}\') + Name;
  DeleteFile(FileName + '.previous');
  if FileExists(FileName) and RenameFile(FileName, FileName + '.previous') then
    DeleteFile(FileName + '.previous');
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Existing: String;
  OldVersion, NewVersion: Int64;
begin
  Result := '';
  if RegQueryStringValue(HKCU, 'Software\DeziroMenu', 'NumericVersion', Existing)
     and StrToVersion(Existing, OldVersion) and StrToVersion('{#MyNumericVersion}', NewVersion)
     and (ComparePackedVersion(OldVersion, NewVersion) > 0) then
  begin
    Result := 'A newer version is installed. Back up data and check the schema before downgrading.';
    exit;
  end;
  CloseLauncher;
  ReplaceServiceImage('deziromenud.exe');
  ReplaceServiceImage('seekfs.exe');
  ReplaceServiceImage('deziromenu-worker.exe');
end;
procedure CurStepChanged(CurStep: TSetupStep);
var
  ExitCode: Integer;
begin
  if (CurStep = ssPostInstall) and UpgradeExisting then
  begin
    if not Exec(ExpandConstant('{app}\deziromenud.exe'), 'retire-seekfs-for-upgrade', '', SW_HIDE, ewWaitUntilTerminated, ExitCode) or (ExitCode <> 0) then
      Log('SeekFS session busy. The launcher will retry the handoff.');
    DeleteFile(ExpandConstant('{app}\deziromenud.exe.previous'));
    DeleteFile(ExpandConstant('{app}\seekfs.exe.previous'));
  end;
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  DataDir: String;
begin
  if CurUninstallStep = usUninstall then CloseLauncher;
  if CurUninstallStep = usPostUninstall then
  begin
    DataDir := ExpandConstant('{localappdata}\DeziroMenu');
    if DirExists(DataDir) then
    begin
      if MsgBox('Do you also want to remove DeziroMenu configuration, history, and local index cache under:' + #13#10 + DataDir + #13#10#13#10 + 'Your indexed documents and files will NOT be touched.', mbConfirmation, MB_YESNO or MB_DEFBUTTON2) = IDYES then
      begin
        DelTree(DataDir, True, True, True);
      end;
    end;
  end;
end;
