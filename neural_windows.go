package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ebitengine/oto/v3"
	"github.com/igor-zatochniy/tts-reader/internal/chunk"
	"github.com/igor-zatochniy/tts-reader/internal/tts"
)

type synthesizer interface {
	Synthesize(context.Context, string) ([]byte, error)
}

type audioPlayer interface {
	Play()
	Pause()
	SetVolume(float64)
	IsPlaying() bool
	Err() error
}

// Oto permits one context per process. Each preview and reading session gets
// its own player and volume, including when another session is paused.
var soundDevice = sync.OnceValues(func() (*oto.Context, error) {
	device, ready, err := oto.NewContext(&oto.NewContextOptions{
		SampleRate: tts.SampleRate, ChannelCount: 1, Format: oto.FormatSignedInt16LE,
	})
	if err != nil {
		return nil, tts.ErrAudio
	}
	select {
	case <-ready:
		return device, device.Err()
	case <-time.After(5 * time.Second):
		return nil, tts.ErrAudio
	}
})

func openAudio(pcm []byte) (audioPlayer, error) {
	dev, err := soundDevice()
	if err != nil || dev.Err() != nil {
		return nil, tts.ErrAudio
	}
	return dev.NewPlayer(bytes.NewReader(pcm)), nil
}

type neuralVoice struct {
	tts.Engine
	cfg    tts.Config
	ctx    context.Context
	cancel context.CancelFunc
	source synthesizer
	audio  func([]byte) (audioPlayer, error)
	mu     sync.Mutex
	paused bool
	volume int
	player audioPlayer
}

func newNeural(base tts.Engine, cfg tts.Config) *neuralVoice {
	ctx, cancel := context.WithCancel(context.Background())
	volume := 100
	if cfg.Volume != nil {
		volume = *cfg.Volume
	}
	return &neuralVoice{Engine: base, cfg: cfg, ctx: ctx, cancel: cancel, volume: volume, audio: openAudio}
}

func (v *neuralVoice) open() error {
	choice, ok := tts.ParseSelection(v.cfg.Voice)
	if !ok {
		return errors.New("unsupported voice or language")
	}
	var err error
	if choice.Provider == tts.Supertonic {
		var local *localVoice
		local, err = openSupertonic(v.ctx, choice, v.cfg.Rate)
		if err == nil {
			v.source = local
		}
	} else {
		var google *tts.GoogleVoice
		google, err = tts.NewGoogleVoice(v.ctx, choice, v.cfg.Rate)
		if err == nil {
			v.source = google
		}
	}
	return err
}

func (v *neuralVoice) Speak(ctx context.Context, text string) error {
	return v.SpeakTracked(ctx, text, nil)
}

// Speak calls are serial. Only pause, volume and cancellation can arrive
// concurrently. Never hold mu across inference, network calls or callbacks.
func (v *neuralVoice) SpeakTracked(ctx context.Context, text string, word func(int)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := v.ctx.Err(); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, v.cancel)
	defer stop()
	if v.source == nil {
		if err := v.open(); err != nil {
			return err
		}
	}
	// The public API allows 10,000 runes. Reuse the reader's sentence boundaries
	// and keep every model request well below Google's 5,000-byte limit.
	reader, err := chunk.NewStreamingReader(strings.NewReader(text), 0, 300)
	if err != nil {
		return err
	}
	for {
		part, err := reader.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if strings.TrimSpace(part.Text) == "" {
			continue
		}
		if err = v.waitReady(); err != nil {
			return err
		}
		pcm, err := v.generate(part.Text)
		if err != nil {
			return err
		}
		if len(pcm) == 0 || !audible(pcm) || tts.Silent(part.Text, v.cfg.Rate, time.Duration(len(pcm))*time.Second/(2*tts.SampleRate)) {
			return tts.ErrSilent
		}
		if err = v.play(pcm, part, word); err != nil {
			return err
		}
	}
}

func audible(pcm []byte) bool {
	for i := 0; i+1 < len(pcm); i += 2 {
		sample := int16(pcm[i]) | int16(pcm[i+1])<<8
		if sample > 16 || sample < -16 {
			return true
		}
	}
	return false
}

func (v *neuralVoice) generate(text string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(v.ctx, v.cfg.TTSTimeout)
	defer cancel()
	interrupt := context.AfterFunc(ctx, v.cancel)
	defer interrupt()
	audio, err := v.source.Synthesize(ctx, text)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return audio, err
}

func (v *neuralVoice) waitReady() error {
	for {
		if err := v.ctx.Err(); err != nil {
			return err
		}
		v.mu.Lock()
		paused := v.paused
		v.mu.Unlock()
		if !paused {
			return nil
		}
		select {
		case <-v.ctx.Done():
			return v.ctx.Err()
		case <-time.After(40 * time.Millisecond):
		}
	}
}

func (v *neuralVoice) play(pcm []byte, part chunk.Chunk, word func(int)) error {
	if err := v.ctx.Err(); err != nil {
		return err
	}
	player, err := v.audio(pcm)
	if err != nil {
		return err
	}
	v.mu.Lock()
	v.player = player
	player.SetVolume(float64(v.volume) / 100)
	if !v.paused && v.ctx.Err() == nil {
		player.Play()
	}
	v.mu.Unlock()
	defer func() {
		v.mu.Lock()
		player.Pause()
		v.player = nil
		v.mu.Unlock()
	}()
	// Neither service provides word events. Interpolate over rune boundaries;
	// the durable position is still advanced only after the entire passage plays.
	offsets := make([]int, 0, utf8.RuneCountInString(part.Text))
	for i := range part.Text {
		offsets = append(offsets, i)
	}
	duration := time.Duration(len(pcm)) * time.Second / (2 * tts.SampleRate)
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	previous := time.Now()
	var elapsed time.Duration
	last := -1
	for {
		select {
		case <-v.ctx.Done():
			return v.ctx.Err()
		case now := <-ticker.C:
			if err := v.ctx.Err(); err != nil {
				return err
			}
			delta := now.Sub(previous)
			previous = now
			v.mu.Lock()
			paused := v.paused
			playing := player.IsPlaying()
			v.mu.Unlock()
			if paused {
				continue
			}
			if player.Err() != nil {
				return tts.ErrAudio
			}
			if !playing {
				return v.ctx.Err()
			}
			elapsed += delta
			if elapsed > v.cfg.TTSTimeout {
				return context.DeadlineExceeded
			}
			if word != nil {
				at := min(len(offsets)-1, int(elapsed*time.Duration(len(offsets))/duration))
				if at != last {
					word(int(part.StartByte) + offsets[at])
					last = at
				}
			}
		}
	}
}

func (v *neuralVoice) SetPaused(ctx context.Context, paused bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.ctx.Err(); err != nil {
		return err
	}
	v.paused = paused
	if v.player != nil {
		if paused {
			v.player.Pause()
		} else {
			v.player.Play()
		}
	}
	return nil
}

func (v *neuralVoice) SetVolume(ctx context.Context, volume int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.volume = volume
	if v.player != nil {
		v.player.SetVolume(float64(volume) / 100)
	}
	return nil
}

func (v *neuralVoice) Stop(context.Context) error {
	v.cancel()
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.player != nil {
		v.player.Pause()
	}
	return nil
}

func (v *neuralVoice) Close() {
	v.cancel()
	if local, ok := v.source.(*localVoice); ok {
		local.Close()
	}
}
