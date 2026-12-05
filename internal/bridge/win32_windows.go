//go:build windows

package bridge

import (
	"syscall"
	"unsafe"

	"iunctio/internal/layout"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")
	wtsapi32 = syscall.NewLazyDLL("wtsapi32.dll")

	procSetWindowsHookExW              = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx            = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx                 = user32.NewProc("CallNextHookEx")
	procGetMessageW                    = user32.NewProc("GetMessageW")
	procTranslateMessage               = user32.NewProc("TranslateMessage")
	procDispatchMessageW               = user32.NewProc("DispatchMessageW")
	procPostMessageW                   = user32.NewProc("PostMessageW")
	procRegisterClassExW               = user32.NewProc("RegisterClassExW")
	procCreateWindowExW                = user32.NewProc("CreateWindowExW")
	procDefWindowProcW                 = user32.NewProc("DefWindowProcW")
	procSetTimer                       = user32.NewProc("SetTimer")
	procRegisterRawInputDevices        = user32.NewProc("RegisterRawInputDevices")
	procGetRawInputData                = user32.NewProc("GetRawInputData")
	procGetCursorPos                   = user32.NewProc("GetCursorPos")
	procGetCursorInfo                  = user32.NewProc("GetCursorInfo")
	procGetClipCursor                  = user32.NewProc("GetClipCursor")
	procGetForegroundWindow            = user32.NewProc("GetForegroundWindow")
	procGetWindowRect                  = user32.NewProc("GetWindowRect")
	procMonitorFromWindow              = user32.NewProc("MonitorFromWindow")
	procSetCursorPos                   = user32.NewProc("SetCursorPos")
	procSendInput                      = user32.NewProc("SendInput")
	procGetSystemMetrics               = user32.NewProc("GetSystemMetrics")
	procEnumDisplayMonitors            = user32.NewProc("EnumDisplayMonitors")
	procGetMonitorInfoW                = user32.NewProc("GetMonitorInfoW")
	procSetSystemCursor                = user32.NewProc("SetSystemCursor")
	procCreateCursor                   = user32.NewProc("CreateCursor")
	procSystemParametersInfoW          = user32.NewProc("SystemParametersInfoW")
	procLockWorkStation                = user32.NewProc("LockWorkStation")
	procAddClipboardFormatListener     = user32.NewProc("AddClipboardFormatListener")
	procOpenClipboard                  = user32.NewProc("OpenClipboard")
	procCloseClipboard                 = user32.NewProc("CloseClipboard")
	procEmptyClipboard                 = user32.NewProc("EmptyClipboard")
	procGetClipboardData               = user32.NewProc("GetClipboardData")
	procSetClipboardData               = user32.NewProc("SetClipboardData")
	procIsClipboardFormatAvailable     = user32.NewProc("IsClipboardFormatAvailable")
	procGetClipboardSequenceNumber     = user32.NewProc("GetClipboardSequenceNumber")
	procRegisterWindowMessageW         = user32.NewProc("RegisterWindowMessageW")
	procChangeWindowMessageFilterEx    = user32.NewProc("ChangeWindowMessageFilterEx")
	procCreatePopupMenu                = user32.NewProc("CreatePopupMenu")
	procAppendMenuW                    = user32.NewProc("AppendMenuW")
	procTrackPopupMenu                 = user32.NewProc("TrackPopupMenu")
	procDestroyMenu                    = user32.NewProc("DestroyMenu")
	procSetForegroundWindow            = user32.NewProc("SetForegroundWindow")
	procShowWindow                     = user32.NewProc("ShowWindow")
	procIsIconic                       = user32.NewProc("IsIconic")
	procLoadImageW                     = user32.NewProc("LoadImageW")
	procMessageBoxW                    = user32.NewProc("MessageBoxW")
	procEnumWindows                    = user32.NewProc("EnumWindows")
	procGetWindowTextW                 = user32.NewProc("GetWindowTextW")
	procGetClassNameW                  = user32.NewProc("GetClassNameW")
	procSendMessageW                   = user32.NewProc("SendMessageW")
	procIsWindowVisible                = user32.NewProc("IsWindowVisible")
	procGetShellWindow                 = user32.NewProc("GetShellWindow")
	procGetWindowThreadProcessId       = user32.NewProc("GetWindowThreadProcessId")
	procSetProcessDpiAwarenessContext  = user32.NewProc("SetProcessDpiAwarenessContext")
	procGetModuleHandleW               = kernel32.NewProc("GetModuleHandleW")
	procCreateMutexW                   = kernel32.NewProc("CreateMutexW")
	procGlobalAlloc                    = kernel32.NewProc("GlobalAlloc")
	procGlobalLock                     = kernel32.NewProc("GlobalLock")
	procGlobalUnlock                   = kernel32.NewProc("GlobalUnlock")
	procGlobalSize                     = kernel32.NewProc("GlobalSize")
	procGlobalFree                     = kernel32.NewProc("GlobalFree")
	procSetThreadExecutionState        = kernel32.NewProc("SetThreadExecutionState")
	procSetPriorityClass               = kernel32.NewProc("SetPriorityClass")
	procGetCurrentProcess              = kernel32.NewProc("GetCurrentProcess")
	procOpenProcess                    = kernel32.NewProc("OpenProcess")
	procCloseHandle                    = kernel32.NewProc("CloseHandle")
	procShellNotifyIconW               = shell32.NewProc("Shell_NotifyIconW")
	procDragQueryFileW                 = shell32.NewProc("DragQueryFileW")
	procIsUserAnAdmin                  = shell32.NewProc("IsUserAnAdmin")
	procOpenProcessToken               = advapi32.NewProc("OpenProcessToken")
	procDuplicateTokenEx               = advapi32.NewProc("DuplicateTokenEx")
	procCreateProcessWithTokenW        = advapi32.NewProc("CreateProcessWithTokenW")
	procWTSRegisterSessionNotification = wtsapi32.NewProc("WTSRegisterSessionNotification")
)

