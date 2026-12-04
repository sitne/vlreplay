; Inno Setup 6 installer script for vlreplay (Windows x64)
;
; The default install is per-user ({autopf} = %LOCALAPPDATA%\Programs) and needs
; no UAC elevation; PrivilegesRequiredOverridesAllowed=dialog also allows an
; all-users install, in which case {autopf} becomes %ProgramFiles% and the .vrf
; association is written under HKLM, matching the install mode (the old script
; mixed an admin install directory with HKA/HKLM registry writes).
;
; The version fallback below is for manual ISCC runs only: release builds pass
; /DAppVersion from the committed VERSION file, and main_test.go fails if this
; fallback drifts from VERSION.
#ifndef AppVersion
  #define AppVersion "0.6.2"
#endif
#ifndef StageDir
  #define StageDir "..\dist-release\stage"
#endif
#ifndef OutputDir
  #define OutputDir "..\dist-release"
#endif

[Setup]
AppId={{7B6F5C4E-8F2D-4C5A-9D8A-4A5E6C9E2B10}
AppName=vlreplay
AppVersion={#AppVersion}
AppPublisher=sitne
AppPublisherURL=https://github.com/sitne/vlreplay
AppSupportURL=https://github.com/sitne/vlreplay/issues
DefaultDirName={autopf}\vlreplay
DefaultGroupName=vlreplay
PrivilegesRequired=lowest
PrivilegesRequiredOverridesAllowed=dialog
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
DisableProgramGroupPage=yes
OutputDir={#OutputDir}
OutputBaseFilename=vlreplay-setup-{#AppVersion}-amd64
Compression=lzma2/ultra64
SolidCompression=yes
WizardStyle=modern
; CloseApplications is the safety net behind the in-app updater's own exit: the
; app quits as soon as this setup is running (internal/nativeui/updater.go), so
; Restart Manager normally has nothing to close, but a slow shutdown or a second
; running copy is still handled here instead of blocking the install. The
; default CloseApplicationsFilter (*.exe,*.dll,*.chm) is deliberately kept: it
; also covers the bundled vrfkit.exe a .vrf import may still be running, which a
; narrowed filter would silently skip.
; RestartApplications stays off because the app quit itself instead of being
; closed by Restart Manager, so Inno has nothing to restart: the [Run] entry
; below is what starts vlreplay again after the install.
ChangesAssociations=yes
CloseApplications=yes
RestartApplications=no
UninstallDisplayName=vlreplay {#AppVersion}
UninstallDisplayIcon={app}\vlreplay.exe
VersionInfoProductName=vlreplay
VersionInfoDescription=vlreplay Setup
VersionInfoCompany=sitne
; VersionInfoVersion is deliberately not set: Inno derives it from AppVersion
; when that is a valid numeric version, and rolling builds use a
; "0.0.0-<sha>" version that must not reach the VS_VERSIONINFO writer.

[Languages]
Name: "japanese"; MessagesFile: "compiler:Languages\Japanese.isl"
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked
Name: "vrfassoc"; Description: ".vrf ファイルを vlreplay に関連付ける"; GroupDescription: "ファイル関連付け"

[Files]
Source: "{#StageDir}\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs

[Icons]
Name: "{autoprograms}\vlreplay"; Filename: "{app}\vlreplay.exe"
Name: "{autodesktop}\vlreplay"; Filename: "{app}\vlreplay.exe"; Tasks: desktopicon

; The .vrf default value itself is managed in [Code] so a previous association
; can be backed up and restored on uninstall; only the handler's own key is
; registered here. HKA resolves to HKCU for a per-user install and to HKLM for
; an all-users install, matching {autopf}.
[Registry]
Root: HKA; Subkey: "Software\Classes\vlreplay.VRFFile"; ValueType: string; ValueName: ""; ValueData: "VALORANT Replay File (.vrf)"; Flags: uninsdeletekey
Root: HKA; Subkey: "Software\Classes\vlreplay.VRFFile\DefaultIcon"; ValueType: string; ValueName: ""; ValueData: "{app}\vlreplay.exe,0"
Root: HKA; Subkey: "Software\Classes\vlreplay.VRFFile\shell\open\command"; ValueType: string; ValueName: ""; ValueData: """{app}\vlreplay.exe"" ""%1"""

; Launch the freshly installed app once the files are in place. The in-app
; updater has already exited by then (it ends itself as soon as this setup
; starts), and RestartApplications is off, so this entry is the only thing that
; reopens vlreplay after an update. nowait keeps Setup from waiting on the app,
; postinstall makes it the Finished page's checkbox, and skipifsilent leaves a
; silent install alone.
[Run]
Filename: "{app}\vlreplay.exe"; Description: "{cm:LaunchProgram,vlreplay}"; Flags: nowait postinstall skipifsilent
Filename: "{app}\vlreplay.exe"; Flags: nowait runasoriginaluser; Check: ShouldRelaunchAfterSilentUpdate

[Code]
const
  VrfProgID = 'vlreplay.VRFFile';
  VrfClassesKey = 'Software\Classes\.vrf';
  VrfBackupKey = 'Software\vlreplay\vrf-association-backup';

function VrfRead(RootIsHKLM: Boolean; var Value: String): Boolean;
begin
  if RootIsHKLM then
    Result := RegQueryStringValue(HKLM, VrfClassesKey, '', Value)
  else
    Result := RegQueryStringValue(HKCU, VrfClassesKey, '', Value);
end;

procedure VrfWrite(RootIsHKLM: Boolean; const Value: String);
begin
  if RootIsHKLM then
    RegWriteStringValue(HKLM, VrfClassesKey, '', Value)
  else
    RegWriteStringValue(HKCU, VrfClassesKey, '', Value);
end;

procedure VrfDelete(RootIsHKLM: Boolean);
begin
  if RootIsHKLM then
    RegDeleteValue(HKLM, VrfClassesKey, '')
  else
    RegDeleteValue(HKCU, VrfClassesKey, '');
end;

{ Remember the association that was there before vlreplay first installed, once.
  On an upgrade the existing backup is kept so the original handler survives
  both the upgrade and a later uninstall. }
procedure VrfBackupPreviousAssociation;
var
  Previous: String;
  HadPrevious: Cardinal;
begin
  HadPrevious := 0;
  if RegQueryDWordValue(HKCU, VrfBackupKey, 'had-previous', HadPrevious) then
    Exit;
  Previous := '';
  if VrfRead(IsAdminInstallMode(), Previous) then begin
    RegWriteDWordValue(HKCU, VrfBackupKey, 'had-previous', 1);
    RegWriteStringValue(HKCU, VrfBackupKey, 'previous', Previous);
  end else
    RegWriteDWordValue(HKCU, VrfBackupKey, 'had-previous', 0);
  if IsAdminInstallMode() then
    RegWriteDWordValue(HKCU, VrfBackupKey, 'admin-mode', 1)
  else
    RegWriteDWordValue(HKCU, VrfBackupKey, 'admin-mode', 0);
end;

procedure VrfApply;
begin
  if not WizardIsTaskSelected('vrfassoc') then
    Exit;
  VrfBackupPreviousAssociation;
  VrfWrite(IsAdminInstallMode(), VrfProgID);
end;

procedure VrfCleanupBackup;
begin
  RegDeleteValue(HKCU, VrfBackupKey, 'had-previous');
  RegDeleteValue(HKCU, VrfBackupKey, 'previous');
  RegDeleteValue(HKCU, VrfBackupKey, 'admin-mode');
  RegDeleteKeyIfEmpty(HKCU, VrfBackupKey);
  RegDeleteKeyIfEmpty(HKCU, 'Software\vlreplay');
end;

{ On uninstall, only touch the .vrf handler when it is still ours; a handler the
  user picked later is left alone. When vlreplay replaced a previous handler,
  that handler is restored. }
procedure VrfRestore;
var
  HadPrevious: Cardinal;
  AdminMode: Cardinal;
  RootIsHKLM: Boolean;
  Current, Previous: String;
begin
  HadPrevious := 0;
  AdminMode := 0;
  Current := '';
  Previous := '';
  if not RegQueryDWordValue(HKCU, VrfBackupKey, 'had-previous', HadPrevious) then
    Exit;
  RootIsHKLM := RegQueryDWordValue(HKCU, VrfBackupKey, 'admin-mode', AdminMode) and (AdminMode <> 0);
  if VrfRead(RootIsHKLM, Current) then begin
    if Current <> VrfProgID then begin
      VrfCleanupBackup;
      Exit;
    end;
    VrfDelete(RootIsHKLM);
  end;
  if (HadPrevious <> 0) and RegQueryStringValue(HKCU, VrfBackupKey, 'previous', Previous) then
    if (Previous <> '') and (Previous <> VrfProgID) then
      VrfWrite(RootIsHKLM, Previous);
  VrfCleanupBackup;
end;

function ShouldRelaunchAfterSilentUpdate: Boolean;
begin
  Result := WizardSilent and (ExpandConstant('{param:RELAUNCH|0}') = '1');
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  if CurStep = ssPostInstall then
    VrfApply;
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if CurUninstallStep = usUninstall then
    VrfRestore;
end;
