Unicode true

####
## Please note: Template replacements don't work in this file. They are provided with default defines like
## mentioned underneath.
## If the keyword is not defined, "wails_tools.nsh" will populate them.
## If they are defined here, "wails_tools.nsh" will not touch them. This allows you to use this project.nsi manually
## from outside of Wails for debugging and development of the installer.
## 
## For development first make a wails nsis build to populate the "wails_tools.nsh":
## > wails build --target windows/amd64 --nsis
## Then you can call makensis on this file with specifying the path to your binary:
## For a AMD64 only installer:
## > makensis -DARG_WAILS_AMD64_BINARY=..\..\bin\app.exe
## For a ARM64 only installer:
## > makensis -DARG_WAILS_ARM64_BINARY=..\..\bin\app.exe
## For a installer with both architectures:
## > makensis -DARG_WAILS_AMD64_BINARY=..\..\bin\app-amd64.exe -DARG_WAILS_ARM64_BINARY=..\..\bin\app-arm64.exe
####
## The following information is taken from the wails_tools.nsh file, but they can be overwritten here.
####
## !define INFO_PROJECTNAME    "my-project" # Default "seekify-tmp"
## !define INFO_COMPANYNAME    "My Company" # Default "My Company"
## !define INFO_PRODUCTNAME    "My Product Name" # Default "My Product"
## !define INFO_PRODUCTVERSION "1.0.0"     # Default "0.1.0"
## !define INFO_COPYRIGHT      "(c) Now, My Company" # Default "© 2026, My Company"
###
## !define PRODUCT_EXECUTABLE  "Application.exe"      # Default "${INFO_PROJECTNAME}.exe"
## !define UNINST_KEY_NAME     "UninstKeyInRegistry"  # Default "${INFO_COMPANYNAME}${INFO_PRODUCTNAME}"
####
## !define REQUEST_EXECUTION_LEVEL "admin"            # Default "admin"  see also https://nsis.sourceforge.io/Docs/Chapter4.html
## !define WAILS_INSTALL_SCOPE     "user"             # Default "machine" - set to "user" for per-user install ($LOCALAPPDATA) without UAC prompt
####
## Include the wails tools
####
!include "wails_tools.nsh"

# The version information for this two must consist of 4 parts
VIProductVersion "${INFO_PRODUCTVERSION}.0"
VIFileVersion    "${INFO_PRODUCTVERSION}.0"

VIAddVersionKey "CompanyName"     "${INFO_COMPANYNAME}"
VIAddVersionKey "FileDescription" "${INFO_PRODUCTNAME} Installer"
VIAddVersionKey "ProductVersion"  "${INFO_PRODUCTVERSION}"
VIAddVersionKey "FileVersion"     "${INFO_PRODUCTVERSION}"
VIAddVersionKey "LegalCopyright"  "${INFO_COPYRIGHT}"
VIAddVersionKey "ProductName"     "${INFO_PRODUCTNAME}"

# Enable HiDPI support. https://nsis.sourceforge.io/Reference/ManifestDPIAware
ManifestDPIAware true
# Solid LZMA: ~30% smaller installer than the zlib default; the only cost
# is a slightly slower install.
SetCompressor /SOLID lzma

!include "MUI.nsh"
!include "nsDialogs.nsh"
!include "LogicLib.nsh"

Var MusicFolder
Var MusicFolderTxt

!define MUI_ICON "..\icon.ico"
!define MUI_UNICON "..\icon.ico"
# !define MUI_WELCOMEFINISHPAGE_BITMAP "resources\leftimage.bmp" #Include this to add a bitmap on the left side of the Welcome Page. Must be a size of 164x314
!define MUI_FINISHPAGE_NOAUTOCLOSE # Wait on the INSTFILES page so the user can take a look into the details of the installation steps
!define MUI_ABORTWARNING # This will warn the user if they exit from the installer.

!insertmacro MUI_PAGE_WELCOME # Welcome to the installer page.
!insertmacro MUI_PAGE_LICENSE "THIRD-PARTY.txt" # Third-party components (ffmpeg GPL, yt-dlp Unlicense)
!insertmacro MUI_PAGE_DIRECTORY # In which folder install page.
# Pick a NEW music folder (first installs only; upgrades skip this page).
Page custom MusicFolderPage MusicFolderPageLeave
!define MUI_FINISHPAGE_RUN "$INSTDIR\${PRODUCT_EXECUTABLE}"
!define MUI_FINISHPAGE_RUN_TEXT "Run Seekify now"
!insertmacro MUI_PAGE_INSTFILES # Installing page.
!insertmacro MUI_PAGE_FINISH # Finished installation page.

!insertmacro MUI_UNPAGE_INSTFILES # Uninstalling page

!insertmacro MUI_LANGUAGE "English" # Set the Language of the installer

## The following two statements can be used to sign the installer and the uninstaller. The path to the binaries are provided in %1
#!uninstfinalize 'signtool --file "%1"'
#!finalize 'signtool --file "%1"'

Name "${INFO_PRODUCTNAME}"
OutFile "..\..\..\bin\Seekify-Setup.exe" # Name of the installer's file.
!if "${WAILS_INSTALL_SCOPE}" == "user"
    InstallDir "$LOCALAPPDATA\Programs\${INFO_PRODUCTNAME}"
