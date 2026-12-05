//go:build windows

package bridge

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	createNoWindow           = 0x08000000
	processQueryLimitedInfo  = 0x1000
	tokenDuplicate           = 0x0002
	tokenQuery               = 0x0008
	tokenAssignPrimary       = 0x0001
	tokenAdjustDefault       = 0x0080
	tokenAdjustSessionID     = 0x0100
	securityImpersonation    = 2
	tokenPrimary             = 1
	createUnicodeEnvironment = 0x00000400
	windowTitle              = "Nemesis"
	browserClass             = "Chrome_WidgetWin_1"
)

var (
	instanceMutex uintptr
	findWindowCB  = syscall.NewCallback(findWindowProc)
	foundWindows  []uintptr
	findMu        sync.Mutex
)

func AcquireSingleInstance() bool {
	h, _, err := procCreateMutexW.Call(0, 0, ptr(utf16Ptr(`Local\NemesisAgent`)))
	if h == 0 {
		return true
	}
	instanceMutex = h
	return err != syscall.Errno(errorAlreadyExists)
}

func PrepareProcess() {
	procSetProcessDpiAwarenessContext.Call(^uintptr(3))
	adoptAppID()
	startWindowWatch()
	cur, _, _ := procGetCurrentProcess.Call()
	procSetPriorityClass.Call(cur, highPriorityClass)
	restoreCursors()
}

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
}

func isAdmin() bool {
	r, _, _ := procIsUserAnAdmin.Call()
	return r != 0
}

func windowText(proc interface {
	Call(...uintptr) (uintptr, uintptr, error)
}, hwnd uintptr) string {
	buf := make([]uint16, 256)
	n, _, _ := proc.Call(hwnd, ptr(&buf[0]), 256)
	return syscall.UTF16ToString(buf[:n])
}

func findWindowProc(hwnd, _ uintptr) uintptr {
	if v, _, _ := procIsWindowVisible.Call(hwnd); v == 0 {
		return 1
	}
	if windowText(procGetClassNameW, hwnd) == browserClass && windowText(procGetWindowTextW, hwnd) == windowTitle {
		foundWindows = append(foundWindows, hwnd)
	}
	return 1
}

func appWindows() []uintptr {
	findMu.Lock()
	defer findMu.Unlock()
	foundWindows = nil
	procEnumWindows.Call(findWindowCB, 0)
	return append([]uintptr(nil), foundWindows...)
}

func focusExisting() bool {
	ws := appWindows()
	if len(ws) == 0 {
		return false
	}
	if min, _, _ := procIsIconic.Call(ws[0]); min != 0 {
		procShowWindow.Call(ws[0], swRestore)
	}
	procSetForegroundWindow.Call(ws[0])
	return true
}

func findAppBrowser() string {
	var cands []string
	for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles", "LocalAppData"} {
		if base := os.Getenv(env); base != "" {
			cands = append(cands, filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe"))
		}
	}
	for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LocalAppData"} {
		if base := os.Getenv(env); base != "" {
			cands = append(cands,
				filepath.Join(base, "Google", "Chrome", "Application", "chrome.exe"),
				filepath.Join(base, "BraveSoftware", "Brave-Browser", "Application", "brave.exe"))
		}
	}
	for _, c := range cands {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

func quoteArg(s string) string {
	if !strings.ContainsAny(s, " \t\"") {
		return s
	}
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}

func OpenWindow(root, url string) {
	if focusExisting() {
		return
	}
	browser := findAppBrowser()
	if browser == "" {
		runUnelevated(`rundll32.exe url.dll,FileProtocolHandler ` + url)
		return
	}
	args := []string{
		browser,
		"--app=" + url,
		"--user-data-dir=" + filepath.Join(root, "webview"),
		"--window-size=1180,800",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-features=Translate,msEdgeSidebarV2,msHubApps,msUndersideButton",
		"--disable-sync",
		"--disable-extensions",
	}
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = quoteArg(a)
	}
	if !runUnelevated(strings.Join(quoted, " ")) {
		exec.Command(browser, args[1:]...).Start()
	}
	startWindowWatch()
}

func runUnelevated(cmdline string) bool {
	shell, _, _ := procGetShellWindow.Call()
	if shell == 0 {
		return false
	}
	var pid uint32
	procGetWindowThreadProcessId.Call(shell, ptr(&pid))
	proc, _, _ := procOpenProcess.Call(processQueryLimitedInfo, 0, uintptr(pid))
	if proc == 0 {
		return false
	}
	defer procCloseHandle.Call(proc)
	var tok uintptr
	if r, _, _ := procOpenProcessToken.Call(proc, tokenDuplicate, ptr(&tok)); r == 0 {
		return false
	}
	defer procCloseHandle.Call(tok)
	var primary uintptr
	access := uintptr(tokenQuery | tokenAssignPrimary | tokenDuplicate | tokenAdjustDefault | tokenAdjustSessionID)
	if r, _, _ := procDuplicateTokenEx.Call(tok, access, 0, securityImpersonation, tokenPrimary, ptr(&primary)); r == 0 {
		return false
	}
	defer procCloseHandle.Call(primary)
	si := startupInfoW{}
	si.cb = uint32(unsafe.Sizeof(si))
	var pi processInformation
	cl, _ := syscall.UTF16FromString(cmdline)
	r, _, _ := procCreateProcessWithTokenW.Call(primary, 0, 0, ptr(&cl[0]), createUnicodeEnvironment, 0, 0, ptr(&si), ptr(&pi))
	if r == 0 {
		return false
	}
	procCloseHandle.Call(pi.thread)
	procCloseHandle.Call(pi.process)
	return true
}

var windowWatch sync.Once

func startWindowWatch() { windowWatch.Do(func() { go fixWindowIcons() }) }

func fixWindowIcons() {
	big := appIcon(uintptr(metric(smCxIcon)), uintptr(metric(smCyIcon)))
	small := appIcon(uintptr(metric(smCxSmIcon)), uintptr(metric(smCySmIcon)))
	for i := 0; ; i++ {
		for _, hwnd := range appWindows() {
			tagWindow(hwnd)
			if big == 0 {
				continue
			}
			if cur, _, _ := procSendMessageW.Call(hwnd, wmGetIcon, iconBig, 0); cur != big {
				procSendMessageW.Call(hwnd, wmSetIcon, iconBig, big)
				procSendMessageW.Call(hwnd, wmSetIcon, iconSmall, small)
			}
		}
		if i < 100 {
			time.Sleep(50 * time.Millisecond)
		} else {
			time.Sleep(time.Second)
		}
	}
}

func Fatal(msg string) {
	procMessageBoxW.Call(0, ptr(utf16Ptr(msg)), ptr(utf16Ptr("Nemesis")), 0x10)
	os.Exit(1)
}
