; LaSync for Windows installer (Inno Setup 6). Built by: build.ps1 -Release
; Per-user install, no Administrator rights: the same folder as build.ps1 -Install, so an existing
; firewall permission keeps working after an upgrade.

#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif
#ifndef SourceDir
  #define SourceDir "..\..\bin\LaSync-win"
#endif

[Setup]
AppId={{6F0C7A52-3B8E-4C1D-9A57-1E2B4C8D9F10}
AppName=LaSync
AppVersion={#AppVersion}
AppPublisher=LaSync
VersionInfoVersion={#AppVersion}
DefaultDirName={localappdata}\Programs\LaSync
DisableDirPage=yes
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
OutputDir=..\..\bin\release
OutputBaseFilename=LaSync-{#AppVersion}-windows-setup
SetupIconFile=..\..\assets\lasync.ico
UninstallDisplayIcon={app}\LaSync.exe
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
CloseApplications=force

[Files]
Source: "{#SourceDir}\LaSync.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourceDir}\lansync.exe"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{userprograms}\LaSync"; Filename: "{app}\LaSync.exe"
Name: "{userdesktop}\LaSync"; Filename: "{app}\LaSync.exe"; Tasks: desktopicon

[Tasks]
Name: "desktopicon"; Description: "Create a desktop shortcut"; Flags: unchecked
Name: "firewall"; Description: "Allow LaSync through Windows Firewall (local network only; asks for Administrator)"

[Run]
; In-app updates run this installer silently: the firewall permission for this folder already
; exists, so no UAC prompt then, and LaSync is started again afterwards.
Filename: "{app}\lansync.exe"; Parameters: "allow-firewall"; Flags: runhidden waituntilterminated; Tasks: firewall; Check: not WizardSilent; StatusMsg: "Allowing LaSync in Windows Firewall…"
Filename: "{app}\LaSync.exe"; Description: "Start LaSync"; Flags: nowait postinstall skipifsilent
Filename: "{app}\LaSync.exe"; Flags: nowait; Check: WizardSilent

[UninstallRun]
Filename: "{cmd}"; Parameters: "/C taskkill /F /IM LaSync.exe & taskkill /F /IM lansync.exe"; Flags: runhidden; RunOnceId: "StopLaSync"

[Registry]
; "Start at login" is set by the app; remove it with the app.
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: none; ValueName: "LaSync"; Flags: uninsdeletevalue dontcreatekey

[UninstallDelete]
Type: dirifempty; Name: "{app}"
