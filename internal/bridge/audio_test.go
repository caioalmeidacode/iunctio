package bridge

import (
	"math"
	"testing"
)

func encodeDevice(sine func(i int) float32, frames int, f pcmFormat) []byte {
	b := make([]byte, frames*f.blockAlign())
	for i := 0; i < frames; i++ {
		for c := 0; c < f.channels; c++ {
			writeSample(b, (i*f.channels+c)*f.bits/8, sine(i), f)
		}
	}
	return b
}

func TestCanonicalRoundTripRate(t *testing.T) {
	// 44.1 kHz float mono device buffer -> canonical 48 k stereo -> back to 44.1 float stereo.
	f := pcmFormat{float: true, bits: 32, channels: 1, rate: 44100}
	tone := func(i int) float32 { return float32(0.5 * math.Sin(2*math.Pi*440*float64(i)/44100)) }
	raw := encodeDevice(tone, 44100, f)
	canon := toCanonical(raw, 44100, f)
	if got := len(canon) / 2; got < 47000 || got > 49000 {
		t.Fatalf("canonical frames %d, want ~48000", got)
	}
	back := fromCanonical(canon, pcmFormat{float: true, bits: 32, channels: 2, rate: 44100})
	if got := len(back) / (4 * 2); got < 43000 || got > 45000 {
		t.Fatalf("round-trip frames %d, want ~44100", got)
	}
}

func TestSampleFormats(t *testing.T) {
	for _, f := range []pcmFormat{
		{bits: 16, channels: 2, rate: 48000},
		{bits: 24, channels: 2, rate: 48000},
		{float: true, bits: 32, channels: 2, rate: 48000},
	} {
		b := make([]byte, f.blockAlign())
		writeSample(b, 0, 0.5, f)
		if got := f.sampleAt(b, 0, 0); math.Abs(float64(got)-0.5) > 0.001 {
			t.Fatalf("fmt %+v: wrote 0.5, read %f", f, got)
		}
	}
}

func TestJitterBufferUnderrunDecays(t *testing.T) {
	j := newJitterBuffer()
	j.push([]int16{1000, 1000, 2000, 2000})
	out := j.take(4) // asks for 4 frames, only 2 available
	if out[0] != 1000 || out[2] != 2000 {
		t.Fatalf("real samples lost: %v", out[:4])
	}
	if abs16(out[4]) > abs16(out[2]) || abs16(out[6]) > abs16(out[4]) {
		t.Fatalf("underrun grew instead of decaying: %v", out)
	}
}

func TestJitterBufferCaps(t *testing.T) {
	j := newJitterBuffer()
	for i := 0; i < 100; i++ {
		j.push(make([]int16, audioRate)) // 100 * 0.5 s of mono-count samples
	}
	j.mu.Lock()
	n := len(j.buf)
	j.mu.Unlock()
	if n > j.max {
		t.Fatalf("buffer %d exceeds cap %d", n, j.max)
	}
}

func abs16(v int16) int {
	if v < 0 {
		return -int(v)
	}
	return int(v)
}
