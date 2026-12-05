//go:build windows

package bridge

import (
	"encoding/binary"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var (
	ole32                = syscall.NewLazyDLL("ole32.dll")
	procCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	procCoUninitialize   = ole32.NewProc("CoUninitialize")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procCoTaskMemFree    = ole32.NewProc("CoTaskMemFree")
)

type comGUID struct {
	a uint32
	b uint16
	c uint16
	d [8]byte
}

func guid(s string) comGUID {
	var g comGUID
	var d [8]byte
	n, _ := fmtSscan(s, &g.a, &g.b, &g.c, &d)
	_ = n
	g.d = d
	return g
}

// fmtSscan parses "AAAAAAAA-BBBB-CCCC-DDDD-EEEEEEEEEEEE" into the GUID fields.
func fmtSscan(s string, a *uint32, b, c *uint16, d *[8]byte) (int, error) {
	hex := func(lo, hi int) uint64 {
		var v uint64
		for i := lo; i < hi; i++ {
			ch := s[i]
			var n byte
			switch {
			case ch >= '0' && ch <= '9':
				n = ch - '0'
			case ch >= 'a' && ch <= 'f':
				n = ch - 'a' + 10
			case ch >= 'A' && ch <= 'F':
				n = ch - 'A' + 10
			}
			v = v<<4 | uint64(n)
		}
		return v
	}
	*a = uint32(hex(0, 8))
	*b = uint16(hex(9, 13))
	*c = uint16(hex(14, 18))
	d[0] = byte(hex(19, 21))
	d[1] = byte(hex(21, 23))
	for i := 0; i < 6; i++ {
		d[2+i] = byte(hex(24+i*2, 26+i*2))
	}
	return 11, nil
}

var (
	clsidEnumerator = guid("BCDE0395-E52F-467C-8E3D-C4579291692E")
	iidEnumerator   = guid("A95664D2-9614-4F35-A746-DE8DB63617E6")
	iidAudioClient  = guid("1CB9AD4C-DBFA-4C32-B178-C2F568A703B2")
	iidCapture      = guid("C8ADBD64-E71E-48A0-A4DE-185C395CD317")
	iidRender       = guid("F294ACFC-3146-4483-A7BF-ADDCA7C260E2")
	iidEndpointVol  = guid("5CDF2C82-841E-4546-9722-0CF74078229A")
)

const (
	clsctxAll       = 0x17
	coinitApartment = 0x2
	renderFlow      = 0
	consoleRole     = 0
	shareModeShared = 0
	loopbackFlag    = 0x00020000
	bufferEmptyFlag = 0x1
	refPer100ns     = 2_000_000 // 200 ms
	waveFormatPCM   = 1
	waveFormatFloat = 3
	waveFormatExt   = 0xFFFE
)

// vtable call: method index into the COM object's vtable.
func call(obj uintptr, idx int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Pointer(vtbl + uintptr(idx)*unsafe.Sizeof(uintptr(0))))
	all := append([]uintptr{obj}, args...)
	r, _, _ := syscall.SyscallN(fn, all...)
	return r
}

func release(obj uintptr) {
	if obj != 0 {
		call(obj, 2)
	}
}

func coInit() bool {
	r, _, _ := procCoInitializeEx.Call(0, coinitApartment)
	return r == 0 || r == 0x80010106 // S_OK or RPC_E_CHANGED_MODE
}

func defaultEndpoint() (uintptr, error) {
	var en uintptr
	r, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidEnumerator)), 0, clsctxAll,
		uintptr(unsafe.Pointer(&iidEnumerator)), uintptr(unsafe.Pointer(&en)))
	if r != 0 || en == 0 {
		return 0, errNoAudio
	}
	defer release(en)
	var dev uintptr
	// IMMDeviceEnumerator::GetDefaultAudioEndpoint (index 4)
	if call(en, 4, renderFlow, consoleRole, uintptr(unsafe.Pointer(&dev))) != 0 || dev == 0 {
		return 0, errNoAudio
	}
	return dev, nil
}

