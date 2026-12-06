//go:build windows

package bridge

import (
	"bufio"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"nemesis/internal/layout"
)

const (
	inputTaskName = "Nemesis Input"
	frameSize     = 12

	opMove     = 1
	opRelative = 2
	opButton   = 3
	opWheel    = 4
	opKey      = 5

	tokenAllAccess     = 0xF01FF
	maximumAllowed     = 0x02000000
	tokenSessionID     = 12
	genericAll         = 0x10000000
	uoiName            = 2
	synchronize        = 0x00100000
	waitTimeout        = 0x102
	noConsoleSession   = 0xFFFFFFFF
	helperWriteTimeout = 200 * time.Millisecond
)

var (
	procWTSGetActiveConsoleSessionId = kernel32.NewProc("WTSGetActiveConsoleSessionId")
	procSetTokenInformation          = advapi32.NewProc("SetTokenInformation")
	procOpenInputDesktop             = user32.NewProc("OpenInputDesktop")
	procSetThreadDesktop             = user32.NewProc("SetThreadDesktop")
	procCloseDesktop                 = user32.NewProc("CloseDesktop")
	procGetUserObjectInformationW    = user32.NewProc("GetUserObjectInformationW")
	procLookupPrivilegeValueW        = advapi32.NewProc("LookupPrivilegeValueW")
	procAdjustTokenPrivileges        = advapi32.NewProc("AdjustTokenPrivileges")
)

type tokenPrivilege struct {
	count      uint32
	luid       [2]uint32
	attributes uint32
}

func enablePrivileges(names ...string) {
	self, _ := syscall.GetCurrentProcess()
	var tok syscall.Token
	if err := syscall.OpenProcessToken(self, tokenAllAccess, &tok); err != nil {
		return
	}
	defer tok.Close()
	for _, n := range names {
		tp := tokenPrivilege{count: 1, attributes: 2}
		if r, _, _ := procLookupPrivilegeValueW.Call(0, uintptr(unsafe.Pointer(utf16Ptr(n))), ptr(&tp.luid)); r == 0 {
			continue
		}
		procAdjustTokenPrivileges.Call(uintptr(tok), 0, ptr(&tp), 0, 0, 0)
	}
}

type helperInfo struct {
	Port int    `json:"port"`
	Key  string `json:"key"`
}

var helper struct {
	sync.Mutex
	conn net.Conn
}

var helperActive atomic.Bool

func secureInputActive() bool { return helperActive.Load() }

func helperDir() string {
	pd := os.Getenv("ProgramData")
	if pd == "" {
		pd = `C:\ProgramData`
	}
	return filepath.Join(pd, "Nemesis")
}

func helperFrame(op, flags byte, code uint16, x, y int32) []byte {
	b := make([]byte, frameSize)
	b[0], b[1] = op, flags
	binary.LittleEndian.PutUint16(b[2:], code)
	binary.LittleEndian.PutUint32(b[4:], uint32(x))
	binary.LittleEndian.PutUint32(b[8:], uint32(y))
	return b
}

func viaHelper(b []byte) bool {
	helper.Lock()
	defer helper.Unlock()
	if helper.conn == nil {
		return false
	}
	helper.conn.SetWriteDeadline(time.Now().Add(helperWriteTimeout))
	if _, err := helper.conn.Write(b); err != nil {
		helper.conn.Close()
		helper.conn = nil
		helperActive.Store(false)
		return false
	}
	return true
}

func injectMove(p layout.Point) {
	if !viaHelper(helperFrame(opMove, 0, 0, p.X, p.Y)) {
		localMove(p)
	}
}

func injectRelative(dx, dy int32) {
	if !viaHelper(helperFrame(opRelative, 0, 0, dx, dy)) {
		localRelative(dx, dy)
	}
}

func injectButton(btn byte, down bool) {
	if !viaHelper(helperFrame(opButton, boolByte(down), uint16(btn), 0, 0)) {
		localButton(btn, down)
	}
}

func injectWheel(horizontal bool, delta int32) {
	if !viaHelper(helperFrame(opWheel, boolByte(horizontal), 0, delta, 0)) {
		localWheel(horizontal, delta)
	}
}

func injectKey(vk, scan uint16, ext, up bool) {
	var flags byte
	if ext {
		flags |= 1
	}
	if up {
		flags |= 2
	}
	if !viaHelper(helperFrame(opKey, flags, vk, int32(scan), 0)) {
		localKey(vk, scan, ext, up)
	}
}

