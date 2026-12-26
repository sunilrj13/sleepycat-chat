//go:build windows && installer

package main

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

//go:embed "Sleepy Cat Chat.exe"
var appBinary []byte

const (
	appName        = "Sleepy Cat Chat"
	appVersion     = "1.0.1"
	appPublisher   = "LANMsg"
	appExeName     = "Sleepy Cat Chat.exe"
	uninstallExe   = "Uninstall.exe"
	uninstallRegID = "SleepyCatChat"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	comctl32 = syscall.NewLazyDLL("comctl32.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")

	pRegisterClassExW   = user32.NewProc("RegisterClassExW")
	pCreateWindowExW    = user32.NewProc("CreateWindowExW")
	pDefWindowProcW     = user32.NewProc("DefWindowProcW")
	pGetMessageW        = user32.NewProc("GetMessageW")
	pTranslateMessage   = user32.NewProc("TranslateMessage")
	pDispatchMessageW   = user32.NewProc("DispatchMessageW")
	pPostQuitMessage    = user32.NewProc("PostQuitMessage")
	pShowWindow         = user32.NewProc("ShowWindow")
	pUpdateWindow       = user32.NewProc("UpdateWindow")
	pSendMessageW       = user32.NewProc("SendMessageW")
	pGetWindowTextW     = user32.NewProc("GetWindowTextW")
	pGetWindowTextLenW  = user32.NewProc("GetWindowTextLengthW")
	pEnableWindow       = user32.NewProc("EnableWindow")
	pMessageBoxW        = user32.NewProc("MessageBoxW")
	pGetSystemMetrics   = user32.NewProc("GetSystemMetrics")
	pDestroyWindow      = user32.NewProc("DestroyWindow")
	pGetModuleHandleW   = kernel32.NewProc("GetModuleHandleW")
	pGetStockObject     = gdi32.NewProc("GetStockObject")
	pInitCommonControls = comctl32.NewProc("InitCommonControlsEx")
	pRegCreateKeyExW    = advapi32.NewProc("RegCreateKeyExW")
	pRegOpenKeyExW      = advapi32.NewProc("RegOpenKeyExW")
	pRegQueryValueExW   = advapi32.NewProc("RegQueryValueExW")
	pRegSetValueExW     = advapi32.NewProc("RegSetValueExW")
	pRegCloseKey        = advapi32.NewProc("RegCloseKey")
	pRegDeleteKeyW      = advapi32.NewProc("RegDeleteKeyW")
)

const (
	WS_OVERLAPPED       = 0x00000000
	WS_CAPTION          = 0x00C00000
	WS_SYSMENU          = 0x00080000
	WS_MINIMIZEBOX      = 0x00020000
	WS_VISIBLE          = 0x10000000
	WS_CHILD            = 0x40000000
	WS_TABSTOP          = 0x00010000
	WS_BORDER           = 0x00800000
	ES_AUTOHSCROLL      = 0x0080
	BS_DEFPUSHBUTTON    = 0x0001
	BS_PUSHBUTTON       = 0x0000
	BS_AUTOCHECKBOX     = 0x0003
	BM_GETCHECK         = 0x00F0
	BM_SETCHECK         = 0x00F1
	BST_CHECKED         = 0x0001
	WM_CREATE           = 0x0001
	WM_DESTROY          = 0x0002
	WM_COMMAND          = 0x0111
	WM_SETFONT          = 0x0030
	SW_SHOW             = 5
	COLOR_WINDOW        = 5
	DEFAULT_GUI_FONT    = 17
	MB_OK               = 0x00000000
	MB_YESNO            = 0x00000004
	MB_ICONINFORMATION  = 0x00000040
	MB_ICONERROR        = 0x00000010
	MB_ICONQUESTION     = 0x00000020
	IDYES               = 6
	SM_CXSCREEN         = 0
	SM_CYSCREEN         = 1
	HKEY_CURRENT_USER   = 0x80000001
	KEY_READ            = 0x20019
	KEY_WRITE           = 0x20006
	REG_SZ              = 1
	REG_DWORD           = 4
	CREATE_NO_WINDOW    = 0x08000000
	DETACHED_PROCESS    = 0x00000008
)