const (
	whKeyboardLL = 13
	whMouseLL    = 14

	llmhfInjected = 0x01
	llkhfExtended = 0x01
	llkhfInjected = 0x10
	llkhfUp       = 0x80

	wmTimer            = 0x0113
	wmInput            = 0x00FF
	wmDisplayChange    = 0x007E
	wmClipboardUpdate  = 0x031D
	wmWtsSessionChange = 0x02B1
	wmPowerBroadcast   = 0x0218
	wmNull             = 0x0000
	wmContextMenu      = 0x007B
	wmApp              = 0x8000
	wmTray             = wmApp + 1
	wmCall             = wmApp + 2

	wtsSessionLock     = 0x7
	wtsSessionUnlock   = 0x8
	pbtResumeAutomatic = 0x12

	ridInput        = 0x10000003
	ridevInputSink  = 0x00000100
	rimTypeMouse    = 0
	mouseMoveAbsolu = 0x01

	inputMouse    = 0
	inputKeyboard = 1

	mouseeventfMove        = 0x0001
	mouseeventfLeftDown    = 0x0002
	mouseeventfLeftUp      = 0x0004
	mouseeventfRightDown   = 0x0008
	mouseeventfRightUp     = 0x0010
	mouseeventfMiddleDown  = 0x0020
	mouseeventfMiddleUp    = 0x0040
	mouseeventfXDown       = 0x0080
	mouseeventfXUp         = 0x0100
	mouseeventfWheel       = 0x0800
	mouseeventfHWheel      = 0x1000
	mouseeventfVirtualDesk = 0x4000
	mouseeventfAbsolute    = 0x8000

	keyeventfExtended = 0x0001
	keyeventfKeyUp    = 0x0002
	keyeventfScanCode = 0x0008

	vkPause   = 0x13
	vkNumLock = 0x90

	cursorShowing         = 0x00000001
	monitorDefaultNearest = 2

	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCxVirtualScreen = 78
	smCyVirtualScreen = 79
	smCxIcon          = 11
	smCyIcon          = 12
	smCxSmIcon        = 49
	smCySmIcon        = 50

	cfDIB         = 8
	cfUnicodeText = 13
	cfHDROP       = 15
	gmemMoveable  = 0x0002

	nimAdd     = 0
	nimModify  = 1
	nimDelete  = 2
	nifMessage = 0x01
	nifIcon    = 0x02
	nifTip     = 0x04
	nifInfo    = 0x10
	niifInfo   = 0x01

	mfString       = 0x0000
	mfSeparator    = 0x0800
	mfChecked      = 0x0008
	tpmReturnCmd   = 0x0100
	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020

	imageIcon = 1
	lrShared  = 0x8000

	spiSetCursors     = 0x0057
	esSystemRequired  = 0x00000001
	esDisplayRequired = 0x00000002

	wmSetIcon = 0x0080
	wmGetIcon = 0x007F
	iconSmall = 0
	iconBig   = 1
	swRestore = 9

	errorAlreadyExists = 183
	highPriorityClass  = 0x00000080
	injectTag          = 0x4955_4E43
)

