; AI 记忆增强伙伴 · NSIS 安装脚本
; 编译：makensis /INPUTCHARSET UTF8 packaging/installer.nsi
Unicode true
!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "FileFunc.nsh"

!define APP_NAME       "AI 记忆增强伙伴"
!define APP_EXE        "amc.exe"
; 版本号唯一来源是 amc/wails.json 的 info.productVersion。
; 构建脚本用 makensis /DAPP_VERSION=x.y.z 传入；手动编译时才用下面的占位值。
!ifndef APP_VERSION
!warning "APP_VERSION 未定义：将回落到 0.0.0。请用 makensis /DAPP_VERSION=x.y.z 编译，或直接用 build-installer.ps1。"
!define APP_VERSION    "0.0.0"
!endif
!define APP_PUBLISHER  "AI Memory Companion"
!define APP_ID         "AIMemoryCompanion"
!define APP_REG_UNINST "Software\Microsoft\Windows\CurrentVersion\Uninstall\${APP_ID}"

Name "${APP_NAME}"
OutFile "..\dist\AI-Memory-Companion-Setup-${APP_VERSION}.exe"
InstallDir "$LOCALAPPDATA\Programs\AIMemoryCompanion"
InstallDirRegKey HKCU "Software\${APP_ID}" "InstallDir"
RequestExecutionLevel user
SetCompressor /SOLID lzma
CRCCheck on

VIProductVersion "${APP_VERSION}.0"
VIAddVersionKey "ProductName"     "${APP_NAME}"
VIAddVersionKey "CompanyName"     "${APP_PUBLISHER}"
VIAddVersionKey "FileDescription" "${APP_NAME} 安装程序"
VIAddVersionKey "FileVersion"     "${APP_VERSION}"
VIAddVersionKey "ProductVersion"  "${APP_VERSION}"
VIAddVersionKey "LegalCopyright"  "Local-first memory companion"

!define MUI_ICON "..\build\windows\icon.ico"
!define MUI_UNICON "..\build\windows\icon.ico"
!define MUI_ABORTWARNING
!define MUI_FINISHPAGE_RUN "$INSTDIR\${APP_EXE}"
!define MUI_FINISHPAGE_RUN_TEXT "立即启动 ${APP_NAME}"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "SimpChinese"

; 安装/升级前关闭正在运行的实例，避免文件占用导致安装失败。
Function CheckRunningInstance
  nsExec::ExecToStack 'cmd /c tasklist /FI "IMAGENAME eq ${APP_EXE}" /NH | findstr /I "${APP_EXE}" >nul'
  Pop $0
  Pop $1
  ${If} $0 != "0"
    Goto checkDone
  ${EndIf}
  ${IfNot} ${Silent}
    MessageBox MB_YESNO|MB_ICONEXCLAMATION|MB_DEFBUTTON1 \
      "${APP_NAME} 正在运行，安装前需要先关闭它。$\n未保存的输入会丢失。$\n$\n是否立即关闭并继续安装？" \
      IDYES doKill
    SetErrorLevel 1
    Abort
  ${EndIf}
  doKill:
  nsExec::ExecToStack 'cmd /c taskkill /F /T /IM ${APP_EXE} >nul 2>&1'
  StrCpy $2 0
  waitLoop:
  Sleep 400
  nsExec::ExecToStack 'cmd /c tasklist /FI "IMAGENAME eq ${APP_EXE}" /NH | findstr /I "${APP_EXE}" >nul'
  Pop $0
  Pop $1
  ${If} $0 == "0"
    IntOp $2 $2 + 1
    ${If} $2 < 5
      Goto waitLoop
    ${EndIf}
    ${IfNot} ${Silent}
      MessageBox MB_ICONSTOP|MB_OK "无法关闭正在运行的 ${APP_NAME}。请手动退出后重新运行安装程序。"
    ${EndIf}
    SetErrorLevel 1
    Abort
  ${EndIf}
  checkDone:
FunctionEnd

Function .onInit
  Call CheckRunningInstance
FunctionEnd

