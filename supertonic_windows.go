package main

import (
	"context"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/igor-zatochniy/tts-reader/internal/tts"
)

//go:embed speech/supertonic.py
var supertonicWorker string

type localVoice struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out io.ReadCloser
}

func openSupertonic(ctx context.Context, voice tts.Selection, rate int) (*localVoice, error) {
	root := os.Getenv("FOLIO_SUPERTONIC_HOME")
	if root == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return nil, tts.ErrSupertonic
		}
		root = filepath.Join(cache, "Folio", "Supertonic3")
	}
	if !filepath.IsAbs(root) {
		return nil, tts.ErrSupertonic
	}
	cmd := exec.CommandContext(ctx, filepath.Join(root, "Scripts", "python.exe"), "-I", "-u", "-c", supertonicWorker, filepath.Join(root, "model"), voice.Language, voice.Name, strconv.FormatFloat(tts.Speed(rate), 'f', 4, 64))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	// Don't pass the reader's API credentials to the offline worker.
	for _, pair := range os.Environ() {
		key, _, _ := strings.Cut(pair, "=")
		switch strings.ToUpper(key) {
		case "SYSTEMROOT", "WINDIR", "TEMP", "TMP", "USERPROFILE", "LOCALAPPDATA", "APPDATA", "PATH", "NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE":
			cmd.Env = append(cmd.Env, pair)
		}
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, tts.ErrSupertonic
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, tts.ErrSupertonic
	}
	if cmd.Start() != nil {
		in.Close()
		out.Close()
		return nil, tts.ErrSupertonic
	}
	return &localVoice{cmd, in, out}, nil
}

func (v *localVoice) Close() {
	_ = v.in.Close()
	_ = v.out.Close()
	_ = v.cmd.Wait()
}

func (v *localVoice) Synthesize(ctx context.Context, text string) ([]byte, error) {
	// Interrupt a blocked pipe read even if the Python launcher has a child.
	stop := context.AfterFunc(ctx, func() { _ = v.out.Close(); _ = v.in.Close() })
	defer stop()
	if json.NewEncoder(v.in).Encode(text) != nil {
		return nil, tts.ErrSupertonic
	}
	var length uint32
	if binary.Read(v.out, binary.LittleEndian, &length) != nil || length == 0 || length%2 != 0 || length > 12<<20 {
		return nil, tts.ErrSupertonic
	}
	pcm := make([]byte, length)
	if _, err := io.ReadFull(v.out, pcm); err != nil {
		return nil, tts.ErrSupertonic
	}
	return pcm, nil
}
