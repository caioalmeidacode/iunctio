//go:build windows

package bridge

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"sync/atomic"
	"unicode/utf16"

	"nemesis/internal/store"
)

const (
	taskName   = "Nemesis"
	legacyName = "Iunctio"
)

var autostartOn atomic.Bool

func autostartActive() bool { return autostartOn.Load() }

func runHidden(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

func taskXML(exe, account string) string {
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>Nemesis: teclado e mouse compartilhados entre computadores</Description></RegistrationInfo>
  <Triggers>
    <LogonTrigger><Enabled>true</Enabled><UserId>` + xmlEscape(account) + `</UserId></LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>` + xmlEscape(account) + `</UserId>
      <LogonType>InteractiveToken</LogonType>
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
      <Arguments>--background</Arguments>
      <WorkingDirectory>` + xmlEscape(filepath.Dir(exe)) + `</WorkingDirectory>
    </Exec>
  </Actions>
</Task>`
}

func utf16File(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 2+len(u)*2)
	b[0], b[1] = 0xFF, 0xFE
	for i, v := range u {
		binary.LittleEndian.PutUint16(b[2+i*2:], v)
	}
	return b
}

func SetAutostart(on bool) error {
	if !on {
		out, err := runHidden("schtasks", "/Delete", "/TN", taskName, "/F")
		if err != nil && taskExists() {
			return errors.New(strings.TrimSpace(out))
		}
		autostartOn.Store(false)
		return nil
	}
	if !isAdmin() {
		return errors.New("o Nemesis precisa estar aberto como administrador")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	u, err := user.Current()
	if err != nil {
		return err
	}
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("nemesis-task-%d.xml", os.Getpid()))
	if err := os.WriteFile(tmp, utf16File(taskXML(exe, u.Username)), 0o600); err != nil {
		return err
	}
	defer os.Remove(tmp)
	if out, err := runHidden("schtasks", "/Create", "/TN", taskName, "/XML", tmp, "/F"); err != nil {
		return errors.New(strings.TrimSpace(out))
	}
	autostartOn.Store(true)
	return nil
}

func taskExists() bool {
	_, err := runHidden("schtasks", "/Query", "/TN", taskName)
	return err == nil
}

const secureDesktopKey = `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System`

// SetRemoteUAC moves UAC elevation prompts off the secure desktop (on=true) so
// that injected mouse and keyboard from the controlling machine can accept them,
// or restores the secure desktop (on=false). It needs administrator rights.
// It does not touch Ctrl+Alt+Del or the lock screen, which stay unreachable.
func SetRemoteUAC(on bool) error {
	if !isAdmin() {
		return errors.New("o Nemesis precisa estar aberto como administrador")
	}
	value := "1"
	if on {
		value = "0"
	}
	if out, err := runHidden("reg", "add", secureDesktopKey, "/v", "PromptOnSecureDesktop",
		"/t", "REG_DWORD", "/d", value, "/f"); err != nil {
		return errors.New(strings.TrimSpace(out))
	}
	return nil
}

func ensureFirewall(st *store.Store, exe string) {
	if st.Get().FirewallFor == exe {
		return
	}
	runHidden("netsh", "advfirewall", "firewall", "delete", "rule", "name="+taskName)
	_, err1 := runHidden("netsh", "advfirewall", "firewall", "add", "rule", "name="+taskName, "dir=in", "action=allow",
		"program="+exe, "enable=yes", "profile=any")
	_, err2 := runHidden("netsh", "advfirewall", "firewall", "add", "rule", "name="+taskName, "dir=in", "action=allow",
		"protocol=UDP", fmt.Sprintf("localport=%d", udpPort), "enable=yes", "profile=any")
	if err1 == nil && err2 == nil {
		st.Update(func(s *store.Settings) { s.FirewallFor = exe })
	}
}

func IntegrateSystem(st *store.Store) {
	autostartOn.Store(taskExists())
	if !isAdmin() {
		notify("Nemesis sem permissão de administrador", "Abra o Nemesis como administrador para controlar janelas elevadas e iniciar com o Windows.")
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if _, err := runHidden("schtasks", "/Query", "/TN", legacyName); err == nil {
		runHidden("schtasks", "/Delete", "/TN", legacyName, "/F")
	}
	runHidden("netsh", "advfirewall", "firewall", "delete", "rule", "name="+legacyName)
	ensureFirewall(st, exe)
	if err := startSecureInput(exe); err != nil {
		notify("Tela de bloqueio e avisos do UAC", "Não foi possível preparar o controle seguro: "+err.Error())
	}
	if st.Get().RemoteUAC {
		if err := SetRemoteUAC(true); err != nil {
			notify("Prompts de administrador remotos", "Não foi possível ajustar o controle de conta de usuário: "+err.Error())
		}
	}
	if st.Get().Autostart {
		if err := SetAutostart(true); err != nil {
			notify("Inicialização com o Windows", "Não foi possível registrar a tarefa: "+err.Error())
		}
	}
}
