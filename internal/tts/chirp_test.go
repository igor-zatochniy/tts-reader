package tts

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNeuralCatalogue(t *testing.T) {
	ids := NeuralVoices()
	seen := map[string]bool{}
	for _, id := range ids {
		v, ok := ParseSelection(id)
		if !ok || !IsNeural(id) || seen[id] || v.Provider+":"+v.Language+":"+v.Name != id {
			t.Fatal(id)
		}
		seen[id] = true
	}
	if len(ids) != 36 || Speed(-10) < 0.7 || Speed(0) != 1 || Speed(10) > 2 {
		t.Fatal("missing voices or invalid speed")
	}
	for _, id := range []string{"Microsoft Irina Desktop", "supertonic:ru:../../M1", "chirp:ua:Kore", "chirp:uk:M1", "chirp:ru:Charon:foo", "other:uk:Kore"} {
		if _, ok := ParseSelection(id); ok {
			t.Fatal(id)
		}
	}
}

func sampleWAV() []byte {
	b := []byte("RIFF....WAVEfmt ....................JUNK....x.data........")
	le := binary.LittleEndian
	le.PutUint32(b[4:], uint32(len(b)-8))
	le.PutUint32(b[16:], 16)
	le.PutUint16(b[20:], 1)
	le.PutUint16(b[22:], 1)
	le.PutUint32(b[24:], SampleRate)
	le.PutUint32(b[28:], SampleRate*2)
	le.PutUint16(b[32:], 2)
	le.PutUint16(b[34:], 16)
	le.PutUint32(b[40:], 1)
	le.PutUint32(b[50:], 4)
	return b
}

func TestWaveParsing(t *testing.T) {
	b := sampleWAV()
	for i := 0; i < len(b); i++ {
		if _, err := wavePCM(b[:i]); !errors.Is(err, ErrGoogleSpeech) {
			t.Fatal(i)
		}
	}
	for _, pos := range []int{0, 8, 12, 16, 20, 22, 24, 34, 40, 46, 50} {
		broken := append([]byte{}, b...)
		broken[pos] = 255
		if _, err := wavePCM(broken); err == nil {
			t.Fatal(pos)
		}
	}
}

type localTransport func(*http.Request) (*http.Response, error)

func (f localTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGoogleChirp(t *testing.T) {
	t.Setenv("FOLIO_GOOGLE_ACCESS_TOKEN", "sample-token")
	t.Setenv("FOLIO_GOOGLE_PROJECT", "example")
	for _, tc := range []struct{ id, locale, style, text string }{
		{"chirp:uk:Kore", "uk-UA", "Kore", "Початок.\nЛіс шумів."},
		{"chirp:ru:Charon", "ru-RU", "Charon", "Открой «Книгу»."},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			voice, _ := ParseSelection(tc.id)
			g, err := NewGoogleVoice(t.Context(), voice, 0)
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer sample-token" || r.Header.Get("X-Goog-User-Project") != "example" || r.Method != "POST" || r.URL.Path != "/v1/text:synthesize" {
					t.Error("wrong headers or path")
				}
				var request struct {
					Input       struct{ Text string }
					Voice       struct{ Name, LanguageCode string }
					AudioConfig struct {
						AudioEncoding   string
						SpeakingRate    float64
						SampleRateHertz int
					}
				}
				if json.NewDecoder(r.Body).Decode(&request) != nil || request.Input.Text != tc.text || request.Voice.Name != tc.locale+"-Chirp3-HD-"+tc.style || request.Voice.LanguageCode != tc.locale || request.AudioConfig.SampleRateHertz != 44100 || request.AudioConfig.AudioEncoding != "LINEAR16" || request.AudioConfig.SpeakingRate != 1 {
					t.Error("wrong synthesis request")
				}
				fmt.Fprintf(w, `{"audioContent":%q}`, base64.StdEncoding.EncodeToString(sampleWAV()))
			}))
			defer server.Close()
			g.client = &http.Client{Transport: localTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.String() != chirpURL {
					t.Fatal("unexpected endpoint")
				}
				req.URL.Scheme = "http"
				req.URL.Host = server.Listener.Addr().String()
				return server.Client().Transport.RoundTrip(req)
			})}
			pcm, err := g.Synthesize(t.Context(), tc.text)
			if err != nil || string(pcm) != "...." {
				t.Fatal(err, len(pcm))
			}
		})
	}
}

func TestGoogleErrorsStayPrivate(t *testing.T) {
	t.Setenv("FOLIO_GOOGLE_ACCESS_TOKEN", "")
	adc := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", adc)
	voice, _ := ParseSelection("chirp:ru:Charon")
	if _, err := NewGoogleVoice(t.Context(), voice, 0); !errors.Is(err, ErrGoogleAuth) {
		t.Fatal(err)
	}
	if err := os.WriteFile(adc, []byte(`{"type":"external_account","quota_project_id":"example"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewGoogleVoice(t.Context(), voice, 0); !errors.Is(err, ErrGoogleAuth) {
		t.Fatal(err)
	}
	t.Setenv("FOLIO_GOOGLE_ACCESS_TOKEN", "sample-token")
	g, err := NewGoogleVoice(t.Context(), voice, 0)
	if err != nil {
		t.Fatal(err)
	}
	for status, want := range map[int]error{401: ErrGoogleAuth, 403: ErrGoogleAuth, 429: ErrGoogleSpeech, 500: ErrGoogleSpeech, 200: ErrGoogleSpeech} {
		g.client = &http.Client{Transport: localTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("private text and tokens"))}, nil
		})}
		if _, err := g.Synthesize(context.Background(), "private text"); err != want || VoiceErrorCode(err) == "" {
			t.Fatal(err)
		}
	}
}

func TestGoogleRefresh(t *testing.T) {
	t.Setenv("FOLIO_GOOGLE_ACCESS_TOKEN", "")
	t.Setenv("FOLIO_GOOGLE_PROJECT", "")
	adc := filepath.Join(t.TempDir(), "local.json")
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", adc)
	data := `{"type":"authorized_user","quota_project_id":"reading","client_id":"test-client","client_secret":"example","refresh_token":"test-refresh","token_uri":"https://invalid.example"}`
	if err := os.WriteFile(adc, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	old := googleHTTP
	t.Cleanup(func() { googleHTTP = old })
	calls := 0
	googleHTTP = &http.Client{Transport: localTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != "https://oauth2.googleapis.com/token" || r.FormValue("refresh_token") != "test-refresh" || r.FormValue("client_id") != "test-client" {
			t.Fatal("unexpected refresh request")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"access_token":"response","expires_in":3600,"token_type":"Bearer"}`))}, nil
	})}
	choice, _ := ParseSelection("chirp:ru:Charon")
	g, err := NewGoogleVoice(t.Context(), choice, 0)
	if err != nil || g.project != "reading" {
		t.Fatal(err)
	}
	for range 2 {
		token, err := g.tokens.Token()
		if err != nil || token.AccessToken != "response" {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatal("did not reuse the access token")
	}
}
