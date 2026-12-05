//go:build !windows

package bridge

type audioCapture struct{}

func startAudioCapture(func([]int16)) (*audioCapture, error) { return nil, errNoAudio }

func (*audioCapture) stop() {}

type audioRender struct{}

func startAudioRender(*jitterBuffer) (*audioRender, error) { return nil, errNoAudio }

func (*audioRender) stop() {}

func muteOutput(bool) {}