!else
    InstallDir "$PROGRAMFILES64\${INFO_COMPANYNAME}\${INFO_PRODUCTNAME}"
!endif
ShowInstDetails show # This will always show the installation details.

Function .onInit
   !insertmacro wails.checkArchitecture
FunctionEnd

# ── Music folder page ──────────────────────────────────────────────────────
# Seekify rips into the folder the user picks and renames/retags/moves those
# files, so the page must steer them to a NEW, EMPTY folder and never an
# existing library. Skipped entirely when this machine already has a Seekify
# config (.env) - an upgrade must never repoint the existing library.
Function MusicFolderPage
    ${If} ${FileExists} "$APPDATA\Seekify\.env"
        Abort # upgrade: keep the existing library untouched
    ${EndIf}
    !insertmacro MUI_HEADER_TEXT "Music Folder" "Where should Seekify keep your music?"
    nsDialogs::Create 1018
    Pop $0
    ${NSD_CreateLabel} 0 0 100% 14u "Where should Seekify keep your music?"
    Pop $0
    ${NSD_CreateText} 0 22u 68% 14u "$MUSIC\Seekify"
    Pop $MusicFolderTxt
    ${NSD_CreateBrowseButton} 70% 22u 30% 14u "Browse..."
    Pop $0
    ${NSD_OnClick} $0 MusicFolderBrowse
    ${NSD_CreateLabel} 0 46u 100% 56u "Use a NEW, EMPTY folder - Seekify renames, retags and moves the files it rips.$\r$\n$\r$\nNever point this at a collection you already care about. Copy your existing music into the folder instead."
    Pop $0
    nsDialogs::Show
FunctionEnd

Function MusicFolderBrowse
    ${NSD_GetText} $MusicFolderTxt $MusicFolder
    nsDialogs::SelectFolderDialog "Choose a NEW, EMPTY music folder" $MusicFolder
    Pop $0
    ${If} $0 != "error"
        ${NSD_SetText} $MusicFolderTxt $0
    ${EndIf}
FunctionEnd

Function MusicFolderPageLeave
    ${NSD_GetText} $MusicFolderTxt $MusicFolder
    ${If} $MusicFolder == ""
        MessageBox MB_ICONEXCLAMATION|MB_OK "Pick a folder for your music (or click Back)."
        Abort
    ${EndIf}
FunctionEnd

Section
    !insertmacro wails.setShellContext

    !insertmacro wails.webview2runtime

    SetOutPath $INSTDIR

    # Close-to-tray means Seekify may still be running (hidden in the tray)
    # and Windows locks the exe. Stop it before writing files; /F required
    # because a plain close just hides the window instead of exiting.
    # Exec (not ExecToLog) on purpose: taskkill prints an alarming
    # "process not found" error on fresh installs where nothing is running.
    nsExec::Exec 'taskkill /IM seekify.exe /F'
    Pop $0
    Sleep 500

    !insertmacro wails.files

    # Bundled rip tools (downloaded by CI into build/windows/tools/; /nonfatal
    # so a local build without them still produces an installer).
    SetOutPath "$INSTDIR\tools"
    File /nonfatal "..\tools\ffmpeg.exe"
    File /nonfatal "..\tools\ffprobe.exe"
    File /nonfatal "..\tools\yt-dlp.exe"
    # Bundled embedded Python with aioslsk/enrichment packages pre-installed,
    # so ripping works with no system Python. Recursive copy → $INSTDIR\tools\python.
    File /r "..\tools\python"
    # Python helpers for Soulseek ripping and enrichment. Plain File (not
    # /nonfatal): the build must fail loudly if these go missing.
    SetOutPath "$INSTDIR\scripts"
    File "..\..\..\scripts\soulseek_dl.py"
    File "..\..\..\scripts\enrich.py"
    SetOutPath $INSTDIR

    CreateShortcut "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"
    CreateShortCut "$DESKTOP\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"

    # First install only: seed %APPDATA%\Seekify\.env with the chosen folder.
    # Upgrades (page skipped) and existing configs are left untouched.
    ${If} $MusicFolder != ""
    ${AndIfNot} ${FileExists} "$APPDATA\Seekify\.env"
        CreateDirectory $MusicFolder
        CreateDirectory "$APPDATA\Seekify"
        FileOpen $0 "$APPDATA\Seekify\.env" w
        FileWrite $0 "MUSIC_DIR=$MusicFolder$\r$\n"
        FileClose $0
    ${EndIf}

    !insertmacro wails.associateFiles
    !insertmacro wails.associateCustomProtocols
    
    !insertmacro wails.writeUninstaller
SectionEnd

Section "uninstall" 
    !insertmacro wails.setShellContext

    RMDir /r "$AppData\${PRODUCT_EXECUTABLE}" # Remove the WebView2 DataPath

    RMDir /r $INSTDIR

    Delete "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk"
    Delete "$DESKTOP\${INFO_PRODUCTNAME}.lnk"

    !insertmacro wails.unassociateFiles
    !insertmacro wails.unassociateCustomProtocols

    !insertmacro wails.deleteUninstaller
SectionEnd