func parseFormat(p uintptr) pcmFormat {
	b := unsafe.Slice((*byte)(unsafe.Pointer(p)), 18)
	tag := binary.LittleEndian.Uint16(b[0:])
	f := pcmFormat{
		channels: int(binary.LittleEndian.Uint16(b[2:])),
		rate:     int(binary.LittleEndian.Uint32(b[4:])),
		bits:     int(binary.LittleEndian.Uint16(b[14:])),
	}
	if tag == waveFormatExt {
		ext := unsafe.Slice((*byte)(unsafe.Pointer(p)), 40)
		tag = binary.LittleEndian.Uint16(ext[24:]) // SubFormat first 2 bytes
	}
	f.float = tag == waveFormatFloat
	return f
}

func activateClient(dev uintptr) (uintptr, pcmFormat, uintptr, error) {
	var client uintptr
	// IMMDevice::Activate (index 3)
	if call(dev, 3, uintptr(unsafe.Pointer(&iidAudioClient)), clsctxAll, 0, uintptr(unsafe.Pointer(&client))) != 0 || client == 0 {
		return 0, pcmFormat{}, 0, errNoAudio
	}
	var pfmt uintptr
	// IAudioClient::GetMixFormat (index 8)
	if call(client, 8, uintptr(unsafe.Pointer(&pfmt))) != 0 || pfmt == 0 {
		release(client)
		return 0, pcmFormat{}, 0, errNoAudio
	}
	return client, parseFormat(pfmt), pfmt, nil
}

// ---- loopback capture ----

type audioCapture struct {
	stop0 atomic.Bool
	done  chan struct{}
}

func startAudioCapture(onFrame func([]int16)) (*audioCapture, error) {
	c := &audioCapture{done: make(chan struct{})}
	ready := make(chan error, 1)
	go c.run(onFrame, ready)
	if err := <-ready; err != nil {
		return nil, err
	}
	return c, nil
}

func (c *audioCapture) stop() {
	c.stop0.Store(true)
	<-c.done
}

func (c *audioCapture) run(onFrame func([]int16), ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(c.done)
	uninit := coInit()
	if uninit {
		defer procCoUninitialize.Call()
	}
	dev, err := defaultEndpoint()
	if err != nil {
		ready <- err
		return
	}
	defer release(dev)
	client, fmt, pfmt, err := activateClient(dev)
	if err != nil {
		ready <- err
		return
	}
	defer release(client)
	defer procCoTaskMemFree.Call(pfmt)
	// IAudioClient::Initialize (index 3), loopback, shared.
	if call(client, 3, shareModeShared, loopbackFlag, refPer100ns, 0, pfmt, 0) != 0 {
		ready <- errNoAudio
		return
	}
	var capture uintptr
	// IAudioClient::GetService (index 14)
	if call(client, 14, uintptr(unsafe.Pointer(&iidCapture)), uintptr(unsafe.Pointer(&capture))) != 0 || capture == 0 {
		ready <- errNoAudio
		return
	}
	defer release(capture)
	if call(client, 10) != 0 { // Start (index 10)
		ready <- errNoAudio
		return
	}
	defer call(client, 11) // Stop
	ready <- nil
	block := fmt.blockAlign()
	for !c.stop0.Load() {
		time.Sleep(5 * time.Millisecond)
		for {
			var avail uint32
			// IAudioCaptureClient::GetNextPacketSize (index 5)
			if call(capture, 5, uintptr(unsafe.Pointer(&avail))) != 0 || avail == 0 {
				break
			}
			var data uintptr
			var frames, flags uint32
			// GetBuffer (index 3)
			if call(capture, 3, uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&frames)),
				uintptr(unsafe.Pointer(&flags)), 0, 0) != 0 {
				break
			}
			if frames > 0 && data != 0 && flags&bufferEmptyFlag == 0 && block > 0 {
				raw := unsafe.Slice((*byte)(unsafe.Pointer(data)), int(frames)*block)
				cp := make([]byte, len(raw))
				copy(cp, raw)
				onFrame(toCanonical(cp, int(frames), fmt))
			} else if frames > 0 && flags&bufferEmptyFlag != 0 {
				onFrame(make([]int16, int(frames)*audioCh*audioRate/max1(fmt.rate)))
			}
			call(capture, 4, uintptr(frames)) // ReleaseBuffer (index 4)
		}
	}
}

