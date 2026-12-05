//go:build windows

package bridge

import (
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	appUserModelID = "caioalmeidacode.Nemesis"
	appDisplayName = "Nemesis"
)

type propKey struct {
	fmtid [16]byte
	pid   uint32
}

type propVariant struct {
	vt       uint16
	reserved [3]uint16
	val      unsafe.Pointer
	pad      uintptr
}

const vtLPWStr = 31

var (
	appIDShell32                    = syscall.NewLazyDLL("shell32.dll")
	appIDOle32                      = syscall.NewLazyDLL("ole32.dll")
	procSHGetPropertyStoreForWindow = appIDShell32.NewProc("SHGetPropertyStoreForWindow")
	procSetProcessAppID             = appIDShell32.NewProc("SetCurrentProcessExplicitAppUserModelID")
	procAppIDTaskMemFree            = appIDOle32.NewProc("CoTaskMemFree")
	iidPropertyStore                = [16]byte{0xEB, 0x8E, 0x6D, 0x88, 0xF2, 0x8C, 0x46, 0x44, 0x8D, 0x02, 0xCD, 0xBA, 0x1D, 0xBD, 0xCF, 0x99}
	appModelFmtID                   = [16]byte{0x55, 0x28, 0x4C, 0x9F, 0x79, 0x9F, 0x39, 0x4B, 0xA8, 0xD0, 0xE1, 0xD4, 0x2D, 0xE1, 0xD5, 0xF3}
	keyRelaunchCommand              = propKey{appModelFmtID, 2}
	keyRelaunchIcon                 = propKey{appModelFmtID, 3}
	keyRelaunchName                 = propKey{appModelFmtID, 4}
	keyAppID                        = propKey{appModelFmtID, 5}
)

func adoptAppID() {
	s, err := syscall.UTF16PtrFromString(appUserModelID)
	if err != nil {
		return
	}
	procSetProcessAppID.Call(uintptr(unsafe.Pointer(s)))
	runtime.KeepAlive(s)
}

//go:uintptrescapes
func storeCall(obj unsafe.Pointer, idx int, args ...uintptr) uintptr {
	vtbl := *(*unsafe.Pointer)(obj)
	fn := *(*uintptr)(unsafe.Add(vtbl, uintptr(idx)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{uintptr(obj)}, args...)...)
	return r
}

func storedAppID(store unsafe.Pointer) string {
	var pv propVariant
	if storeCall(store, 5, uintptr(unsafe.Pointer(&keyAppID)), uintptr(unsafe.Pointer(&pv))) != 0 || pv.val == nil {
		return ""
	}
	defer procAppIDTaskMemFree.Call(uintptr(pv.val))
	if pv.vt != vtLPWStr {
		return ""
	}
	var buf []uint16
	for i := uintptr(0); ; i += 2 {
		c := *(*uint16)(unsafe.Add(pv.val, i))
		if c == 0 || len(buf) > 512 {
			break
		}
		buf = append(buf, c)
	}
	return syscall.UTF16ToString(buf)
}

func setStoreString(store unsafe.Pointer, key *propKey, value string) {
	s, err := syscall.UTF16PtrFromString(value)
	if err != nil {
		return
	}
	pv := propVariant{vt: vtLPWStr, val: unsafe.Pointer(s)}
	storeCall(store, 6, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&pv)))
	runtime.KeepAlive(s)
}

func tagWindow(hwnd uintptr) {
	var store unsafe.Pointer
	if r, _, _ := procSHGetPropertyStoreForWindow.Call(hwnd, uintptr(unsafe.Pointer(&iidPropertyStore)), uintptr(unsafe.Pointer(&store))); r != 0 || store == nil {
		return
	}
	defer storeCall(store, 2)
	if storedAppID(store) == appUserModelID {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	setStoreString(store, &keyRelaunchCommand, `"`+exe+`"`)
	setStoreString(store, &keyRelaunchIcon, exe+",0")
	setStoreString(store, &keyRelaunchName, appDisplayName)
	setStoreString(store, &keyAppID, appUserModelID)
	storeCall(store, 7)
}
