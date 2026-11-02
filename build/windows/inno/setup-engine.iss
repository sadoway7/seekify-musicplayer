; Seekify silent install engine — embedded inside the Wails setup shell
; (installer-ui/). Never run directly: the shell passes /DIR and
; /MERGETASKS. Mirrors the payload the NSIS installer ships (seekify.exe,
; ffmpeg, yt-dlp, embedded Python, rip scripts, third-party licenses).

#define AppName "Seekify"
#define AppVersion "1.1.7"
#define AppExeName "seekify.exe"

[Setup]
AppId={{C0FFEE11-5EE1-4B7A-9C6A-66A5EE1B0001}
; Stable forever — changing it orphans upgrades/uninstall entries.
AppName={#AppName}
AppVersion={#AppVersion}
AppVerName={#AppName} {#AppVersion}
AppPublisher=Seekify
DefaultDirName={localappdata}\Programs\Seekify
; Per-user install, no elevation (matches the old NSIS INSTALL_SCOPE=user).
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
; Fully silent — the shell UI replaces every wizard page.
DisableStartupPrompt=yes
DisableWelcomePage=yes
DisableDirPage=yes
DisableProgramGroupPage=yes
DisableReadyPage=yes
DisableFinishedPage=yes
CloseApplications=no
Uninstallable=yes
OutputDir=dist
OutputBaseFilename=Seekify-Engine
VersionInfoVersion={#AppVersion}
VersionInfoProductVersion={#AppVersion}

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "Create a &desktop shortcut"; GroupDescription: "Additional icons:"

[Files]
Source: "..\..\..\bin\seekify.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\tools\ffmpeg.exe"; DestDir: "{app}\tools"; Flags: ignoreversion
Source: "..\tools\ffprobe.exe"; DestDir: "{app}\tools"; Flags: ignoreversion
Source: "..\tools\yt-dlp.exe"; DestDir: "{app}\tools"; Flags: ignoreversion
Source: "..\tools\python\*"; DestDir: "{app}\tools\python"; Flags: ignoreversion recursesubdirs createallsubdirs
Source: "..\..\..\scripts\soulseek_dl.py"; DestDir: "{app}\scripts"; Flags: ignoreversion
Source: "..\..\..\scripts\enrich.py"; DestDir: "{app}\scripts"; Flags: ignoreversion
Source: "..\nsis\THIRD-PARTY.txt"; DestDir: "{app}"; Flags: ignoreversion

[Registry]
; Legacy NSIS-era uninstall entries: the previous installer wrote these and
; they lingered after switching to the Inno engine, so Windows listed two
; Seekify entries. deletekey removes the key; a missing key is harmless.
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Uninstall\SeekifySeekify"; ValueType: none; Flags: deletekey
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Uninstall\Seekify"; ValueType: none; Flags: deletekey

[Icons]
Name: "{group}\Seekify"; Filename: "{app}\{#AppExeName}"
Name: "{group}\Uninstall Seekify"; Filename: "{uninstallexe}"
Name: "{autodesktop}\Seekify"; Filename: "{app}\{#AppExeName}"; Tasks: desktopicon

[Code]
// Kill a running Seekify before overwriting its exe (a plain close just
// hides the window). Exit code 128 = not running; ignore either way.
procedure CurStepChanged(CurStep: TSetupStep);
var
  ResultCode: Integer;
begin
  if CurStep = ssInstall then
  begin
    Exec(ExpandConstant('{cmd}'), '/C taskkill /IM seekify.exe /F', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
    Sleep(500);
  end;
end;

// Stop a running Seekify when uninstalling, or its exe/tools stay locked and
// the uninstall leaves files behind. Same quiet taskkill as install.
// Uninstalling also clears the app's history (%APPDATA%\Seekify: DB, .env,
// caches) and the WebView2 profiles, so a reinstall starts fresh. The music
// folder itself is NEVER touched: it lives outside {app} and {userappdata}.
procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  ResultCode: Integer;
begin
  if CurUninstallStep = usUninstall then
  begin
    Exec(ExpandConstant('{cmd}'), '/C taskkill /IM seekify.exe /F', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
    Sleep(500);
    DelTree(ExpandConstant('{userappdata}\Seekify'), True, True, True);
    DelTree(ExpandConstant('{userappdata}\seekify.exe'), True, True, True);
    DelTree(ExpandConstant('{userappdata}\seekify-dbg.exe'), True, True, True);
  end;
end;