const (
	idPathEdit      = 101
	idDesktopCheck  = 102
	idStartMenuChk  = 103
	idLaunchCheck   = 104
	idInstallBtn    = 105
	idCancelBtn     = 106
	idStatusLabel   = 107
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
}

type initCommonControlsEx struct {
	dwSize uint32
	dwICC  uint32
}

var (
	hwndMain       uintptr
	hwndPathEdit   uintptr
	hwndDesktopChk uintptr
	hwndStartChk   uintptr
	hwndLaunchChk  uintptr
	hwndInstallBtn uintptr
	hwndCancelBtn  uintptr
	hwndStatus      uintptr
	hFont           uintptr
	isUpdate        bool
	existingDir     string
	existingVersion string
)

func utf16Ptr(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

func msgBox(hwnd uintptr, text, title string, flags uint32) int {
	ret, _, _ := pMessageBoxW.Call(
		hwnd,
		uintptr(unsafe.Pointer(utf16Ptr(text))),
		uintptr(unsafe.Pointer(utf16Ptr(title))),
		uintptr(flags),
	)
	return int(ret)
}

func setWindowFont(hwnd uintptr) {
	if hFont != 0 {
		pSendMessageW.Call(hwnd, WM_SETFONT, hFont, 1)
	}
}

func getWindowText(hwnd uintptr) string {
	length, _, _ := pGetWindowTextLenW.Call(hwnd)
	if length == 0 {
		return ""
	}
	buf := make([]uint16, length+1)
	pGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), length+1)
	return syscall.UTF16ToString(buf)
}

func isChecked(hwnd uintptr) bool {
	ret, _, _ := pSendMessageW.Call(hwnd, BM_GETCHECK, 0, 0)
	return ret == BST_CHECKED
}

func createControl(className, text string, style uint32, x, y, w, h int32, parent uintptr, id uintptr) uintptr {
	hwnd, _, _ := pCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(utf16Ptr(className))),
		uintptr(unsafe.Pointer(utf16Ptr(text))),
		uintptr(style),
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		parent, id, 0, 0,
	)
	setWindowFont(hwnd)
	return hwnd
}

func defaultInstallDir() string {
	localAppData := os.Getenv("LOCALAPPDATA")
	if localAppData == "" {
		localAppData = filepath.Join(os.Getenv("USERPROFILE"), "AppData", "Local")
	}
	return filepath.Join(localAppData, "Programs", appName)
}

func createShortcut(lnkPath, targetPath, workDir, description string) error {
	psScript := fmt.Sprintf(
		`$s=(New-Object -COM WScript.Shell).CreateShortcut('%s');$s.TargetPath='%s';$s.WorkingDirectory='%s';$s.Description='%s';$s.Save()`,
		strings.ReplaceAll(lnkPath, "'", "''"),
		strings.ReplaceAll(targetPath, "'", "''"),
		strings.ReplaceAll(workDir, "'", "''"),
		strings.ReplaceAll(description, "'", "''"),
	)
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", psScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: CREATE_NO_WINDOW}
	return cmd.Run()
}

