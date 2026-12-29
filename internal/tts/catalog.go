package tts

import (
	"errors"
	"math"
	"slices"
	"strings"
)

// Reserved IDs keep per-book settings and the playback API backwards compatible.
const (
	Supertonic = "supertonic"
	Chirp      = "chirp"
	SampleRate = 44100
)

type Selection struct {
	Provider, Language, Name string
}

var styles = map[string][]string{
	Supertonic: {"M1", "M2", "M3", "M4", "M5", "F1", "F2", "F3", "F4", "F5"},
	Chirp:      {"Charon", "Kore", "Aoede", "Fenrir", "Leda", "Orus", "Puck", "Zephyr"},
}

func NeuralVoices() []string {
	var names []string
	for _, provider := range []string{Supertonic, Chirp} {
		for _, lang := range []string{"ru", "uk"} {
			for _, style := range styles[provider] {
				names = append(names, provider+":"+lang+":"+style)
			}
		}
	}
	return names
}

func IsNeural(id string) bool {
	return strings.HasPrefix(id, Supertonic+":") || strings.HasPrefix(id, Chirp+":")
}

func ParseSelection(id string) (Selection, bool) {
	provider, rest, _ := strings.Cut(id, ":")
	lang, name, _ := strings.Cut(rest, ":")
	if (lang != "ru" && lang != "uk") || !slices.Contains(styles[provider], name) {
		return Selection{}, false
	}
	return Selection{provider, lang, name}, true
}

func Speed(rate int) float64 {
	return min(2, max(0.7, math.Pow(1.09, float64(rate))))
}

var (
	ErrSupertonic   = errors.New("check the Supertonic 3 environment and local model")
	ErrGoogleAuth   = errors.New("check Google Cloud user credentials, quota project and Text-to-Speech API access")
	ErrGoogleSpeech = errors.New("could not synthesize this passage with Google Chirp 3 HD")
	ErrAudio        = errors.New("cannot play speech on this audio device")
)

func VoiceErrorCode(err error) string {
	switch {
	case errors.Is(err, ErrSilent):
		return "voice_silent"
	case errors.Is(err, ErrSupertonic):
		return "supertonic_unavailable"
	case errors.Is(err, ErrGoogleAuth):
		return "google_auth"
	case errors.Is(err, ErrGoogleSpeech):
		return "google_speech"
	case errors.Is(err, ErrAudio):
		return "audio_output"
	}
	return ""
}
