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

Section "安装" SecInstall
  SetOutPath "$INSTDIR"

  ; 升级/重装：安装包不含 .env，本就不会覆盖；这里只清理旧版本遗留的备份文件
  Delete "$INSTDIR\.env.preinstall"

  File "..\build\bin\${APP_EXE}"
  File "..\README.md"
  File /nonfatal "..\.env.example"
  WriteUninstaller "$INSTDIR\uninstall.exe"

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
  ExecWait 'taskkill /F /IM ${APP_EXE}'

  Delete "$INSTDIR\${APP_EXE}"
  Delete "$INSTDIR\README.md"
  Delete "$INSTDIR\.env.example"
  Delete "$INSTDIR\uninstall.exe"

  ; 默认保留配置与数据；仅在 /PURGEDATA 或用户明确选择时删除
  ${GetParameters} $R0
  ClearErrors
  ${GetOptions} $R0 "/PURGEDATA" $R1
  ${If} ${Errors}
    IfSilent keepData
    MessageBox MB_YESNO|MB_ICONQUESTION|MB_DEFBUTTON2 \
      "是否删除本地数据与 API Key 配置？$\n$\n选择“否”（默认）会保留：$\n  $INSTDIR\data$\n  $INSTDIR\models$\n  $INSTDIR\.env" \
      IDNO keepData
  ${EndIf}
  RMDir /r "$INSTDIR\data"
  RMDir /r "$INSTDIR\models"
  Delete "$INSTDIR\.env"
  Delete "$INSTDIR\.env.preinstall"

  keepData:
  Delete "$DESKTOP\${APP_NAME}.lnk"
  Delete "$SMPROGRAMS\${APP_NAME}\${APP_NAME}.lnk"
  Delete "$SMPROGRAMS\${APP_NAME}\卸载 ${APP_NAME}.lnk"
  RMDir "$SMPROGRAMS\${APP_NAME}"
  RMDir "$INSTDIR"

  DeleteRegKey HKCU "${APP_REG_UNINST}"
  ; 保留 Software\${APP_ID} 里的 InstallDir，重装时仍指向原目录
SectionEnd
