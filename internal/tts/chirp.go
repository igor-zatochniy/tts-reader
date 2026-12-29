package tts

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/oauth2"
)

const chirpURL = "https://texttospeech.googleapis.com/v1/text:synthesize"

// Both authentication and synthesis use fixed HTTPS destinations. Don't forward
// book text or credentials on redirects, or include raw errors in playback logs.
var googleHTTP = &http.Client{
	Timeout:       45 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type GoogleVoice struct {
	voice   Selection
	rate    float64
	project string
	client  *http.Client
	tokens  oauth2.TokenSource
}

// Only read local authorized_user credentials. In particular, never launch an
// executable, follow a token URL from the file, or try a cloud metadata server.
func NewGoogleVoice(ctx context.Context, voice Selection, rate int) (*GoogleVoice, error) {
	g := &GoogleVoice{voice: voice, rate: Speed(rate), client: googleHTTP, project: os.Getenv("FOLIO_GOOGLE_PROJECT")}
	if token := os.Getenv("FOLIO_GOOGLE_ACCESS_TOKEN"); token != "" {
		g.tokens = oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token})
		return g, nil
	}
	path := os.Getenv("GOOGLE_APPLICATION_CREDENTIALS")
	if path == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return nil, ErrGoogleAuth
		}
		path = filepath.Join(dir, "gcloud", "application_default_credentials.json")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, ErrGoogleAuth
	}
	defer file.Close()
	var adc struct {
		Type     string `json:"type"`
		ClientID string `json:"client_id"`
		Secret   string `json:"client_secret"`
		Refresh  string `json:"refresh_token"`
		Project  string `json:"quota_project_id"`
	}
	if json.NewDecoder(io.LimitReader(file, 1<<20)).Decode(&adc) != nil || adc.Type != "authorized_user" || adc.ClientID == "" || adc.Secret == "" || adc.Refresh == "" {
		return nil, ErrGoogleAuth
	}
	if g.project == "" {
		g.project = adc.Project
	}
	cfg := oauth2.Config{
		ClientID: adc.ClientID, ClientSecret: adc.Secret,
		Endpoint: oauth2.Endpoint{TokenURL: "https://oauth2.googleapis.com/token", AuthStyle: oauth2.AuthStyleInParams},
	}
	g.tokens = cfg.TokenSource(context.WithValue(ctx, oauth2.HTTPClient, googleHTTP), &oauth2.Token{RefreshToken: adc.Refresh})
	return g, nil
}

func (g *GoogleVoice) Synthesize(ctx context.Context, text string) ([]byte, error) {
	if len(text) > 5000 {
		return nil, ErrGoogleSpeech
	}
	locale := map[string]string{"ru": "ru-RU", "uk": "uk-UA"}[g.voice.Language]
	body, err := json.Marshal(map[string]any{
		"input":       map[string]string{"text": text},
		"voice":       map[string]string{"languageCode": locale, "name": locale + "-Chirp3-HD-" + g.voice.Name},
		"audioConfig": map[string]any{"audioEncoding": "LINEAR16", "sampleRateHertz": SampleRate, "speakingRate": g.rate},
	})
	if err != nil {
		return nil, ErrGoogleSpeech
	}
	token, err := g.tokens.Token()
	if err != nil || !token.Valid() {
		return nil, ErrGoogleAuth
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, chirpURL, bytes.NewReader(body))
	if err != nil {
		return nil, ErrGoogleSpeech
	}
	token.SetAuthHeader(req)
	req.Header.Set("Content-Type", "application/json")
	if g.project != "" {
		req.Header.Set("X-Goog-User-Project", g.project)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, ErrGoogleSpeech
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return nil, ErrGoogleAuth
	}
	if resp.StatusCode != http.StatusOK {
		return nil, ErrGoogleSpeech
	}
	var result struct {
		Audio []byte `json:"audioContent"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&result) != nil {
		return nil, ErrGoogleSpeech
	}
	return wavePCM(result.Audio)
}

// LINEAR16 includes a RIFF container. Walk chunks rather than assuming the
// audio always starts at byte 44 (metadata and padding are legal).
func wavePCM(wav []byte) ([]byte, error) {
	le := binary.LittleEndian
	if len(wav) < 12 || string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" || uint64(le.Uint32(wav[4:]))+8 != uint64(len(wav)) {
		return nil, ErrGoogleSpeech
	}
	valid := false
	for b := wav[12:]; len(b) >= 8; {
		n := int(le.Uint32(b[4:]))
		padded := n + n%2
		if n < 0 || padded < n || padded > len(b)-8 {
			return nil, ErrGoogleSpeech
		}
		data := b[8 : 8+n]
		switch string(b[:4]) {
		case "fmt ":
			valid = n >= 16 && le.Uint16(data) == 1 && le.Uint16(data[2:]) == 1 && le.Uint32(data[4:]) == SampleRate && le.Uint16(data[14:]) == 16
		case "data":
			if valid && n > 0 && n%2 == 0 {
				return data, nil
			}
			return nil, ErrGoogleSpeech
		}
		b = b[8+padded:]
	}
	return nil, ErrGoogleSpeech
}
