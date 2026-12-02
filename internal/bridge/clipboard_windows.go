//go:build windows

package bridge

import (
	"encoding/binary"
	"syscall"
	"time"
	"unsafe"
)

func openClipboard() bool {
	h := shellHwnd.Load()
	for i := 0; i < 10; i++ {
		if r, _, _ := procOpenClipboard.Call(h); r != 0 {
			return true
		}
		time.Sleep(25 * time.Millisecond)
	}
	return false
}

func clipboardSeq() uint32 {
	s, _, _ := procGetClipboardSequenceNumber.Call()
	return uint32(s)
}

func globalBytes(h uintptr) []byte {
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		return nil
	}
	defer procGlobalUnlock.Call(h)
	size, _, _ := procGlobalSize.Call(h)
	if size == 0 || size > maxBlob {
		return nil
	}
	return append([]byte(nil), unsafe.Slice((*byte)(unsafe.Pointer(p)), size)...)
}

func available(format uintptr) bool {
	r, _, _ := procIsClipboardFormatAvailable.Call(format)
	return r != 0
}

func readLocalClipboard() {
	if clipboardSeq() == ignoreClip.Load() {
		return
	}
	if !openClipboard() {
		return
	}
	var files []string
	var text string
	var dib []byte
	switch {
	case available(cfHDROP):
		if h, _, _ := procGetClipboardData.Call(cfHDROP); h != 0 {
			count, _, _ := procDragQueryFileW.Call(h, 0xFFFFFFFF, 0, 0)
			for i := uintptr(0); i < count; i++ {
				n, _, _ := procDragQueryFileW.Call(h, i, 0, 0)
				buf := make([]uint16, n+1)
				procDragQueryFileW.Call(h, i, ptr(&buf[0]), n+1)
				files = append(files, syscall.UTF16ToString(buf))
			}
		}
	case available(cfUnicodeText):
		if h, _, _ := procGetClipboardData.Call(cfUnicodeText); h != 0 {
			b := globalBytes(h)
			u := unsafe.Slice((*uint16)(unsafe.Pointer(unsafe.SliceData(b))), len(b)/2)
			text = syscall.UTF16ToString(u)
		}
	case available(cfDIB):
		if h, _, _ := procGetClipboardData.Call(cfDIB); h != 0 {
			dib = globalBytes(h)
		}
	}
	procCloseClipboard.Call()
	switch {
	case len(files) > 0:
		go theNode.clip.localFiles(files)
	case text != "":
		go theNode.clip.localText(text)
	case len(dib) > 0:
		go theNode.clip.localImage(dib)
	}
}

func writeClipboard(format uintptr, data []byte) {
	onUI(func() {
		mem, _, _ := procGlobalAlloc.Call(gmemMoveable, uintptr(len(data)))
		if mem == 0 {
			return
		}
		p, _, _ := procGlobalLock.Call(mem)
		if p == 0 {
			procGlobalFree.Call(mem)
			return
		}
		copy(unsafe.Slice((*byte)(unsafe.Pointer(p)), len(data)), data)
		procGlobalUnlock.Call(mem)
		if !openClipboard() {
			procGlobalFree.Call(mem)
			return
		}
		procEmptyClipboard.Call()
		if r, _, _ := procSetClipboardData.Call(format, mem); r == 0 {
			procGlobalFree.Call(mem)
		}
		procCloseClipboard.Call()
		ignoreClip.Store(clipboardSeq())
	})
}

func utf16Bytes(s string) []byte {
	u, _ := syscall.UTF16FromString(s)
	b := make([]byte, len(u)*2)
	for i, v := range u {
		binary.LittleEndian.PutUint16(b[i*2:], v)
	}
	return b
}

func setClipboardText(s string) { writeClipboard(cfUnicodeText, utf16Bytes(s)) }

func setClipboardImage(dib []byte) { writeClipboard(cfDIB, dib) }

func setClipboardFiles(paths []string) {
	b := make([]byte, 20)
	binary.LittleEndian.PutUint32(b[0:], 20)
	binary.LittleEndian.PutUint32(b[16:], 1)
	for _, p := range paths {
		b = append(b, utf16Bytes(p)...)
	}
	b = append(b, 0, 0)
	writeClipboard(cfHDROP, b)
}
