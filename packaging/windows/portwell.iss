; Portwell Windows installer (Inno Setup 6).
; Build: iscc /DAppVersion=1.2.3 /DSourceDir=..\..\dist\windows_amd64 packaging\windows\portwell.iss

#ifndef AppVersion
  #define AppVersion "0.0.0-dev"
#endif
#ifndef SourceDir
  #define SourceDir "..\..\dist\portwell_windows_amd64_v1"
#endif
#ifndef OutputDir
  #define OutputDir "..\..\dist"
#endif

[Setup]
AppId={{7B1E4C1A-3F7D-4C55-9C1E-5A0F2E7C9B42}
AppName=Portwell
AppVersion={#AppVersion}
AppVerName=Portwell {#AppVersion}
AppPublisher=Portwell contributors
AppPublisherURL=https://github.com/rhisijmuiden/portwell
AppSupportURL=https://github.com/rhisijmuiden/portwell/issues
DefaultDirName={autopf}\Portwell
DisableDirPage=auto
DisableProgramGroupPage=yes
LicenseFile=..\..\LICENSE
OutputDir={#OutputDir}
OutputBaseFilename=portwell_{#AppVersion}_windows_amd64_setup
SetupIconFile=..\..\brand\logo\portwell.ico
UninstallDisplayIcon={app}\portwell.exe
WizardStyle=modern
Compression=lzma2/ultra64
SolidCompression=yes
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
PrivilegesRequired=admin
MinVersion=10.0.17763
CloseApplications=no

[Languages]
Name: "en"; MessagesFile: "compiler:Default.isl"
Name: "nl"; MessagesFile: "compiler:Languages\Dutch.isl"

[CustomMessages]
en.FirewallTask=Allow Portwell through Windows Firewall (web 8080, FTP 21, FTPS 990, SFTP 2222, passive 50000-50100)
nl.FirewallTask=Portwell toestaan in Windows Firewall (web 8080, FTP 21, FTPS 990, SFTP 2222, passief 50000-50100)
en.OpenUI=Open Portwell in the browser
nl.OpenUI=Portwell openen in de browser
en.TokenTitle=Your Portwell admin token:
nl.TokenTitle=Je Portwell-beheerderstoken:
en.TokenHint=Sign in to the web interface with this token. It is also saved in %1.
nl.TokenHint=Meld je met dit token aan in de webinterface. Het staat ook in %1.

[Tasks]
Name: "firewall"; Description: "{cm:FirewallTask}"

[Dirs]
Name: "{commonappdata}\Portwell"
Name: "{commonappdata}\Portwell\data"

[Files]
Source: "{#SourceDir}\portwell.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\LICENSE"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\brand\logo\portwell.ico"; DestDir: "{app}"; Flags: ignoreversion
Source: "portwell.yaml"; DestDir: "{commonappdata}\Portwell"; Flags: onlyifdoesntexist uninsneveruninstall

[Icons]
Name: "{autoprograms}\Portwell"; Filename: "http://localhost:8080/"; IconFilename: "{app}\portwell.ico"

[Run]
; Only Administrators and SYSTEM may read the config, database and token.
Filename: "{sys}\icacls.exe"; Parameters: """{commonappdata}\Portwell"" /inheritance:r /grant:r *S-1-5-32-544:(OI)(CI)F *S-1-5-18:(OI)(CI)F"; Flags: runhidden waituntilterminated
Filename: "{app}\portwell.exe"; Parameters: "service install --config ""{commonappdata}\Portwell\portwell.yaml"""; Flags: runhidden waituntilterminated; Check: not ServiceExists
Filename: "{app}\portwell.exe"; Parameters: "service start --config ""{commonappdata}\Portwell\portwell.yaml"""; Flags: runhidden waituntilterminated
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall add rule name=""Portwell Web UI"" dir=in action=allow protocol=TCP localport=8080"; Flags: runhidden waituntilterminated; Tasks: firewall
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall add rule name=""Portwell File Transfer"" dir=in action=allow protocol=TCP localport=21,990,2222,50000-50100"; Flags: runhidden waituntilterminated; Tasks: firewall
Filename: "http://localhost:8080/"; Description: "{cm:OpenUI}"; Flags: postinstall shellexec nowait skipifsilent

[UninstallRun]
Filename: "{app}\portwell.exe"; Parameters: "service stop"; Flags: runhidden waituntilterminated; RunOnceId: "StopSvc"
Filename: "{app}\portwell.exe"; Parameters: "service uninstall"; Flags: runhidden waituntilterminated; RunOnceId: "DelSvc"
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall delete rule name=""Portwell Web UI"""; Flags: runhidden waituntilterminated; RunOnceId: "DelFw"
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall delete rule name=""Portwell File Transfer"""; Flags: runhidden waituntilterminated; RunOnceId: "DelFwFiles"

[Code]
function ServiceExists(): Boolean;
var
  ResultCode: Integer;
begin
  Exec(ExpandConstant('{sys}\sc.exe'), 'query portwell', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
  Result := (ResultCode = 0);
end;

procedure StopServiceBeforeUpgrade();
var
  ResultCode: Integer;
begin
  if ServiceExists() then
  begin
    Exec(ExpandConstant('{sys}\sc.exe'), 'stop portwell', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
    Sleep(3000);
  end;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  StopServiceBeforeUpgrade();
  Result := '';
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  TokenFile: String;
  Token: AnsiString;
  I: Integer;
begin
  if (CurStep = ssPostInstall) and not WizardSilent() then
  begin
    TokenFile := ExpandConstant('{commonappdata}\Portwell\data\initial-admin-token.txt');
    for I := 1 to 30 do
    begin
      if FileExists(TokenFile) then Break;
      Sleep(500);
    end;
    if LoadStringFromFile(TokenFile, Token) then
      MsgBox(CustomMessage('TokenTitle') + #13#10#13#10 + Trim(String(Token)) + #13#10#13#10 +
        FmtMessage(CustomMessage('TokenHint'), [TokenFile]), mbInformation, MB_OK);
  end;
end;
