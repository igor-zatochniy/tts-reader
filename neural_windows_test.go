package main

import (
	"context"
	"errors"
	"github.com/igor-zatochniy/tts-reader/internal/tts"
	"os"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

type fakeSource func(context.Context, string) ([]byte, error)

func (f fakeSource) Synthesize(c context.Context, text string) ([]byte, error) { return f(c, text) }

type testAudio struct {
	mu      sync.Mutex
	playing bool
	volume  float64
}

func (p *testAudio) Play()                 { p.mu.Lock(); defer p.mu.Unlock(); p.playing = true }
func (p *testAudio) Pause()                { p.mu.Lock(); defer p.mu.Unlock(); p.playing = false }
func (p *testAudio) SetVolume(vol float64) { p.mu.Lock(); defer p.mu.Unlock(); p.volume = vol }
func (p *testAudio) IsPlaying() bool       { p.mu.Lock(); defer p.mu.Unlock(); return p.playing }
func (p *testAudio) Err() error            { return nil }

func TestNeuralLiveControls(t *testing.T) {
	v := newNeural(nil, tts.Config{Voice: "supertonic:uk:F1", TTSTimeout: time.Second})
	defer v.Close()
	player := &testAudio{}
	v.source = fakeSource(func(context.Context, string) ([]byte, error) {
		pcm := make([]byte, tts.SampleRate*2)
		pcm[0] = 127
		return pcm, nil
	})
	v.audio = func([]byte) (audioPlayer, error) { return player, nil }
	ctx := t.Context()
	result := make(chan error, 1)
	moved := make(chan int, 1)
	text := "Привіт, світе!"
	go func() {
		result <- v.SpeakTracked(ctx, text, func(offset int) {
			select {
			case moved <- offset:
			default:
			}
		})
	}()
	select {
	case n := <-moved:
		if !utf8.ValidString(text[:n]) {
			t.Fatal(n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no speech events")
	}
	if err := v.SetPaused(ctx, true); err != nil || player.IsPlaying() {
		t.Fatal("pause", err)
	}
	if err := v.SetVolume(ctx, 0); err != nil || player.volume != 0 {
		t.Fatal("mute", err)
	}
	if err := v.SetPaused(ctx, false); err != nil || !player.IsPlaying() {
		t.Fatal("resume", err)
	}
	if err := v.Stop(ctx); err != nil || player.IsPlaying() {
		t.Fatal("stop", err)
	}
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestNeuralTimeoutAndSilence(t *testing.T) {
	v := newNeural(nil, tts.Config{TTSTimeout: 50 * time.Millisecond})
	defer v.Close()
	v.source = fakeSource(func(context.Context, string) ([]byte, error) { return make([]byte, 100), nil })
	if err := v.Speak(t.Context(), "Мовчання"); !errors.Is(err, tts.ErrSilent) {
		t.Fatal(err)
	}
	v.source = fakeSource(func(ctx context.Context, _ string) ([]byte, error) { <-ctx.Done(); return nil, ctx.Err() })
	if err := v.Speak(t.Context(), "Час"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestSupertonicOffline(t *testing.T) {
	if os.Getenv("FOLIO_TEST_SUPERTONIC") != "1" {
		t.Skip("requires local Supertonic 3 and audio device")
	}
	for id, text := range map[string]string{"supertonic:ru:M1": "Мы открыли книгу. За окном шумел дождь.", "supertonic:uk:F1": "Ми відкрили книжку. За вікном шумів дощ."} {
		t.Run(id, func(t *testing.T) {
			muted := 0
			v := newNeural(nil, tts.Config{Voice: id, TTSTimeout: 30 * time.Second, Volume: &muted})
			defer v.Close()
			for _, s := range []string{text, "Два."} {
				n := 0
				if err := v.SpeakTracked(t.Context(), s, func(int) { n++ }); err != nil {
					t.Fatal(err)
				}
				if n == 0 {
					t.Fatal("no playback")
				}
			}
		})
	}
}
