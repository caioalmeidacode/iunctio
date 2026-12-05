//go:build windows

package bridge

import (
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"nemesis/internal/layout"
)

var systemCursors = []uintptr{32512, 32513, 32514, 32515, 32516, 32642, 32643, 32644, 32645, 32646, 32648, 32649, 32650, 32651, 32671, 32672}

var cursorHidden atomic.Bool

func getCursorPos() layout.Point {
	var p layout.Point
	procGetCursorPos.Call(ptr(&p))
	return p
}

func setCursorPos(p layout.Point) {
	procSetCursorPos.Call(uintptr(p.X), uintptr(p.Y))
}

func hideCursor() {
	if cursorHidden.Swap(true) {
		return
	}
	and := make([]byte, 128)
	for i := range and {
		and[i] = 0xFF
	}
	xor := make([]byte, 128)
	for _, id := range systemCursors {
		c, _, _ := procCreateCursor.Call(moduleHandle(), 0, 0, 32, 32, ptr(&and[0]), ptr(&xor[0]))
		if c != 0 {
			procSetSystemCursor.Call(c, id)
		}
	}
}

func showCursor() {
	if cursorHidden.Swap(false) {
		restoreCursors()
	}
}

func restoreCursors() {
	procSystemParametersInfoW.Call(spiSetCursors, 0, 0, 0)
}

func sendMouse(in mouseInput) {
	in.typ = inputMouse
	in.extra = injectTag
	procSendInput.Call(1, ptr(&in), unsafe.Sizeof(in))
}

func injectMove(p layout.Point) {
	vx, vy := metric(smXVirtualScreen), metric(smYVirtualScreen)
	vw, vh := metric(smCxVirtualScreen), metric(smCyVirtualScreen)
	if vw <= 0 || vh <= 0 {
		setCursorPos(p)
		return
	}
	nx := (int64(p.X-vx)*65536 + int64(vw) - 1) / int64(vw)
	ny := (int64(p.Y-vy)*65536 + int64(vh) - 1) / int64(vh)
	sendMouse(mouseInput{dx: int32(nx), dy: int32(ny), flags: mouseeventfMove | mouseeventfAbsolute | mouseeventfVirtualDesk})
}

func injectRelative(dx, dy int32) {
	sendMouse(mouseInput{dx: dx, dy: dy, flags: mouseeventfMove})
}

func cursorCaptured() bool {
	ci := cursorInfo{cbSize: uint32(unsafe.Sizeof(cursorInfo{}))}
	if r, _, _ := procGetCursorInfo.Call(ptr(&ci)); r == 0 || ci.flags&cursorShowing != 0 {
		return false
	}
	var clip rect32
	if r, _, _ := procGetClipCursor.Call(ptr(&clip)); r != 0 {
		vx, vy := metric(smXVirtualScreen), metric(smYVirtualScreen)
		if clip != (rect32{vx, vy, vx + metric(smCxVirtualScreen), vy + metric(smCyVirtualScreen)}) {
			return true
		}
	}
	return foregroundFullscreen()
}

func foregroundFullscreen() bool {
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return false
	}
	if c := windowText(procGetClassNameW, hwnd); c == "Progman" || c == "WorkerW" || c == "Shell_TrayWnd" {
		return false
	}
	var wr rect32
	if r, _, _ := procGetWindowRect.Call(hwnd, ptr(&wr)); r == 0 {
		return false
	}
	mon, _, _ := procMonitorFromWindow.Call(hwnd, monitorDefaultNearest)
	mi := monitorInfo{cbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
	if r, _, _ := procGetMonitorInfoW.Call(mon, ptr(&mi)); r == 0 {
		return false
	}
	m := mi.monitor
	return wr.left <= m.left && wr.top <= m.top && wr.right >= m.right && wr.bottom >= m.bottom
}

func injectButton(btn byte, down bool) {
	var in mouseInput
	switch btn {
	case 0:
		in.flags = pick(down, mouseeventfLeftDown, mouseeventfLeftUp)
	case 1:
		in.flags = pick(down, mouseeventfRightDown, mouseeventfRightUp)
	case 2:
		in.flags = pick(down, mouseeventfMiddleDown, mouseeventfMiddleUp)
	case 3, 4:
		in.flags = pick(down, mouseeventfXDown, mouseeventfXUp)
		in.mouseData = uint32(btn - 2)
	default:
		return
	}
	sendMouse(in)
}

func pick(cond bool, a, b uint32) uint32 {
	if cond {
		return a
	}
	return b
}

func injectWheel(horizontal bool, delta int32) {
	sendMouse(mouseInput{mouseData: uint32(delta), flags: pick(horizontal, mouseeventfHWheel, mouseeventfWheel)})
}

func injectKey(vk, scan uint16, ext, up bool) {
	in := keyInput{typ: inputKeyboard, vk: vk, scan: scan, extra: injectTag}
	if scan != 0 && vk != vkPause && vk != vkNumLock {
		in.flags |= keyeventfScanCode
	}
	if ext {
		in.flags |= keyeventfExtended
	}
	if up {
		in.flags |= keyeventfKeyUp
	}
	procSendInput.Call(1, ptr(&in), unsafe.Sizeof(in))
}

func lockWorkstation() { procLockWorkStation.Call() }

func keepAwake() {
	procSetThreadExecutionState.Call(esSystemRequired | esDisplayRequired)
	sendMouse(mouseInput{flags: mouseeventfMove})
}

var monitorEnum struct {
	sync.Mutex
	cb   uintptr
	list []layout.Monitor
}

func enumMonitors() []layout.Monitor {
	monitorEnum.Lock()
	defer monitorEnum.Unlock()
	if monitorEnum.cb == 0 {
		monitorEnum.cb = syscall.NewCallback(func(hmon, hdc, rc, data uintptr) uintptr {
			mi := monitorInfo{cbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
			if ok, _, _ := procGetMonitorInfoW.Call(hmon, ptr(&mi)); ok != 0 {
				r := mi.monitor
				monitorEnum.list = append(monitorEnum.list, layout.Monitor{
					Rect:    layout.Rect{X: r.left, Y: r.top, W: r.right - r.left, H: r.bottom - r.top},
					Primary: mi.flags&1 != 0,
				})
			}
			return 1
		})
	}
	monitorEnum.list = nil
	procEnumDisplayMonitors.Call(0, 0, monitorEnum.cb, 0)
	if len(monitorEnum.list) == 0 {
		return []layout.Monitor{{Rect: layout.Rect{W: metric(0), H: metric(1)}, Primary: true}}
	}
	return append([]layout.Monitor(nil), monitorEnum.list...)
}
