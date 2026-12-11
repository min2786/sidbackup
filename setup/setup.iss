; SID Backup 설치 프로그램 (Inno Setup 6). 관리자 권한 없이 사용자 폴더에 설치한다.
[Setup]
AppId={{7C0B7C1E-5D0B-4B52-9E0B-51DBAC1CB020}
AppName=SID Backup
AppVersion={#SidVer}
AppVerName=SID Backup {#SidVer}
AppPublisher=SID
DefaultDirName={localappdata}\Programs\SID Backup
DisableProgramGroupPage=yes
DisableDirPage=yes
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0
CloseApplications=no
WizardStyle=modern
SetupIconFile=..\ui\a\sid.ico
UninstallDisplayIcon={app}\sid.ico
UninstallDisplayName=SID Backup
VersionInfoVersion={#SidVer}
Compression=lzma2
SolidCompression=yes
OutputDir=..\dist-setup
OutputBaseFilename=SID-Backup-Setup-{#SidVer}

[Languages]
Name: "ko"; MessagesFile: "compiler:Languages\Korean.isl"

[Tasks]
Name: "desktop"; Description: "바탕화면에 바로가기 만들기"

[Files]
Source: "..\dist\SID Backup\*"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\ui\a\sid.ico"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{userprograms}\SID Backup"; Filename: "{app}\SID Backup.exe"; IconFilename: "{app}\sid.ico"
Name: "{userdesktop}\SID Backup"; Filename: "{app}\SID Backup.exe"; IconFilename: "{app}\sid.ico"; Tasks: desktop

[Registry]
; 전에 '윈도우를 켤 때 함께 실행'을 켜 두었다면 새 위치로 맞춘다
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "SID Backup"; ValueData: """{app}\SID Backup.exe"" --tray"; Check: HadBoot

[Run]
Filename: "{app}\SID Backup.exe"; Description: "SID Backup 실행"; Flags: nowait postinstall skipifsilent

; 설치 폴더의 프로그램만 지운다. 백업 기록(AppData\SIDBackup)과 백업 파일은 건드리지 않는다.
[UninstallDelete]
Type: files; Name: "{app}\SID Backup.exe.old"
Type: files; Name: "{app}\SID Backup.exe.new"
Type: files; Name: "{app}\SIDBackupUI.exe"
Type: files; Name: "{app}\SIDBackupUI.exe.new"

[Code]
const RunKey = 'Software\Microsoft\Windows\CurrentVersion\Run';

function HadBoot: Boolean;
begin
  Result := RegValueExists(HKCU, RunKey, 'SID Backup');
end;

function Running: Boolean;
var R: Integer;
begin
  Result := Exec(ExpandConstant('{cmd}'), '/c tasklist /fi "imagename eq SID Backup.exe" | find /i "SID Backup.exe"', '', SW_HIDE, ewWaitUntilTerminated, R) and (R = 0);
end;

// 켜져 있으면 물어보고 끈다. 이 프로그램이 연 Max, AE가 함께 꺼지지 않도록 하위 프로그램(/t)은 끄지 않는다.
function CloseApp: Boolean;
var R: Integer;
begin
  Result := True;
  if not Running then exit;
  if SuppressibleMsgBox('SID Backup이 켜져 있습니다. 끄고 계속할까요?' + #13#10#13#10 + '백업이나 복원 중이라면 중단됩니다. 작업이 끝난 뒤에 하는 것이 좋습니다.', mbConfirmation, MB_YESNO, IDYES) = IDYES then
  begin
    Exec(ExpandConstant('{sys}\taskkill.exe'), '/f /im "SID Backup.exe"', '', SW_HIDE, ewWaitUntilTerminated, R);
    Exec(ExpandConstant('{sys}\taskkill.exe'), '/f /im "SIDBackupUI.exe"', '', SW_HIDE, ewWaitUntilTerminated, R);
    Sleep(2500);
    Result := not Running;
  end
  else
    Result := False;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  Result := '';
  if not CloseApp then
    Result := 'SID Backup을 끈 뒤 다시 설치해 주세요. 트레이 아이콘을 오른쪽 클릭하고 끝내기를 누르면 됩니다.';
end;

function InitializeUninstall: Boolean;
begin
  Result := CloseApp;
end;

procedure CurUninstallStepChanged(S: TUninstallStep);
begin
  if S = usPostUninstall then
    RegDeleteValue(HKCU, RunKey, 'SID Backup');
end;