var hwndMessage = ^uintptr(2)

type msgT struct {
	hwnd     uintptr
	message  uint32
	wParam   uintptr
	lParam   uintptr
	time     uint32
	pt       layout.Point
	lPrivate uint32
}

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

type msllHook struct {
	pt        layout.Point
	mouseData uint32
	flags     uint32
	time      uint32
	extra     uintptr
}

type kbdllHook struct {
	vkCode   uint32
	scanCode uint32
	flags    uint32
	time     uint32
	extra    uintptr
}

type rawInputDevice struct {
	usagePage uint16
	usage     uint16
	flags     uint32
	target    uintptr
}

type mouseInput struct {
	typ       uint32
	_         uint32
	dx, dy    int32
	mouseData uint32
	flags     uint32
	time      uint32
	_         uint32
	extra     uintptr
}

type keyInput struct {
	typ   uint32
	_     uint32
	vk    uint16
	scan  uint16
	flags uint32
	time  uint32
	_     uint32
	extra uintptr
	_     [8]byte
}

type rect32 struct{ left, top, right, bottom int32 }

type cursorInfo struct {
	cbSize uint32
	flags  uint32
	cursor uintptr
	pt     layout.Point
}

type monitorInfo struct {
	cbSize  uint32
	monitor rect32
	work    rect32
	flags   uint32
}

type notifyIconData struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         [16]byte
	hBalloonIcon     uintptr
}

type startupInfoW struct {
	cb            uint32
	reserved      *uint16
	desktop       *uint16
	title         *uint16
	x, y          uint32
	xSize, ySize  uint32
	xCount, yCnt  uint32
	fillAttribute uint32
	flags         uint32
	showWindow    uint16
	cbReserved2   uint16
	lpReserved2   *byte
	stdInput      uintptr
	stdOutput     uintptr
	stdError      uintptr
}

type processInformation struct {
	process   uintptr
	thread    uintptr
	processID uint32
	threadID  uint32
}

func utf16Ptr(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

func copyUTF16(dst []uint16, s string) {
	u, _ := syscall.UTF16FromString(s)
	if len(u) > len(dst) {
		u = append(u[:len(dst)-1], 0)
	}
	copy(dst, u)
}

func moduleHandle() uintptr {
	h, _, _ := procGetModuleHandleW.Call(0)
	return h
}

func appIcon(w, h uintptr) uintptr {
	ic, _, _ := procLoadImageW.Call(moduleHandle(), 1, imageIcon, w, h, lrShared)
	return ic
}

func metric(i uintptr) int32 {
	v, _, _ := procGetSystemMetrics.Call(i)
	return int32(v)
}

func ptr[T any](v *T) uintptr { return uintptr(unsafe.Pointer(v)) }
