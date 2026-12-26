//go:build windows

package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/igor-zatochniy/tts-reader/internal/tts"
)

func TestLiveWindowsVoice(t *testing.T) {
	if os.Getenv("RUN_WINDOWS_SAPI_SMOKE") != "1" {
		t.Skip("Windows SAPI requires an interactive desktop")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	mute := 0
	engine := newPlaybackEngines(newSpeaker, listVoices)(tts.Config{TTSTimeout: 10 * time.Second, Volume: &mute}).(tts.LiveEngine)
	defer engine.Close()
	if err := engine.SetPaused(ctx, true); err != nil {
		t.Fatal(err)
	}
	first := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		done <- engine.SpeakTracked(ctx, strings.Repeat("This is a sample. ", 3), func(n int) {
			if n > 0 {
				select {
				case first <- struct{}{}:
				default:
				}
			}
		})
	}()
	select {
	case <-first:
		t.Fatal("word before resume")
	case err := <-done:
		t.Fatalf("completed before resume: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	if err := engine.SetPaused(ctx, false); err != nil {
		t.Fatal(err)
	}
	select {
	case <-first:
	case err := <-done:
		t.Fatalf("no word events: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := engine.SetPaused(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := engine.SetVolume(ctx, 0); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		t.Fatalf("completed while paused: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	if err := engine.SetPaused(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := engine.Speak(ctx, "Another sentence."); err != nil {
		t.Fatal(err)
	}
	if err := engine.Stop(ctx); err != nil {
		t.Fatal(err)
	}
}
