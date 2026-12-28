//go:build windows

package main

import (
	"context"
	"errors"
	"io"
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

// Сценарій worker.ps1 без звуку: перевіряємо лише, як рахується час мовлення.
func TestVoiceThatSkipsTheTextIsReported(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	voice := &sessionVoice{cfg: tts.Config{TTSTimeout: time.Minute}, request: make(chan speechCommand), done: make(chan struct{})}
	lines := make(chan string)
	stopped := make(chan error, 1)
	go func() { stopped <- voice.control(ctx, cancel, io.Discard, lines) }()
	// Повільний запуск голосу не можна зараховувати до мовлення.
	time.Sleep(150 * time.Millisecond)
	lines <- "ok"
	say := func(text string, during func()) error {
		req := speechCommand{line: "say ", text: text, result: make(chan error, 1)}
		voice.request <- req
		during()
		lines <- "done"
		return <-req.result
	}
	command := func(line string) {
		req := speechCommand{line: line, result: make(chan error, 1)}
		voice.request <- req
		lines <- "ok"
		<-req.result
	}
	passage := strings.Repeat("Перше речення. ", 2) // 24 літери: близько 1,6 с мовлення
	if err := say(passage, func() {}); !errors.Is(err, tts.ErrSilent) {
		t.Fatalf("skipped passage: %v", err)
	}
	if err := say(passage, func() { time.Sleep(600 * time.Millisecond) }); err != nil {
		t.Fatalf("spoken passage: %v", err)
	}
	if err := say(passage, func() {
		command("pause")
		time.Sleep(600 * time.Millisecond)
		command("resume")
	}); !errors.Is(err, tts.ErrSilent) {
		t.Fatalf("a pause was counted as speech: %v", err)
	}
	if err := say("Так.", func() {}); err != nil {
		t.Fatalf("short passage: %v", err)
	}
	cancel()
	<-stopped
}
