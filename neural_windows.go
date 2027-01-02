package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"time"
	"unicode"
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
	cancel context.CancelCauseFunc
	source synthesizer
	audio  func([]byte) (audioPlayer, error)
	mu     sync.Mutex
	paused bool
	volume int
	player audioPlayer
	budget *passageBudget
}

// One active-time budget spans model startup, synthesis and playback of all
// parts in a passage. All timer state is protected by neuralVoice.mu.
type passageBudget struct {
	remaining time.Duration
	started   time.Time
	timer     *time.Timer
}

func (v *neuralVoice) armLocked() {
	b := v.budget
	if b == nil || v.paused || b.timer != nil {
		return
	}
	b.started = time.Now()
	var timer *time.Timer
	timer = time.AfterFunc(b.remaining, func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		// A paused or finished passage can still have a queued callback.
		if b.timer == timer {
			v.cancel(context.DeadlineExceeded)
		}
	})
	b.timer = timer
}

func (v *neuralVoice) disarmLocked() {
	b := v.budget
	if b == nil || b.timer == nil {
		return
	}
	b.timer.Stop()
	b.timer = nil
	b.remaining -= time.Since(b.started)
	if b.remaining <= 0 {
		v.cancel(context.DeadlineExceeded)
	}
}

func newNeural(base tts.Engine, cfg tts.Config) *neuralVoice {
	ctx, cancel := context.WithCancelCause(context.Background())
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
func (v *neuralVoice) SpeakTracked(ctx context.Context, text string, word func(int)) (result error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := v.ctx.Err(); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { v.cancel(context.Cause(ctx)) })
	defer stop()
	v.mu.Lock()
	v.budget = &passageBudget{remaining: v.cfg.TTSTimeout}
	v.armLocked()
	v.mu.Unlock()
	defer func() {
		v.mu.Lock()
		v.disarmLocked()
		v.budget = nil
		v.mu.Unlock()
		if cause := context.Cause(v.ctx); cause != nil {
			result = cause
		}
	}()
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
	offsets := wordOffsets(text)
	for {
		part, err := reader.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		n := utf8.RuneCountInString(part.Text)
		positions := offsets[:n]
		offsets = offsets[n:]
		// A line of dashes or "* * *" has nothing to say. Its silence must not
		// look like a voice that cannot read the book.
		if !strings.ContainsFunc(part.Text, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) {
			continue
		}
		if err = v.waitReady(); err != nil {
			return err
		}
		pcm, err := v.source.Synthesize(v.ctx, part.Text)
		if err != nil {
			return err
		}
		if len(pcm) == 0 || !audible(pcm) || tts.Silent(part.Text, v.cfg.Rate, time.Duration(len(pcm))*time.Second/(2*tts.SampleRate)) {
			return tts.ErrIncomplete
		}
		if err = v.play(pcm, positions, word); err != nil {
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

// The provider has no word events. Map each estimated rune index back to a
// UTF-8 word start before it can become a bookmark or a restart position.
func wordOffsets(text string) []int {
	offsets := make([]int, 0, utf8.RuneCountInString(text))
	start, space := 0, true
	for i, r := range text {
		if space && !unicode.IsSpace(r) {
			start = i
		}
		space = unicode.IsSpace(r)
		offsets = append(offsets, start)
	}
	return offsets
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

func (v *neuralVoice) play(pcm []byte, offsets []int, word func(int)) error {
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
			if word != nil {
				at := min(len(offsets)-1, int(elapsed*time.Duration(len(offsets))/duration))
				if offsets[at] != last {
					word(offsets[at])
					last = offsets[at]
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
	if paused {
		v.disarmLocked()
	} else {
		v.armLocked()
	}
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
	v.cancel(nil)
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.player != nil {
		v.player.Pause()
	}
	return nil
}

func (v *neuralVoice) Close() {
	v.cancel(nil)
	if local, ok := v.source.(*localVoice); ok {
		local.Close()
	}
}
