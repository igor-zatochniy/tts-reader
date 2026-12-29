//go:build windows

package main

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/igor-zatochniy/tts-reader/internal/tts"
)

//go:embed speech/worker.ps1
var speechWorker string

type speechCommand struct {
	line   string
	text   string
	word   func(int)
	result chan error
}

type sessionVoice struct {
	tts.Engine
	cfg     tts.Config
	once    sync.Once
	cancel  context.CancelFunc
	request chan speechCommand
	done    chan struct{}
	err     error
}

func newPlaybackEngines(factory tts.SpeakerFactory, voices tts.VoiceProvider) tts.EngineFactory {
	base := tts.NewFunctionEngineFactory(factory, voices)
	return func(cfg tts.Config) tts.Engine {
		if tts.IsNeural(cfg.Voice) {
			return newNeural(base(cfg), cfg)
		}
		return &sessionVoice{Engine: base(cfg), cfg: cfg, request: make(chan speechCommand), done: make(chan struct{})}
	}
}

// Запускаємо процес лише для відтворення, а не під час отримання переліку голосів.
func (v *sessionVoice) send(ctx context.Context, req speechCommand) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	v.once.Do(func() {
		worker, cancel := context.WithCancel(context.Background())
		v.cancel = cancel
		go func() {
			defer close(v.done)
			defer cancel()
			v.err = v.run(worker, cancel)
		}()
	})
	req.result = make(chan error, 1)
	select {
	case v.request <- req:
	case <-ctx.Done():
		return ctx.Err()
	case <-v.done:
		return v.err
	}
	select {
	case err := <-req.result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-v.done:
		return v.err
	}
}

func (v *sessionVoice) Speak(ctx context.Context, text string) error {
	return v.SpeakTracked(ctx, text, nil)
}

func (v *sessionVoice) SpeakTracked(ctx context.Context, text string, word func(int)) error {
	return v.send(ctx, speechCommand{line: "say " + base64.StdEncoding.EncodeToString([]byte(text)), text: text, word: word})
}

func (v *sessionVoice) SetPaused(ctx context.Context, pause bool) error {
	if pause {
		return v.send(ctx, speechCommand{line: "pause"})
	}
	return v.send(ctx, speechCommand{line: "resume"})
}

func (v *sessionVoice) SetVolume(ctx context.Context, volume int) error {
	return v.send(ctx, speechCommand{line: "volume " + strconv.Itoa(volume)})
}

func (v *sessionVoice) Stop(ctx context.Context) error {
	v.once.Do(func() {
		v.err = context.Canceled
		close(v.done)
	})
	if v.cancel != nil {
		v.cancel()
	}
	select {
	case <-v.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (v *sessionVoice) Close() {
	_ = v.Stop(context.Background())
}

func (v *sessionVoice) run(ctx context.Context, cancel context.CancelFunc) (err error) {
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", speechWorker)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer out.Close()
	if err = cmd.Start(); err != nil {
		return err
	}

	lines := make(chan string)
	go func() {
		defer close(lines)
		scan := bufio.NewScanner(out)
		for scan.Scan() {
			select {
			case lines <- scan.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	defer func() {
		cancel()
		_ = cmd.Wait()
		if stderr.Len() > 0 && !errors.Is(err, context.Canceled) {
			err = powerShellCommandError("Windows voice", err, stderr.String())
		}
	}()
	return v.control(ctx, cancel, in, lines)
}

// Один цикл володіє каналом команд. Підтвердження зміни гучності або паузи
// може надійти після закінчення фрагмента, тому очікуємо їх окремо.
func (v *sessionVoice) control(ctx context.Context, cancel context.CancelFunc, in io.Writer, lines <-chan string) error {
	volume := 100
	if v.cfg.Volume != nil {
		volume = *v.cfg.Volume
	}
	initial := fmt.Sprintf("init %d %d %s", v.cfg.Rate, volume, base64.StdEncoding.EncodeToString([]byte(v.cfg.Voice)))
	write := func(line string) error {
		watchdog := time.AfterFunc(10*time.Second, cancel)
		defer watchdog.Stop()
		_, err := io.WriteString(in, line+"\n")
		return err
	}
	if err := write(initial); err != nil {
		return err
	}
	ack := time.NewTimer(10 * time.Second)
	defer ack.Stop()
	var control, speech speechCommand
	var deadline <-chan time.Time
	var started time.Time
	var remaining time.Duration
	paused := false
	var requests <-chan speechCommand
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ack.C:
			return errors.New("no acknowledgement from Windows voice")
		case <-deadline:
			return fmt.Errorf("speech timeout: %w", context.DeadlineExceeded)
		case req := <-requests:
			if strings.HasPrefix(req.line, "say ") {
				if speech.result != nil {
					req.result <- errors.New("voice already speaking")
					continue
				}
				speech = req
				remaining = v.cfg.TTSTimeout
				if !paused {
					started = time.Now()
					deadline = time.After(remaining)
				}
			} else {
				control = req
				requests = nil
				ack.Reset(5 * time.Second)
			}
			if err := write(req.line); err != nil {
				return err
			}
		case line, ok := <-lines:
			if !ok {
				return errors.New("lost connection to Windows voice")
			}
			switch line {
			case "ok":
				ack.Stop()
				if control.line == "pause" && !paused {
					paused = true
					if deadline != nil {
						remaining -= time.Since(started)
						deadline = nil
					}
				}
				if control.line == "resume" && paused {
					paused = false
					if speech.result != nil {
						started = time.Now()
						deadline = time.After(remaining)
					}
				}
				if control.result != nil {
					control.result <- nil
					control = speechCommand{}
				}
				requests = v.request
			case "done":
				if speech.result == nil {
					return errors.New("unexpected Windows voice completion")
				}
				// Голос уже запущено, тому це чистий час мовлення без пауз користувача.
				spent := v.cfg.TTSTimeout - remaining
				if !paused {
					spent += time.Since(started)
				}
				if tts.Silent(speech.text, v.cfg.Rate, spent) {
					speech.result <- tts.ErrSilent
				} else {
					speech.result <- nil
				}
				speech = speechCommand{}
				deadline = nil
			case "failed":
				return errors.New("speech synthesis failed")
			default:
				if offset, ok := strings.CutPrefix(line, "word "); ok && speech.word != nil {
					if n, err := strconv.Atoi(offset); err == nil {
						speech.word(n)
					}
				}
			}
		}
	}
}
