package playback

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/igor-zatochniy/tts-reader/internal/tts"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(data)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestPlaybackFailureReasonIsLogged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "book.txt")
	if err := os.WriteFile(path, []byte("Книга."), 0600); err != nil {
		t.Fatal(err)
	}
	var logged lockedBuffer
	previous := log.Writer()
	log.SetOutput(&logged)
	defer log.SetOutput(previous)

	manager := NewManager(func(tts.Config) tts.Engine {
		return &testEngine{speakContext: func(context.Context, string) error {
			return errors.New("voice is not installed")
		}}
	}, time.Second, NewEventBroker())
	registered := mustBook(t, path)
	if _, err := manager.Start(registered, StartRequest{BookID: registered.ID}); err != nil {
		t.Fatal(err)
	}
	if snapshot := waitState(t, manager, Failed); snapshot.ErrorCode != "internal_error" {
		t.Fatalf("неочікуваний snapshot: %#v", snapshot)
	}
	// Запис іде одразу після зміни стану, вже без блокування менеджера.
	for deadline := time.Now().Add(3 * time.Second); !strings.Contains(logged.String(), "voice is not installed"); {
		if time.Now().After(deadline) {
			t.Fatalf("причина збою не потрапила в журнал: %q", logged.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}
