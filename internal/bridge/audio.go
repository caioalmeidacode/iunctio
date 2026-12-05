package bridge

import (
	"encoding/binary"
	"errors"
	"math"
	"sync"
)

var errNoAudio = errors.New("áudio só funciona no Windows")

// Wire format for streamed audio: 48 kHz, stereo, signed 16-bit, interleaved.
const (
	audioRate  = 48000
	audioCh    = 2
	audioChunk = 480 // frames per packet (~10 ms)
)

type pcmFormat struct {
	float    bool
	bits     int
	channels int
	rate     int
}

func (f pcmFormat) blockAlign() int { return f.channels * f.bits / 8 }

// sampleAt reads interleaved frame i, channel c from raw bytes as a float in [-1,1].
func (f pcmFormat) sampleAt(raw []byte, i, c int) float32 {
	off := (i*f.channels + c) * f.bits / 8
	if off+f.bits/8 > len(raw) {
		return 0
	}
	switch {
	case f.float && f.bits == 32:
		return math.Float32frombits(binary.LittleEndian.Uint32(raw[off:]))
	case f.bits == 16:
		return float32(int16(binary.LittleEndian.Uint16(raw[off:]))) / 32768
	case f.bits == 24:
		v := int32(raw[off]) | int32(raw[off+1])<<8 | int32(int8(raw[off+2]))<<16
		return float32(v) / 8388608
	case f.bits == 32:
		return float32(int32(binary.LittleEndian.Uint32(raw[off:]))) / 2147483648
	}
	return 0
}

// toCanonical turns a device buffer of `frames` frames into interleaved 48 kHz
// stereo s16, resampling by linear interpolation when the rate differs.
func toCanonical(raw []byte, frames int, f pcmFormat) []int16 {
	stereo := make([][2]float32, frames)
	for i := 0; i < frames; i++ {
		l := f.sampleAt(raw, i, 0)
		r := l
		if f.channels > 1 {
			r = f.sampleAt(raw, i, 1)
		}
		stereo[i] = [2]float32{l, r}
	}
	res := resampleStereo(stereo, f.rate, audioRate)
	out := make([]int16, len(res)*2)
	for i, s := range res {
		out[i*2] = clamp16(s[0])
		out[i*2+1] = clamp16(s[1])
	}
	return out
}

// fromCanonical turns 48 kHz stereo s16 into bytes in the device format `f`,
// resampling and converting channels/sample type as needed.
func fromCanonical(pcm []int16, f pcmFormat) []byte {
	n := len(pcm) / 2
	stereo := make([][2]float32, n)
	for i := 0; i < n; i++ {
		stereo[i] = [2]float32{float32(pcm[i*2]) / 32768, float32(pcm[i*2+1]) / 32768}
	}
	res := resampleStereo(stereo, audioRate, f.rate)
	out := make([]byte, len(res)*f.blockAlign())
	for i, s := range res {
		for c := 0; c < f.channels; c++ {
			v := s[0]
			if c == 1 || (c > 0 && f.channels == 1) {
				v = s[1]
			}
			if f.channels == 1 {
				v = (s[0] + s[1]) / 2
			}
			writeSample(out, (i*f.channels+c)*f.bits/8, v, f)
		}
	}
	return out
}

func writeSample(b []byte, off int, v float32, f pcmFormat) {
	switch {
	case f.float && f.bits == 32:
		binary.LittleEndian.PutUint32(b[off:], math.Float32bits(v))
	case f.bits == 16:
		binary.LittleEndian.PutUint16(b[off:], uint16(clamp16(v)))
	case f.bits == 24:
		s := int32(math.Round(float64(clampUnit(v)) * 8388607))
		b[off], b[off+1], b[off+2] = byte(s), byte(s>>8), byte(s>>16)
	case f.bits == 32:
		binary.LittleEndian.PutUint32(b[off:], uint32(int32(math.Round(float64(clampUnit(v))*2147483647))))
	}
}

func resampleStereo(in [][2]float32, from, to int) [][2]float32 {
	if from == to || from <= 0 || to <= 0 || len(in) == 0 {
		return in
	}
	n := len(in)
	m := int(int64(n) * int64(to) / int64(from))
	out := make([][2]float32, m)
	ratio := float64(from) / float64(to)
	for i := 0; i < m; i++ {
		pos := float64(i) * ratio
		j := int(pos)
		t := float32(pos - float64(j))
		a := in[j]
		b := a
		if j+1 < n {
			b = in[j+1]
		}
		out[i] = [2]float32{a[0] + (b[0]-a[0])*t, a[1] + (b[1]-a[1])*t}
	}
	return out
}

func clampUnit(v float32) float32 {
	if v > 1 {
		return 1
	}
	if v < -1 {
		return -1
	}
	return v
}

func clamp16(v float32) int16 {
	s := math.Round(float64(v) * 32767)
	if s > 32767 {
		return 32767
	}
	if s < -32768 {
		return -32768
	}
	return int16(s)
}

// jitterBuffer holds canonical s16 samples waiting to be played. It keeps a
// small lead so the render thread never starves on normal network jitter, and
// drops the oldest samples if the sender runs ahead.
type jitterBuffer struct {
	mu  sync.Mutex
	buf []int16
	max int
	prL int16
	prR int16
}

func newJitterBuffer() *jitterBuffer {
	return &jitterBuffer{max: audioRate * audioCh / 2} // 500 ms ceiling
}

func (j *jitterBuffer) push(s []int16) {
	j.mu.Lock()
	j.buf = append(j.buf, s...)
	if len(j.buf) > j.max {
		j.buf = j.buf[len(j.buf)-j.max:]
	}
	j.mu.Unlock()
}

// take returns exactly frames*2 samples, padding the tail with the last sample
// (then silence) on underrun so playback stays click-free.
func (j *jitterBuffer) take(frames int) []int16 {
	out := make([]int16, frames*2)
	j.mu.Lock()
	n := copy(out, j.buf)
	j.buf = j.buf[n:]
	j.mu.Unlock()
	if n >= 2 {
		j.prL, j.prR = out[n-2], out[n-1]
	}
	for i := n; i < len(out); i += 2 {
		out[i], out[i+1] = decay(&j.prL), decay(&j.prR)
	}
	return out
}

func (j *jitterBuffer) reset() {
	j.mu.Lock()
	j.buf = j.buf[:0]
	j.prL, j.prR = 0, 0
	j.mu.Unlock()
}

func decay(v *int16) int16 {
	*v = int16(int(*v) * 7 / 8)
	return *v
}
