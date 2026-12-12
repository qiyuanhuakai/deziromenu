; Inno Setup script for DeziroMenu Windows User Installer (no elevation required).
; Spec §14.3 / §17.2: User-level install, matching binaries, single optional login autostart,
; preserves %LOCALAPPDATA%\DeziroMenu on uninstall by default and never touches indexed user files.

#ifndef MyAppVersion
  #define MyAppVersion "0.1.3"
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
AppPublisher={#MyAppPublisher}
DefaultDirName={localappdata}\Programs\{#MyAppName}
DefaultGroupName={#MyAppName}
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir=..\..\dist
OutputBaseFilename=deziromenu-{#MyAppVersion}-windows-{#MyAppArch}-setup
SetupIconFile=..\icons\deziromenu.ico
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
DisableProgramGroupPage=yes
UninstallDisplayIcon={app}\deziromenu.ico
CloseApplications=yes

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "Create a desktop shortcut"; GroupDescription: "Additional shortcuts:"; Flags: unchecked
Name: "autostart"; Description: "Start DeziroMenu at sign-in (single user-level entry)"; GroupDescription: "Startup:"; Flags: unchecked

[Files]
Source: "..\..\dist\win-stage-{#MyAppArch}\deziromenu.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\dist\win-stage-{#MyAppArch}\deziromenud.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\dist\win-stage-{#MyAppArch}\deziromenuctl.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\dist\win-stage-{#MyAppArch}\deziromenu-extractor.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\dist\win-stage-{#MyAppArch}\deziromenu-ntfs-helper.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\icons\deziromenu.ico"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\README.md"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"; Parameters: "--search"; IconFilename: "{app}\deziromenu.ico"
Name: "{autoprograms}\{#MyAppName} Launchpad"; Filename: "{app}\{#MyAppExeName}"; Parameters: "--launchpad"; IconFilename: "{app}\deziromenu.ico"
Name: "{autodesktop}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"; Parameters: "--search"; IconFilename: "{app}\deziromenu.ico"; Tasks: desktopicon

[Registry]
; Single user-level autostart entry (Spec §17.2)
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "DeziroMenu"; ValueData: """{app}\{#MyAppExeName}"""; Flags: uninsdeletevalue; Tasks: autostart

[Run]
Filename: "{app}\{#MyAppExeName}"; Parameters: "--show"; Description: "Launch {#MyAppName}"; Flags: nowait postinstall skipifsilent

[Code]
procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  DataDir: String;
begin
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