func max1(v int) int {
	if v <= 0 {
		return audioRate
	}
	return v
}

// ---- render playback ----

type audioRender struct {
	stop0 atomic.Bool
	done  chan struct{}
}

func startAudioRender(j *jitterBuffer) (*audioRender, error) {
	r := &audioRender{done: make(chan struct{})}
	ready := make(chan error, 1)
	go r.run(j, ready)
	if err := <-ready; err != nil {
		return nil, err
	}
	return r, nil
}

func (r *audioRender) stop() {
	r.stop0.Store(true)
	<-r.done
}

func (r *audioRender) run(j *jitterBuffer, ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(r.done)
	if coInit() {
		defer procCoUninitialize.Call()
	}
	dev, err := defaultEndpoint()
	if err != nil {
		ready <- err
		return
	}
	defer release(dev)
	client, fmt, pfmt, err := activateClient(dev)
	if err != nil {
		ready <- err
		return
	}
	defer release(client)
	defer procCoTaskMemFree.Call(pfmt)
	if call(client, 3, shareModeShared, 0, refPer100ns, 0, pfmt, 0) != 0 {
		ready <- errNoAudio
		return
	}
	var bufFrames uint32
	if call(client, 4, uintptr(unsafe.Pointer(&bufFrames))) != 0 { // GetBufferSize (index 4)
		ready <- errNoAudio
		return
	}
	var render uintptr
	if call(client, 14, uintptr(unsafe.Pointer(&iidRender)), uintptr(unsafe.Pointer(&render))) != 0 || render == 0 {
		ready <- errNoAudio
		return
	}
	defer release(render)
	if call(client, 10) != 0 {
		ready <- errNoAudio
		return
	}
	defer call(client, 11)
	ready <- nil
	block := fmt.blockAlign()
	for !r.stop0.Load() {
		time.Sleep(5 * time.Millisecond)
		var padding uint32
		if call(client, 6, uintptr(unsafe.Pointer(&padding))) != 0 { // GetCurrentPadding (index 6)
			continue
		}
		free := int(bufFrames - padding)
		if free <= 0 {
			continue
		}
		pcm := j.take(free) // canonical 48k stereo, free frames
		data := fromCanonical(pcm, fmt)
		writeFrames := len(data) / max1block(block)
		if writeFrames <= 0 {
			continue
		}
		var buf uintptr
		// IAudioRenderClient::GetBuffer (index 3)
		if call(render, 3, uintptr(writeFrames), uintptr(unsafe.Pointer(&buf))) != 0 || buf == 0 {
			continue
		}
		dst := unsafe.Slice((*byte)(unsafe.Pointer(buf)), writeFrames*block)
		copy(dst, data)
		call(render, 4, uintptr(writeFrames), 0) // ReleaseBuffer (index 4)
	}
}

func max1block(b int) int {
	if b <= 0 {
		return 1
	}
	return b
}

// ---- endpoint mute ----

var muteState struct {
	sync.Mutex
	muted bool
	prev  int32
}

func muteOutput(on bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if coInit() {
		defer procCoUninitialize.Call()
	}
	dev, err := defaultEndpoint()
	if err != nil {
		return
	}
	defer release(dev)
	var vol uintptr
	if call(dev, 3, uintptr(unsafe.Pointer(&iidEndpointVol)), clsctxAll, 0, uintptr(unsafe.Pointer(&vol))) != 0 || vol == 0 {
		return
	}
	defer release(vol)
	muteState.Lock()
	defer muteState.Unlock()
	if on {
		if !muteState.muted {
			var cur int32
			call(vol, 15, uintptr(unsafe.Pointer(&cur))) // GetMute (index 15)
			muteState.prev = cur
			muteState.muted = true
		}
		call(vol, 14, 1, 0) // SetMute (index 14)
		return
	}
	if muteState.muted {
		call(vol, 14, uintptr(muteState.prev), 0)
		muteState.muted = false
	}
}
