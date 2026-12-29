//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/igor-zatochniy/tts-reader/internal/tts"
)

func newSpeaker(cfg tts.Config) tts.SpeakFunc {
	return func(ctx context.Context, text string) error {
		return speakWindows(ctx, text, cfg)
	}
}

func speakWindows(parent context.Context, text string, cfg tts.Config) error {
	timeout := cfg.TTSTimeout
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	cmd := newSpeakWindowsCommand(ctx, text, cfg)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return powerShellCommandError(fmt.Sprintf("TTS command timed out after %s", timeout), ctx.Err(), stderr.String())
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return powerShellCommandError("TTS command failed", err, stderr.String())
	}
	return nil
}

func newSpeakWindowsCommand(ctx context.Context, text string, cfg tts.Config) *exec.Cmd {
	volume := 100
	if cfg.Volume != nil {
		volume = *cfg.Volume
	}
	psScript := "$ErrorActionPreference = 'Stop'; " +
		"[Console]::InputEncoding = [Text.Encoding]::UTF8; " +
		"Add-Type -AssemblyName System.Speech; " +
		"$speak = New-Object System.Speech.Synthesis.SpeechSynthesizer; " +
		fmt.Sprintf("$speak.Rate = %d; $speak.Volume = %d; ", cfg.Rate, volume) +
		"$voice64 = [Environment]::GetEnvironmentVariable('AUDIOBOOK_TTS_VOICE_B64'); " +
		"if (![string]::IsNullOrEmpty($voice64)) { " +
		"$voice = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($voice64)); " +
		"$speak.SelectVoice($voice); " +
		"}; " +
		"$rawText = [Console]::In.ReadToEnd(); " +
		"if ([string]::IsNullOrEmpty($rawText)) { exit 0 }; " +
		"$speak.Speak($rawText)"

	// Текст передаємо через stdin, щоб великі UTF-8 фрагменти не впиралися в ліміт Windows environment variable.
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", psScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stdin = strings.NewReader(text)
	cmd.Env = append(cleanTTSEnvironment(os.Environ()), "AUDIOBOOK_TTS_VOICE_B64="+base64.StdEncoding.EncodeToString([]byte(cfg.Voice)))
	return cmd
}

func cleanTTSEnvironment(env []string) []string {
	cleaned := make([]string, 0, len(env))
	for _, item := range env {
		key, _, ok := strings.Cut(item, "=")
		if !ok {
			cleaned = append(cleaned, item)
			continue
		}
		if strings.EqualFold(key, "AUDIOBOOK_TTS_TEXT_B64") || strings.EqualFold(key, "AUDIOBOOK_TTS_VOICE_B64") {
			continue
		}
		cleaned = append(cleaned, item)
	}
	return cleaned
}

func listVoices(parent context.Context) ([]string, error) {
	psScript := "$ErrorActionPreference = 'Stop'; " +
		"[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false); " +
		"Add-Type -AssemblyName System.Speech; " +
		"$speak = New-Object System.Speech.Synthesis.SpeechSynthesizer; " +
		"$speak.GetInstalledVoices() | ForEach-Object { $_.VoiceInfo.Name }"

	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", psScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, powerShellCommandError("voice discovery timed out", ctx.Err(), stderr.String())
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Neural providers do not depend on the PowerShell SAPI bridge.
		return tts.NeuralVoices(), nil
	}

	var voices []string
	for _, line := range strings.Split(stdout.String(), "\n") {
		voice := strings.TrimSpace(line)
		if voice != "" {
			voices = append(voices, voice)
		}
	}
	return append(voices, tts.NeuralVoices()...), nil
}

func powerShellCommandError(operation string, err error, stderr string) error {
	detail := strings.TrimSpace(stderr)
	const maxDetailBytes = 4096
	if len(detail) > maxDetailBytes {
		detail = detail[:maxDetailBytes] + "..."
	}
	if detail == "" {
		return fmt.Errorf("%s: %w", operation, err)
	}
	return fmt.Errorf("%s: %w: %s", operation, err, detail)
}