Section "安装" SecInstall
  SetOutPath "$INSTDIR"

  ; 升级/重装：安装包不含 .env，本就不会覆盖；这里只清理旧版本遗留的备份文件
  Delete "$INSTDIR\.env.preinstall"

  File "..\build\bin\${APP_EXE}"
  File "..\README.md"
  File /nonfatal "..\.env.example"
  File /nonfatal "..\..\LICENSE"
  File /nonfatal "..\..\THIRD_PARTY_NOTICES.md"
  WriteUninstaller "$INSTDIR\uninstall.exe"

  ; 安装标记：卸载时据此确认 data/models 属于本程序，避免误删用户自选目录里的同名文件夹
  FileOpen $0 "$INSTDIR\.amc-install" w
  FileWrite $0 "${APP_VERSION}"
  FileClose $0

  ; 数据与模型目录只创建不覆盖，重装不影响已有记忆
  CreateDirectory "$INSTDIR\data"
  CreateDirectory "$INSTDIR\models"

  WriteRegStr HKCU "Software\${APP_ID}" "InstallDir" "$INSTDIR"
  WriteRegStr HKCU "Software\${APP_ID}" "Version" "${APP_VERSION}"

  WriteRegStr HKCU "${APP_REG_UNINST}" "DisplayName"     "${APP_NAME}"
  WriteRegStr HKCU "${APP_REG_UNINST}" "DisplayVersion"  "${APP_VERSION}"
  WriteRegStr HKCU "${APP_REG_UNINST}" "Publisher"       "${APP_PUBLISHER}"
  WriteRegStr HKCU "${APP_REG_UNINST}" "DisplayIcon"     "$INSTDIR\${APP_EXE}"
  WriteRegStr HKCU "${APP_REG_UNINST}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${APP_REG_UNINST}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegStr HKCU "${APP_REG_UNINST}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
  WriteRegDWORD HKCU "${APP_REG_UNINST}" "NoModify" 1
  WriteRegDWORD HKCU "${APP_REG_UNINST}" "NoRepair" 1
  WriteRegDWORD HKCU "${APP_REG_UNINST}" "EstimatedSize" 113000

  CreateShortcut "$DESKTOP\${APP_NAME}.lnk" "$INSTDIR\${APP_EXE}" "" "$INSTDIR\${APP_EXE}" 0
  CreateDirectory "$SMPROGRAMS\${APP_NAME}"
  CreateShortcut "$SMPROGRAMS\${APP_NAME}\${APP_NAME}.lnk" "$INSTDIR\${APP_EXE}" "" "$INSTDIR\${APP_EXE}" 0
  CreateShortcut "$SMPROGRAMS\${APP_NAME}\卸载 ${APP_NAME}.lnk" "$INSTDIR\uninstall.exe"
SectionEnd

Section "Uninstall"
  ExecWait 'taskkill /F /T /IM ${APP_EXE}'
  Sleep 600

  ; 防止用户把安装目录选到共用目录后，误删他人的同名 data/models。
  ${IfNot} ${FileExists} "$INSTDIR\uninstall.exe"
    ${IfNot} ${Silent}
      MessageBox MB_ICONSTOP "未在 $INSTDIR 找到本程序的卸载器，已停止卸载以避免误删。"
    ${EndIf}
    SetErrorLevel 1
    Abort
  ${EndIf}

  Delete "$INSTDIR\${APP_EXE}"
  Delete "$INSTDIR\README.md"
  Delete "$INSTDIR\.env.example"
  Delete "$INSTDIR\LICENSE"
  Delete "$INSTDIR\THIRD_PARTY_NOTICES.md"
  Delete "$INSTDIR\uninstall.exe"

  ; 开机自启项指向即将删除的 exe，必须清掉
  DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "${APP_ID}"

  ; 默认保留配置与数据；仅在 /PURGEDATA 或用户明确选择时删除
  StrCpy $R3 "keep"
  ${GetParameters} $R0
  ClearErrors
  ${GetOptions} $R0 "/PURGEDATA" $R1
  ${IfNot} ${Errors}
    StrCpy $R3 "purge"
  ${Else}
    IfSilent keepData
    MessageBox MB_YESNO|MB_ICONQUESTION|MB_DEFBUTTON2 \
      "是否删除本地数据与 API Key 配置？$\n$\n选择“否”（默认）会保留：$\n  $INSTDIR\data$\n  $INSTDIR\models$\n  $INSTDIR\.env" \
      IDNO keepData
    StrCpy $R3 "purge"
  ${EndIf}

  ${If} $R3 == "purge"
    ${If} ${FileExists} "$INSTDIR\.amc-install"
    ${OrIf} ${FileExists} "$INSTDIR\data\memory.db"
      RMDir /r "$INSTDIR\data"
      RMDir /r "$INSTDIR\models"
      Delete "$INSTDIR\.env"
      Delete "$INSTDIR\.env.preinstall"
      RMDir /r "$LOCALAPPDATA\AI-Memory-Companion"
      RMDir /r "$APPDATA\AI-Memory-Companion"
      DeleteRegKey HKCU "Software\${APP_ID}"
    ${EndIf}
  ${EndIf}

  keepData:
  ; 部署的 OCR 引擎只属于本程序，始终随安装目录删除
  RMDir /r "$INSTDIR\third_party"
  Delete "$INSTDIR\.amc-install"
  Delete "$INSTDIR\.env.preinstall"

  Delete "$DESKTOP\${APP_NAME}.lnk"
  Delete "$SMPROGRAMS\${APP_NAME}\${APP_NAME}.lnk"
  Delete "$SMPROGRAMS\${APP_NAME}\卸载 ${APP_NAME}.lnk"
  RMDir "$SMPROGRAMS\${APP_NAME}"
  RMDir "$INSTDIR"

  DeleteRegKey HKCU "${APP_REG_UNINST}"
  ; 保留 Software\${APP_ID} 里的 InstallDir，重装时仍指向原目录
SectionEnd