func inputTaskXML(exe string) string {
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>Nemesis: mouse e teclado de outras máquinas na tela de bloqueio e nos avisos de administrador</Description></RegistrationInfo>
  <Triggers>
    <BootTrigger><Enabled>true</Enabled></BootTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>S-1-5-18</UserId>
      <RunLevel>HighestAvailable</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>true</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <IdleSettings><StopOnIdleEnd>false</StopOnIdleEnd><RestartOnIdle>false</RestartOnIdle></IdleSettings>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <RunOnlyIfIdle>false</RunOnlyIfIdle>
    <WakeToRun>false</WakeToRun>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>4</Priority>
    <RestartOnFailure><Interval>PT1M</Interval><Count>999</Count></RestartOnFailure>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>` + xmlEscape(exe) + `</Command>
      <Arguments>--system</Arguments>
      <WorkingDirectory>` + xmlEscape(filepath.Dir(exe)) + `</WorkingDirectory>
    </Exec>
  </Actions>
</Task>`
}

func startSecureInput(exe string) error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	kb := make([]byte, 32)
	rand.Read(kb)
	key := hex.EncodeToString(kb)
	dir := helperDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		ln.Close()
		return err
	}
	if out, err := runHidden("icacls", dir, "/inheritance:r", "/grant:r", "*S-1-5-18:(OI)(CI)F", "*S-1-5-32-544:(OI)(CI)F"); err != nil {
		ln.Close()
		return errors.New(strings.TrimSpace(out))
	}
	data, _ := json.Marshal(helperInfo{Port: ln.Addr().(*net.TCPAddr).Port, Key: key})
	if err := os.WriteFile(filepath.Join(dir, "input.json"), data, 0o600); err != nil {
		ln.Close()
		return err
	}
	go acceptHelpers(ln, key)
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("nemesis-input-%d.xml", os.Getpid()))
	if err := os.WriteFile(tmp, utf16File(inputTaskXML(exe)), 0o600); err != nil {
		return err
	}
	defer os.Remove(tmp)
	runHidden("schtasks", "/End", "/TN", inputTaskName)
	if out, err := runHidden("schtasks", "/Create", "/TN", inputTaskName, "/XML", tmp, "/F"); err != nil {
		return errors.New(strings.TrimSpace(out))
	}
	if out, err := runHidden("schtasks", "/Run", "/TN", inputTaskName); err != nil {
		return errors.New(strings.TrimSpace(out))
	}
	return nil
}

func acceptHelpers(ln net.Listener, key string) {
	for {
		c, err := ln.Accept()
		if err != nil {
			time.Sleep(time.Second)
			continue
		}
		go func(c net.Conn) {
			c.SetReadDeadline(time.Now().Add(5 * time.Second))
			line, err := bufio.NewReaderSize(c, 128).ReadString('\n')
			if err != nil || subtle.ConstantTimeCompare([]byte(strings.TrimSpace(line)), []byte(key)) != 1 {
				c.Close()
				return
			}
			c.SetReadDeadline(time.Time{})
			helper.Lock()
			if helper.conn != nil {
				helper.conn.Close()
			}
			helper.conn = c
			helperActive.Store(true)
			helper.Unlock()
			io.Copy(io.Discard, c)
			helper.Lock()
			if helper.conn == c {
				helper.conn = nil
				helperActive.Store(false)
			}
			helper.Unlock()
			c.Close()
		}(c)
	}
}

func RunHelperMode(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "--system":
		runLauncher()
		return true
	case "--input-helper":
		ppid := 0
		if len(args) > 1 {
			ppid, _ = strconv.Atoi(args[1])
		}
		runInputHelper(ppid)
		return true
	}
	return false
}

func runLauncher() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	enablePrivileges("SeTcbPrivilege", "SeAssignPrimaryTokenPrivilege", "SeIncreaseQuotaPrivilege")
	var child syscall.Handle
	session := uint32(noConsoleSession)
	for {
		sid, _, _ := procWTSGetActiveConsoleSessionId.Call()
		alive := false
		if child != 0 {
			r, _ := syscall.WaitForSingleObject(child, 0)
			alive = r == waitTimeout
		}
		if uint32(sid) != noConsoleSession && (!alive || uint32(sid) != session) {
			if child != 0 {
				if alive {
					syscall.TerminateProcess(child, 0)
				}
				syscall.CloseHandle(child)
				child = 0
			}
			if h, err := spawnInSession(exe, uint32(sid), fmt.Sprintf(`"%s" --input-helper %d`, exe, os.Getpid())); err == nil {
				child, session = h, uint32(sid)
			}
		}
		time.Sleep(2 * time.Second)
	}
}

func spawnInSession(exe string, session uint32, cmdline string) (syscall.Handle, error) {
	self, _ := syscall.GetCurrentProcess()
	var tok syscall.Token
	if err := syscall.OpenProcessToken(self, tokenAllAccess, &tok); err != nil {
		return 0, err
	}
	defer tok.Close()
	var dup syscall.Token
	if r, _, err := procDuplicateTokenEx.Call(uintptr(tok), maximumAllowed, 0, securityImpersonation, tokenPrimary, ptr(&dup)); r == 0 {
		return 0, err
	}
	defer dup.Close()
	if r, _, err := procSetTokenInformation.Call(uintptr(dup), tokenSessionID, ptr(&session), 4); r == 0 {
		return 0, err
	}
	si := syscall.StartupInfo{Desktop: utf16Ptr(`winsta0\default`)}
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi syscall.ProcessInformation
	cl, err := syscall.UTF16PtrFromString(cmdline)
	if err != nil {
		return 0, err
	}
	if err := syscall.CreateProcessAsUser(dup, nil, cl, nil, nil, false, createNoWindow, nil, utf16Ptr(filepath.Dir(exe)), &si, &pi); err != nil {
		return 0, err
	}
	syscall.CloseHandle(pi.Thread)
	return pi.Process, nil
}

func runInputHelper(ppid int) {
	procSetProcessDpiAwarenessContext.Call(^uintptr(3))
	go func() {
		h, _, _ := procOpenProcess.Call(synchronize, 0, uintptr(ppid))
		if h != 0 {
			syscall.WaitForSingleObject(syscall.Handle(h), syscall.INFINITE)
		}
		os.Exit(0)
	}()
	runtime.LockOSThread()
	var d inputDesktop
	wait := time.Second
	for {
		if serveController(&d) {
			wait = time.Second
		}
		time.Sleep(wait)
		wait = min(wait*2, 5*time.Second)
	}
}

func serveController(d *inputDesktop) bool {
	data, err := os.ReadFile(filepath.Join(helperDir(), "input.json"))
	if err != nil {
		return false
	}
	var info helperInfo
	if json.Unmarshal(data, &info) != nil || info.Port == 0 {
		return false
	}
	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", info.Port), 2*time.Second)
	if err != nil {
		return false
	}
	defer c.Close()
	if _, err := c.Write([]byte(info.Key + "\n")); err != nil {
		return false
	}
	r := bufio.NewReaderSize(c, 64*frameSize)
	b := make([]byte, frameSize)
	for {
		if _, err := io.ReadFull(r, b); err != nil {
			return true
		}
		d.follow()
		applyFrame(b)
	}
}

func applyFrame(b []byte) {
	flags, code := b[1], binary.LittleEndian.Uint16(b[2:])
	x, y := int32(binary.LittleEndian.Uint32(b[4:])), int32(binary.LittleEndian.Uint32(b[8:]))
	switch b[0] {
	case opMove:
		localMove(layout.Point{X: x, Y: y})
	case opRelative:
		localRelative(x, y)
	case opButton:
		localButton(byte(code), flags == 1)
	case opWheel:
		localWheel(flags == 1, x)
	case opKey:
		localKey(code, uint16(x), flags&1 != 0, flags&2 != 0)
	}
}

type inputDesktop struct {
	handle  uintptr
	name    string
	checked time.Time
}

func (d *inputDesktop) follow() {
	if time.Since(d.checked) < 40*time.Millisecond {
		return
	}
	d.checked = time.Now()
	h, _, _ := procOpenInputDesktop.Call(0, 0, genericAll)
	if h == 0 {
		return
	}
	name := desktopName(h)
	if name == d.name && d.handle != 0 {
		procCloseDesktop.Call(h)
		return
	}
	if r, _, _ := procSetThreadDesktop.Call(h); r == 0 {
		procCloseDesktop.Call(h)
		return
	}
	if d.handle != 0 {
		procCloseDesktop.Call(d.handle)
	}
	d.handle, d.name = h, name
}

func desktopName(h uintptr) string {
	buf := make([]uint16, 128)
	var need uint32
	if r, _, _ := procGetUserObjectInformationW.Call(h, uoiName, ptr(&buf[0]), uintptr(len(buf)*2), ptr(&need)); r == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}