func readRegSZ(hKey uintptr, name string) string {
	var typ uint32
	var size uint32
	namePtr := utf16Ptr(name)
	ret, _, _ := pRegQueryValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(namePtr)),
		0,
		uintptr(unsafe.Pointer(&typ)),
		0,
		uintptr(unsafe.Pointer(&size)),
	)
	if ret != 0 || typ != REG_SZ || size < 2 {
		return ""
	}
	buf := make([]uint16, (size+1)/2)
	ret, _, _ = pRegQueryValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(namePtr)),
		0,
		uintptr(unsafe.Pointer(&typ)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if ret != 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

func detectExistingInstall() (dir, version string, found bool) {
	subKey := `Software\Microsoft\Windows\CurrentVersion\Uninstall\` + uninstallRegID
	var hKey uintptr
	ret, _, _ := pRegOpenKeyExW.Call(
		HKEY_CURRENT_USER,
		uintptr(unsafe.Pointer(utf16Ptr(subKey))),
		0,
		KEY_READ,
		uintptr(unsafe.Pointer(&hKey)),
	)
	if ret == 0 {
		defer pRegCloseKey.Call(hKey)
		dir = strings.TrimSpace(readRegSZ(hKey, "InstallLocation"))
		version = strings.TrimSpace(readRegSZ(hKey, "DisplayVersion"))
		if dir != "" {
			if _, err := os.Stat(filepath.Join(dir, appExeName)); err == nil {
				return dir, version, true
			}
			if st, err := os.Stat(dir); err == nil && st.IsDir() {
				return dir, version, true
			}
		}
	}
	// Fallback: check default install location even if registry entry is absent.
	defDir := defaultInstallDir()
	if _, err := os.Stat(filepath.Join(defDir, appExeName)); err == nil {
		return defDir, "", true
	}
	return "", "", false
}

func stopRunningApp() {
	cmd := exec.Command("taskkill", "/IM", appExeName, "/F")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: CREATE_NO_WINDOW}
	_ = cmd.Run()
	time.Sleep(400 * time.Millisecond)
}

func writeFileAtomic(target string, data []byte) error {
	tmp := target + ".new"
	if err := os.WriteFile(tmp, data, 0755); err != nil {
		return err
	}
	var lastErr error
	for i := 0; i < 6; i++ {
		if err := os.Rename(tmp, target); err == nil {
			return nil
		} else {
			lastErr = err
		}
		_ = os.Remove(target)
		time.Sleep(250 * time.Millisecond)
	}
	_ = os.Remove(tmp)
	return lastErr
}

func writeRegSZ(hKey uintptr, name, value string) {
	valUTF16, _ := syscall.UTF16FromString(value)
	pRegSetValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(utf16Ptr(name))),
		0,
		REG_SZ,
		uintptr(unsafe.Pointer(&valUTF16[0])),
		uintptr(len(valUTF16)*2),
	)
}

func writeRegDWORD(hKey uintptr, name string, value uint32) {
	pRegSetValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(utf16Ptr(name))),
		0,
		REG_DWORD,
		uintptr(unsafe.Pointer(&value)),
		4,
	)
}

func registerUninstaller(installDir, exePath, uninstPath string) error {
	subKey := `Software\Microsoft\Windows\CurrentVersion\Uninstall\` + uninstallRegID
	var hKey uintptr
	ret, _, _ := pRegCreateKeyExW.Call(
		HKEY_CURRENT_USER,
		uintptr(unsafe.Pointer(utf16Ptr(subKey))),
		0, 0, 0, KEY_WRITE, 0,
		uintptr(unsafe.Pointer(&hKey)),
		0,
	)
	if ret != 0 {
		return fmt.Errorf("RegCreateKeyExW failed with code %d", ret)
	}
	defer pRegCloseKey.Call(hKey)

	writeRegSZ(hKey, "DisplayName", appName)
	writeRegSZ(hKey, "DisplayVersion", appVersion)
	writeRegSZ(hKey, "Publisher", appPublisher)
	writeRegSZ(hKey, "InstallLocation", installDir)
	writeRegSZ(hKey, "DisplayIcon", exePath)
	writeRegSZ(hKey, "UninstallString", fmt.Sprintf(`"%s" --uninstall`, uninstPath))
	writeRegDWORD(hKey, "NoModify", 1)
	writeRegDWORD(hKey, "NoRepair", 1)
	return nil
}

func performInstall() {
	installDir := strings.TrimSpace(getWindowText(hwndPathEdit))
	if installDir == "" {
		msgBox(hwndMain, "Please enter a valid installation directory.", appName+" Setup", MB_OK|MB_ICONERROR)
		return
	}

	updating := isUpdate
	exePath := filepath.Join(installDir, appExeName)
	if _, err := os.Stat(exePath); err == nil {
		updating = true
	}

	pEnableWindow.Call(hwndInstallBtn, 0)
	pEnableWindow.Call(hwndCancelBtn, 0)
	if updating {
		pSendMessageW.Call(hwndStatus, 0x000C, 0, uintptr(unsafe.Pointer(utf16Ptr("Updating "+appName+" (preserving data)..."))))
		stopRunningApp()
	} else {
		pSendMessageW.Call(hwndStatus, 0x000C, 0, uintptr(unsafe.Pointer(utf16Ptr("Installing "+appName+"..."))))
	}

	if err := os.MkdirAll(installDir, 0755); err != nil {
		msgBox(hwndMain, "Failed to create directory:\n"+err.Error(), appName+" Setup", MB_OK|MB_ICONERROR)
		pEnableWindow.Call(hwndInstallBtn, 1)
		pEnableWindow.Call(hwndCancelBtn, 1)
		return
	}

	if err := writeFileAtomic(exePath, appBinary); err != nil {
		msgBox(hwndMain, "Failed to write application binary:\n"+err.Error()+"\nPlease close "+appName+" and try again.", appName+" Setup", MB_OK|MB_ICONERROR)
		pEnableWindow.Call(hwndInstallBtn, 1)
		pEnableWindow.Call(hwndCancelBtn, 1)
		return
	}

	uninstPath := filepath.Join(installDir, uninstallExe)
	selfPath, err := os.Executable()
	if err == nil {
		if selfBytes, readErr := os.ReadFile(selfPath); readErr == nil {
			_ = writeFileAtomic(uninstPath, selfBytes)
		}
	}

	if isChecked(hwndDesktopChk) {
		desktopDir := filepath.Join(os.Getenv("USERPROFILE"), "Desktop")
		_ = createShortcut(filepath.Join(desktopDir, appName+".lnk"), exePath, installDir, "Lightweight Serverless LAN Messenger")
	}

	if isChecked(hwndStartChk) {
		startMenuDir := filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs")
		_ = createShortcut(filepath.Join(startMenuDir, appName+".lnk"), exePath, installDir, "Lightweight Serverless LAN Messenger")
	}

	_ = registerUninstaller(installDir, exePath, uninstPath)

	if updating {
		pSendMessageW.Call(hwndStatus, 0x000C, 0, uintptr(unsafe.Pointer(utf16Ptr("Update complete!"))))
		msgBox(hwndMain, appName+" has been updated to v"+appVersion+".\nAll your chats, nicknames, and settings were preserved.", appName+" Update", MB_OK|MB_ICONINFORMATION)
	} else {
		pSendMessageW.Call(hwndStatus, 0x000C, 0, uintptr(unsafe.Pointer(utf16Ptr("Installation complete!"))))
		msgBox(hwndMain, appName+" v"+appVersion+" has been installed successfully.", appName+" Setup", MB_OK|MB_ICONINFORMATION)
	}

	if isChecked(hwndLaunchChk) {
		cmd := exec.Command(exePath)
		cmd.Dir = installDir
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: DETACHED_PROCESS}
		_ = cmd.Start()
	}

	pDestroyWindow.Call(hwndMain)
}

func performUninstall() {
	res := msgBox(0, "Are you sure you want to uninstall "+appName+"?", appName+" Uninstall", MB_YESNO|MB_ICONQUESTION)
	if res != IDYES {
		return
	}

	selfPath, _ := os.Executable()
	installDir := filepath.Dir(selfPath)

	// Remove shortcuts
	_ = os.Remove(filepath.Join(os.Getenv("USERPROFILE"), "Desktop", appName+".lnk"))
	_ = os.Remove(filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs", appName+".lnk"))

	// Remove registry entry
	subKey := `Software\Microsoft\Windows\CurrentVersion\Uninstall\` + uninstallRegID
	pRegDeleteKeyW.Call(HKEY_CURRENT_USER, uintptr(unsafe.Pointer(utf16Ptr(subKey))))

	// Remove main executable
	_ = os.Remove(filepath.Join(installDir, appExeName))

	msgBox(0, appName+" has been uninstalled.", appName+" Uninstall", MB_OK|MB_ICONINFORMATION)

	// Schedule self-deletion of Uninstall.exe and install directory
	cmd := exec.Command("cmd.exe", "/c", fmt.Sprintf(`ping 127.0.0.1 -n 2 > nul & rmdir /s /q "%s"`, installDir))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: CREATE_NO_WINDOW}
	_ = cmd.Start()
}

func wndProc(hwnd uintptr, uMsg uint32, wParam, lParam uintptr) uintptr {
	switch uMsg {
	case WM_CREATE:
		header := appName + " v" + appVersion + " Setup"
		dirLabel := "Install Location:"
		initDir := defaultInstallDir()
		launchLabel := "Launch " + appName + " after installation"
		statusLabel := "Ready to install."
		btnLabel := "Install"
		if isUpdate {
			if existingVersion != "" {
				header = appName + " Update (v" + existingVersion + " → v" + appVersion + ")"
			} else {
				header = appName + " Update to v" + appVersion
			}
			dirLabel = "Existing install location (chats & settings will be kept):"
			initDir = existingDir
			launchLabel = "Launch " + appName + " after update"
			statusLabel = "Ready to update."
			btnLabel = "Update"
		}
		createControl("STATIC", header, WS_CHILD|WS_VISIBLE, 20, 16, 400, 22, hwnd, 0)
		createControl("STATIC", dirLabel, WS_CHILD|WS_VISIBLE, 20, 48, 400, 18, hwnd, 0)
		hwndPathEdit = createControl("EDIT", initDir, WS_CHILD|WS_VISIBLE|WS_BORDER|WS_TABSTOP|ES_AUTOHSCROLL, 20, 68, 400, 24, hwnd, idPathEdit)

		hwndDesktopChk = createControl("BUTTON", "Create Desktop shortcut", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_AUTOCHECKBOX, 20, 106, 250, 20, hwnd, idDesktopCheck)
		pSendMessageW.Call(hwndDesktopChk, BM_SETCHECK, BST_CHECKED, 0)

		hwndStartChk = createControl("BUTTON", "Create Start Menu shortcut", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_AUTOCHECKBOX, 20, 130, 250, 20, hwnd, idStartMenuChk)
		pSendMessageW.Call(hwndStartChk, BM_SETCHECK, BST_CHECKED, 0)

		hwndLaunchChk = createControl("BUTTON", launchLabel, WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_AUTOCHECKBOX, 20, 154, 280, 20, hwnd, idLaunchCheck)
		pSendMessageW.Call(hwndLaunchChk, BM_SETCHECK, BST_CHECKED, 0)

		hwndStatus = createControl("STATIC", statusLabel, WS_CHILD|WS_VISIBLE, 20, 190, 225, 20, hwnd, idStatusLabel)
		hwndInstallBtn = createControl("BUTTON", btnLabel, WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_DEFPUSHBUTTON, 250, 186, 80, 28, hwnd, idInstallBtn)
		hwndCancelBtn = createControl("BUTTON", "Cancel", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON, 340, 186, 80, 28, hwnd, idCancelBtn)
		return 0

	case WM_COMMAND:
		id := wParam & 0xFFFF
		switch id {
		case idInstallBtn:
			performInstall()
		case idCancelBtn:
			pDestroyWindow.Call(hwnd)
		}
		return 0

	case WM_DESTROY:
		pPostQuitMessage.Call(0)
		return 0
	}

	ret, _, _ := pDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
	return ret
}

func main() {
	for _, arg := range os.Args[1:] {
		if arg == "--uninstall" {
			performUninstall()
			return
		}
	}

	existingDir, existingVersion, isUpdate = detectExistingInstall()

	icc := initCommonControlsEx{dwSize: 8, dwICC: 0x0000FFFF}
	pInitCommonControls.Call(uintptr(unsafe.Pointer(&icc)))

	hFont, _, _ = pGetStockObject.Call(DEFAULT_GUI_FONT)
	hInstance, _, _ := pGetModuleHandleW.Call(0)
	className := utf16Ptr("SleepyCatChatSetupClass")

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   syscall.NewCallback(wndProc),
		hInstance:     hInstance,
		hbrBackground: COLOR_WINDOW + 1,
		lpszClassName: className,
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	winW, winH := int32(455), int32(265)
	screenW, _, _ := pGetSystemMetrics.Call(SM_CXSCREEN)
	screenH, _, _ := pGetSystemMetrics.Call(SM_CYSCREEN)
	posX := (int32(screenW) - winW) / 2
	posY := (int32(screenH) - winH) / 2

	winTitle := appName + " v" + appVersion + " Setup"
	if isUpdate {
		winTitle = appName + " v" + appVersion + " Update"
	}
	hwndMain, _, _ = pCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(utf16Ptr(winTitle))),
		WS_OVERLAPPED|WS_CAPTION|WS_SYSMENU|WS_MINIMIZEBOX,
		uintptr(posX), uintptr(posY), uintptr(winW), uintptr(winH),
		0, 0, hInstance, 0,
	)

	pShowWindow.Call(hwndMain, SW_SHOW)
	pUpdateWindow.Call(hwndMain)

	var m msg
	for {
		ret, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}
