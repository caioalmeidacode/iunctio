//go:build windows

package bridge

import (
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const (
	menuOpen = iota + 1
	menuPause
	menuReconnect
	menuQuit
)

var (
	theNode *Node

	shellHwnd atomic.Uintptr
	inputHwnd atomic.Uintptr
	uiCalls   = make(chan func(), 512)

	trayMu      sync.Mutex
	trayTip     = "Nemesis"
	trayAdded   bool
	taskbarMsg  uintptr
	ignoreClip  atomic.Uint32
	hookCount   atomic.Uint64
	rawCount    atomic.Uint64
	mouseHook   uintptr
	keyHook     uintptr
	mouseHookCB = syscall.NewCallback(mouseProc)
	keyHookCB   = syscall.NewCallback(keyProc)
	inputProcCB = syscall.NewCallback(inputWndProc)
	shellProcCB = syscall.NewCallback(shellWndProc)
	openUI      func()
	quitApp     func()
)

func onUI(f func()) {
	select {
	case uiCalls <- f:
	default:
		return
	}
	if h := shellHwnd.Load(); h != 0 {
		procPostMessageW.Call(h, wmCall, 0, 0)
	}
}

func RunPlatform(n *Node, open, quit func()) {
	theNode, openUI, quitApp = n, open, quit
	go inputThread()
	runtime.LockOSThread()
	hwnd := createWindow("NemesisShell", shellProcCB, 0)
	if hwnd == 0 {
		Fatal("Não foi possível criar a janela de sistema do Nemesis.")
	}
	shellHwnd.Store(hwnd)
	taskbarMsg, _, _ = procRegisterWindowMessageW.Call(ptr(utf16Ptr("TaskbarCreated")))
	for _, m := range []uintptr{wmTray, wmCall, taskbarMsg} {
		procChangeWindowMessageFilterEx.Call(hwnd, m, 1, 0)
	}
	procAddClipboardFormatListener.Call(hwnd)
	procWTSRegisterSessionNotification.Call(hwnd, 0)
	addTray()
	procPostMessageW.Call(hwnd, wmCall, 0, 0)
	messageLoop()
}

func createWindow(class string, proc uintptr, parent uintptr) uintptr {
	wc := wndClassExW{lpfnWndProc: proc, hInstance: moduleHandle(), lpszClassName: utf16Ptr(class)}
	wc.cbSize = uint32(unsafe.Sizeof(wc))
	procRegisterClassExW.Call(ptr(&wc))
	h, _, _ := procCreateWindowExW.Call(0, ptr(utf16Ptr(class)), ptr(utf16Ptr("Nemesis")), 0, 0, 0, 0, 0, parent, 0, moduleHandle(), 0)
	return h
}

func messageLoop() {
	var m msgT
	for {
		r, _, _ := procGetMessageW.Call(ptr(&m), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		procTranslateMessage.Call(ptr(&m))
		procDispatchMessageW.Call(ptr(&m))
	}
}

func inputThread() {
	runtime.LockOSThread()
	hwnd := createWindow("NemesisInput", inputProcCB, hwndMessage)
	inputHwnd.Store(hwnd)
	dev := rawInputDevice{usagePage: 1, usage: 2, flags: ridevInputSink, target: hwnd}
	procRegisterRawInputDevices.Call(ptr(&dev), 1, unsafe.Sizeof(dev))
	installHooks()
	procSetTimer.Call(hwnd, 1, 1000, 0)
	messageLoop()
}

func installHooks() {
	if mouseHook != 0 {
		procUnhookWindowsHookEx.Call(mouseHook)
	}
	if keyHook != 0 {
		procUnhookWindowsHookEx.Call(keyHook)
	}
	mouseHook, _, _ = procSetWindowsHookExW.Call(whMouseLL, mouseHookCB, moduleHandle(), 0)
	keyHook, _, _ = procSetWindowsHookExW.Call(whKeyboardLL, keyHookCB, moduleHandle(), 0)
}

func reinstallHooks() {
	if h := inputHwnd.Load(); h != 0 {
		procPostMessageW.Call(h, wmCall, 0, 0)
	}
}

func passOnPanic(code, wParam, lParam uintptr, result *uintptr) {
	if recover() != nil {
		*result, _, _ = procCallNextHookEx.Call(0, code, wParam, lParam)
		showCursor()
	}
}

func mouseProc(code, wParam, lParam uintptr) (result uintptr) {
	defer passOnPanic(code, wParam, lParam, &result)
	if int32(code) == 0 {
		hookCount.Add(1)
		h := (*msllHook)(unsafe.Pointer(lParam))
		ev := MouseEvent{Msg: uint32(wParam), Pt: h.pt, Data: h.mouseData, Injected: h.flags&llmhfInjected != 0 || h.extra == injectTag}
		if theNode.Ctl.Mouse(ev) {
			return 1
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, code, wParam, lParam)
	return r
}

func keyProc(code, wParam, lParam uintptr) (result uintptr) {
	defer passOnPanic(code, wParam, lParam, &result)
	if int32(code) == 0 {
		hookCount.Add(1)
		h := (*kbdllHook)(unsafe.Pointer(lParam))
		ev := KeyEvent{
			VK: uint16(h.vkCode), Scan: uint16(h.scanCode),
			Ext: h.flags&llkhfExtended != 0, Up: h.flags&llkhfUp != 0,
			Injected: h.flags&llkhfInjected != 0 || h.extra == injectTag,
		}
		if theNode.Ctl.Key(ev) {
			return 1
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, code, wParam, lParam)
	return r
}

var watchdog struct{ raw, hook uint64 }

func inputWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmInput:
		handleRawInput(lParam)
	case wmTimer:
		raw, hook := rawCount.Load(), hookCount.Load()
		if raw-watchdog.raw > 20 && hook == watchdog.hook {
			installHooks()
		}
		watchdog.raw, watchdog.hook = raw, hook
		return 0
	case wmCall:
		installHooks()
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return r
}

func handleRawInput(lParam uintptr) {
	var buf [64]byte
	size := uint32(len(buf))
	if r, _, _ := procGetRawInputData.Call(lParam, ridInput, ptr(&buf[0]), ptr(&size), 24); int32(r) <= 0 {
		return
	}
	if *(*uint32)(unsafe.Pointer(&buf[0])) != rimTypeMouse {
		return
	}
	device := *(*uintptr)(unsafe.Pointer(&buf[8]))
	flags := *(*uint16)(unsafe.Pointer(&buf[24]))
	dx := *(*int32)(unsafe.Pointer(&buf[36]))
	dy := *(*int32)(unsafe.Pointer(&buf[40]))
	extra := *(*uint32)(unsafe.Pointer(&buf[44]))
	if device == 0 || extra == injectTag || flags&mouseMoveAbsolu != 0 {
		return
	}
	rawCount.Add(1)
	if dx != 0 || dy != 0 {
		theNode.Ctl.RawMouse(dx, dy)
	}
}

func shellWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch {
	case msg == wmCall:
		drainUI()
		return 0
	case msg == wmTray:
		switch uint32(lParam) & 0xFFFF {
		case 0x0202:
			go openUI()
		case 0x0205, wmContextMenu:
			showTrayMenu(hwnd)
		}
		return 0
	case msg == taskbarMsg && taskbarMsg != 0:
		trayMu.Lock()
		trayAdded = false
		trayMu.Unlock()
		addTray()
		return 0
	case msg == wmClipboardUpdate:
		readLocalClipboard()
		return 0
	case msg == wmDisplayChange:
		go func() {
			time.Sleep(500 * time.Millisecond)
			theNode.setMonitors(enumMonitors())
		}()
	case msg == wmWtsSessionChange:
		switch wParam {
		case wtsSessionLock:
			go theNode.Ctl.returnLocal()
		case wtsSessionUnlock:
			reinstallHooks()
		}
	case msg == wmPowerBroadcast && wParam == pbtResumeAutomatic:
		reinstallHooks()
		go func() {
			time.Sleep(2 * time.Second)
			theNode.setMonitors(enumMonitors())
			theNode.ReconnectAll()
		}()
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return r
}

func drainUI() {
	for {
		select {
		case f := <-uiCalls:
			f()
		default:
			return
		}
	}
}

func trayData() notifyIconData {
	d := notifyIconData{hWnd: shellHwnd.Load(), uID: 1, uCallbackMessage: wmTray}
	d.cbSize = uint32(unsafe.Sizeof(d))
	return d
}

func addTray() {
	trayMu.Lock()
	defer trayMu.Unlock()
	if trayAdded {
		return
	}
	d := trayData()
	d.uFlags = nifMessage | nifIcon | nifTip
	d.hIcon = appIcon(uintptr(metric(smCxSmIcon)), uintptr(metric(smCySmIcon)))
	copyUTF16(d.szTip[:], trayTip)
	if r, _, _ := procShellNotifyIconW.Call(nimAdd, ptr(&d)); r != 0 {
		trayAdded = true
	}
}

func updateTray(text string) {
	onUI(func() {
		trayMu.Lock()
		defer trayMu.Unlock()
		trayTip = text
		if !trayAdded {
			return
		}
		d := trayData()
		d.uFlags = nifTip
		copyUTF16(d.szTip[:], text)
		procShellNotifyIconW.Call(nimModify, ptr(&d))
	})
}

func notify(title, text string) {
	onUI(func() {
		trayMu.Lock()
		defer trayMu.Unlock()
		if !trayAdded {
			return
		}
		d := trayData()
		d.uFlags = nifInfo
		d.dwInfoFlags = niifInfo
		copyUTF16(d.szInfoTitle[:], title)
		copyUTF16(d.szInfo[:], text)
		procShellNotifyIconW.Call(nimModify, ptr(&d))
	})
}

func removeTray() {
	trayMu.Lock()
	defer trayMu.Unlock()
	if trayAdded {
		d := trayData()
		procShellNotifyIconW.Call(nimDelete, ptr(&d))
		trayAdded = false
	}
}

func showTrayMenu(hwnd uintptr) {
	m, _, _ := procCreatePopupMenu.Call()
	if m == 0 {
		return
	}
	defer procDestroyMenu.Call(m)
	paused := theNode.Store.Get().Paused
	procAppendMenuW.Call(m, mfString, menuOpen, ptr(utf16Ptr("Abrir Nemesis")))
	procAppendMenuW.Call(m, mfSeparator, 0, 0)
	pauseFlags := uintptr(mfString)
	if paused {
		pauseFlags |= mfChecked
	}
	procAppendMenuW.Call(m, pauseFlags, menuPause, ptr(utf16Ptr("Pausar troca entre máquinas\tCtrl+Alt+P")))
	procAppendMenuW.Call(m, mfString, menuReconnect, ptr(utf16Ptr("Reconectar\tCtrl+Alt+R")))
	procAppendMenuW.Call(m, mfSeparator, 0, 0)
	procAppendMenuW.Call(m, mfString, menuQuit, ptr(utf16Ptr("Sair")))
	pt := getCursorPos()
	procSetForegroundWindow.Call(hwnd)
	cmd, _, _ := procTrackPopupMenu.Call(m, tpmReturnCmd|tpmRightButton|tpmBottomAlign, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
	procPostMessageW.Call(hwnd, wmNull, 0, 0)
	switch cmd {
	case menuOpen:
		go openUI()
	case menuPause:
		go theNode.setPaused(!paused)
	case menuReconnect:
		go theNode.ReconnectAll()
	case menuQuit:
		exitApp()
	}
}

func exitApp() {
	quitApp()
	showCursor()
	removeTray()
	os.Exit(0)
}
