//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
)

var cursor struct {
	sync.Mutex
	p Point
}

func acquireSingleInstance() bool { return true }
func prepareProcess()             {}
func integrateSystem(*Store)      {}
func isAdmin() bool               { return os.Geteuid() == 0 }
func autostartActive() bool       { return false }
func setAutostart(bool) error     { return nil }

func enumMonitors() []Monitor {
	return []Monitor{{Rect: Rect{W: 1920, H: 1080}, Primary: true}}
}

func getCursorPos() Point {
	cursor.Lock()
	defer cursor.Unlock()
	return cursor.p
}

func setCursorPos(p Point) {
	cursor.Lock()
	cursor.p = p
	cursor.Unlock()
}

func hideCursor()                          {}
func showCursor()                          {}
func injectMove(p Point)                   { setCursorPos(p) }
func injectButton(byte, bool)              {}
func injectWheel(bool, int32)              {}
func injectKey(uint16, uint16, bool, bool) {}
func lockWorkstation()                     {}
func keepAwake()                           {}
func setClipboardText(string)              {}
func setClipboardImage([]byte)             {}
func setClipboardFiles([]string)           {}
func notify(title, text string)            { fmt.Println(title + ": " + text) }
func updateTray(string)                    {}

func downloadsDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Downloads")
}

func openWindow(root, url string) {
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	exec.Command(opener, url).Start()
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	os.Exit(1)
}

func runPlatform(n *Node, open, quit func()) {
	fmt.Println("Iunctio rodando; a captura de entrada só existe no Windows.")
	select {}
}
