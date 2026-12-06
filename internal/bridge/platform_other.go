//go:build !windows

package bridge

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sync"

	"nemesis/internal/layout"
	"nemesis/internal/store"
)

var cursor struct {
	sync.Mutex
	p layout.Point
}

func AcquireSingleInstance() bool { return true }

func PrepareProcess() {}

func IntegrateSystem(*store.Store) {}

func isAdmin() bool { return os.Geteuid() == 0 }

func autostartActive() bool { return false }

func SetAutostart(bool) error { return nil }

func SetRemoteUAC(bool) error { return nil }

func RunHelperMode([]string) bool { return false }

func secureInputActive() bool { return false }

func enumMonitors() []layout.Monitor {
	return []layout.Monitor{{Rect: layout.Rect{W: 1920, H: 1080}, Primary: true}}
}

func getCursorPos() layout.Point {
	cursor.Lock()
	defer cursor.Unlock()
	return cursor.p
}

func setCursorPos(p layout.Point) {
	cursor.Lock()
	cursor.p = p
	cursor.Unlock()
}

func hideCursor() {}

func showCursor() {}

func injectMove(p layout.Point) { setCursorPos(p) }

func injectRelative(int32, int32) {}

func cursorCaptured() bool { return false }

func injectButton(byte, bool) {}

func injectWheel(bool, int32) {}

func injectKey(uint16, uint16, bool, bool) {}

func lockWorkstation() {}

func keepAwake() {}

func setClipboardText(string) {}

func setClipboardImage([]byte) {}

func setClipboardFiles([]string) {}

func notify(title, text string) { fmt.Println(title + ": " + text) }

func updateTray(string) {}

func OpenWindow(root, url string) {
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	exec.Command(opener, url).Start()
}

func Fatal(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	os.Exit(1)
}

func RunPlatform(n *Node, open, quit func()) {
	fmt.Println("Nemesis rodando; a captura de entrada só existe no Windows.")
	select {}
}
