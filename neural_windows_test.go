package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/igor-zatochniy/tts-reader/internal/tts"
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

func TestNeuralWordStarts(t *testing.T) {
	for _, text := range []string{"Электрификация железнодорожного транспорта", "Олена\u00a0розгорнула книжку.\nДобрий вечір!", strings.Repeat("я", 350) + " слово"} {
		offsets := wordOffsets(text)
		if len(offsets) != utf8.RuneCountInString(text) {
			t.Fatal("rune count")
		}
		n := 0
		for i, r := range text {
			if !strings.ContainsRune(" \n\u00a0", r) {
				start := strings.LastIndexAny(text[:i], " \n\u00a0")
				if start < 0 {
					start = 0
				} else {
					_, width := utf8.DecodeRuneInString(text[start:])
					start += width
				}
				if offsets[n] != start {
					t.Fatalf("rune %d: got byte %d, want %d", n, offsets[n], start)
				}
			}
			n++
		}
	}
}

func TestNeuralIncompletePartIsFatal(t *testing.T) {
	v := newNeural(nil, tts.Config{TTSTimeout: time.Second})
	defer v.Close()
	v.source = fakeSource(func(_ context.Context, text string) ([]byte, error) {
		if utf8.RuneCountInString(text) > 300 {
			t.Fatal("unsplit text")
		}
		return make([]byte, 100), nil
	})
	if err := v.Speak(t.Context(), strings.Repeat("слово ", 60)+"МАРКЕР."); !errors.Is(err, tts.ErrIncomplete) {
		t.Fatalf("silence before a second part must prevent a checkpoint: %v", err)
	}
}

func TestNeuralSkipsSeparators(t *testing.T) {
	v := newNeural(nil, tts.Config{TTSTimeout: time.Minute})
	defer v.Close()
	var sent []string
	v.source = fakeSource(func(_ context.Context, text string) ([]byte, error) {
		sent = append(sent, strings.TrimSpace(text))
		pcm := make([]byte, tts.SampleRate*40)
		pcm[0] = 100
		return pcm, nil
	})
	v.audio = func([]byte) (audioPlayer, error) { return &instantAudio{}, nil }
	// Моделі нічого вимовити в рядку з рисок або зірочок, тому тиша тут не помилка голосу.
	for _, text := range []string{strings.Repeat("-", 72) + "\n\n", "  * * *\n", "…", "1914", "Кінець."} {
		if err := v.Speak(t.Context(), text); err != nil {
			t.Fatalf("%q: %v", text, err)
		}
	}
	if !slices.Equal(sent, []string{"1914", "Кінець."}) {
		t.Fatalf("надіслано %q", sent)
	}
}

func TestNeuralPassageBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := newNeural(nil, tts.Config{TTSTimeout: 300 * time.Millisecond})
		defer v.Close()
		v.source = fakeSource(func(context.Context, string) ([]byte, error) {
			time.Sleep(210 * time.Millisecond)
			return []byte{100, 0}, nil
		})
		v.audio = func([]byte) (audioPlayer, error) { return &testAudio{}, nil }
		start := time.Now()
		done := make(chan error, 1)
		go func() { done <- v.Speak(t.Context(), "Раз.") }()
		time.Sleep(240 * time.Millisecond)
		if err := v.SetPaused(t.Context(), true); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		if err := v.SetPaused(t.Context(), false); err != nil {
			t.Fatal(err)
		}
		if err := <-done; !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		if elapsed := time.Since(start) - time.Minute; elapsed != 300*time.Millisecond {
			t.Fatalf("active time %v", elapsed)
		}
	})
}

type instantAudio struct{ testAudio }

func (*instantAudio) IsPlaying() bool { return false }

func TestNeuralBudgetIncludesAllParts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := newNeural(nil, tts.Config{TTSTimeout: 300 * time.Millisecond})
		defer v.Close()
		parts := 0
		v.source = fakeSource(func(ctx context.Context, _ string) ([]byte, error) {
			parts++
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(170 * time.Millisecond):
			}
			pcm := make([]byte, tts.SampleRate*12)
			pcm[0] = 100
			return pcm, nil
		})
		v.audio = func([]byte) (audioPlayer, error) { return &instantAudio{}, nil }
		err := v.Speak(t.Context(), strings.Repeat("слово ", 60))
		if parts != 2 || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("parts %d, err %v", parts, err)
		}
	})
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

func TestCLIIdentifiesFailedProvider(t *testing.T) {
	dir := t.TempDir()
	b := filepath.Join(dir, "book.txt")
	mustWriteFile(t, b, "Привіт!")
	t.Setenv("FOLIO_SUPERTONIC_HOME", dir)
	t.Setenv("FOLIO_GOOGLE_ACCESS_TOKEN", "")
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", filepath.Join(dir, "missing.json"))
	for voice, provider := range map[string]string{"supertonic:uk:F1": "Supertonic 3", "chirp:uk:Kore": "Google Chirp 3 HD"} {
		var out, errOut bytes.Buffer
		code := runWithOptions([]string{"read", "-book", b, "-save", filepath.Join(dir, "place.json"), "-voice", voice}, &out, &errOut, newSpeaker, false)
		if code != 1 || !strings.Contains(errOut.String(), provider) || strings.Contains(errOut.String(), "PowerShell") {
			t.Fatalf("%s: exit %d, stderr %q", voice, code, errOut.String())
		}
	}
}
