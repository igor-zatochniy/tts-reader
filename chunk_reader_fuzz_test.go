package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	bookpkg "github.com/igor-zatochniy/tts-reader/internal/book"
	chunkpkg "github.com/igor-zatochniy/tts-reader/internal/chunk"
	progresspkg "github.com/igor-zatochniy/tts-reader/internal/progress"
	"github.com/igor-zatochniy/tts-reader/internal/tts"
)

const maxFuzzInputSize = 64 << 10

func FuzzChunkReader(f *testing.F) {
	f.Add([]byte("Hello, world! Next sentence."), 16)
	f.Add([]byte("Привіт, світе! Наступне речення."), 16)
	f.Add([]byte("Emoji 😀 text. Кирилиця."), 12)
	f.Add([]byte{0xff, 0xfe, 0xfd}, 8)

	f.Fuzz(func(t *testing.T, data []byte, limit int) {
		if len(data) > maxFuzzInputSize {
			t.Skip("fuzz input is intentionally bounded for fast local runs")
		}
		limit = normalizeFuzzLimit(limit)

		reader, err := chunkpkg.NewStreamingReader(bytes.NewReader(data), 0, limit)
		if err != nil {
			t.Fatalf("NewStreamingChunkReader returned unexpected error: %v", err)
		}

		var joined bytes.Buffer
		wantStart := int64(0)
		for {
			chunk, err := reader.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatalf("input failed: %v", err)
			}
			if chunk.StartByte != wantStart {
				t.Fatalf("chunk start mismatch: got %d, want %d", chunk.StartByte, wantStart)
			}
			if chunk.EndByte <= chunk.StartByte {
				t.Fatalf("invalid chunk byte range: start=%d end=%d", chunk.StartByte, chunk.EndByte)
			}
			if !utf8.ValidString(chunk.Text) {
				t.Fatalf("chunk text is not valid UTF-8: %q", chunk.Text)
			}
			joined.WriteString(chunk.Text)
			wantStart = chunk.EndByte
		}

		// Кожен пошкоджений байт стає U+FFFD; валідний текст лишається незмінним.
		if joined.String() != string([]rune(string(data))) {
			t.Fatalf("chunks do not reconstruct original input")
		}
		if wantStart != int64(len(data)) {
			t.Fatalf("final byte position mismatch: got %d, want %d", wantStart, len(data))
		}
	})
}

func FuzzUTF8Boundary(f *testing.F) {
	f.Add([]byte("Hello"), int64(0))
	f.Add([]byte("Аудіо"), int64(1))
	f.Add([]byte("Аудіо"), int64(2))
	f.Add([]byte("Emoji 😀 text"), int64(7))
	f.Add([]byte{0xff, 0x80, 'a'}, int64(1))

	f.Fuzz(func(t *testing.T, data []byte, pos int64) {
		if len(data) > maxFuzzInputSize {
			t.Skip("fuzz input is intentionally bounded for fast local runs")
		}
		path := writeFuzzFile(t, data)
		got, err := chunkpkg.IsFileUTF8Boundary(path, pos, int64(len(data)))
		if err != nil {
			t.Fatalf("isFileUTF8Boundary returned error: %v", err)
		}

		want := expectedUTF8Boundary(data, pos)
		if got != want {
			t.Fatalf("boundary mismatch for pos=%d: got %v, want %v", pos, got, want)
		}
	})
}

func FuzzProgressLoad(f *testing.F) {
	f.Add([]byte("Hello, world!"), []byte{0})
	f.Add([]byte("Аудіо"), []byte{1})
	f.Add([]byte("Emoji 😀."), []byte{6})
	f.Add([]byte{}, []byte(`{}`))
	f.Add([]byte{0xff, 0x80, 'a'}, []byte{2})
	f.Add([]byte("Hello"), []byte(`{"version":4,"last_position":-1,"position_unit":"bytes (UTF-8)"}`))
	f.Add([]byte("Hello"), []byte(`not-json`))

	f.Fuzz(func(t *testing.T, bookData []byte, progressData []byte) {
		if len(bookData) > maxFuzzInputSize || len(progressData) > maxFuzzInputSize {
			t.Skip("fuzz input is intentionally bounded for fast local runs")
		}

		// Валідне відновлення обов'язкове для кожного input, навіть якщо JSON пошкоджений.
		bookData = bytes.ToValidUTF8(bookData, []byte("\uFFFD"))
		app, progressBook := newProgressLoadFixture(t, bookData)
		boundaries := []int64{0}
		for offset := range string(bookData) {
			if offset != 0 {
				boundaries = append(boundaries, int64(offset))
			}
		}
		var selector [8]byte
		copy(selector[:], progressData)
		position := boundaries[binary.LittleEndian.Uint64(selector[:])%uint64(len(boundaries))]
		assertProgressRestore(t, app, progressBook, position)
		assertProgressRestore(t, app, progressBook, progressBook.Size)

		// Сирий JSON перевіряємо окремо, без виправлення його identity-полів.
		pos, hasSave, err := loadProgressData(t, app, progressData)
		if err != nil {
			return
		}
		if !hasSave {
			if pos != 0 {
				t.Fatalf("progress without save must return zero position, got %d", pos)
			}
			return
		}
		if pos < 0 || pos >= int64(len(bookData)) {
			t.Fatalf("loaded position is outside readable range: %d of %d", pos, len(bookData))
		}
		if !utf8.Valid(bookData[:pos]) {
			t.Fatalf("loaded position is inside UTF-8 rune: %d", pos)
		}
	})
}

func FuzzStartPosition(f *testing.F) {
	f.Add([]byte("Chapter one. Chapter two."), "Chapter two")
	f.Add([]byte("Перший розділ. Другий розділ."), "Другий")
	f.Add([]byte("Emoji 😀 chapter."), "😀")
	f.Add([]byte{0xff, 0xfe, 0xfd}, "bad")
	f.Add([]byte("Hello"), string([]byte{0xff}))

	f.Fuzz(func(t *testing.T, bookData []byte, phrase string) {
		if len(bookData) > maxFuzzInputSize || len(phrase) > 1024 {
			t.Skip("fuzz input is intentionally bounded for fast local runs")
		}

		path := writeFuzzFile(t, bookData)
		pos, found, err := chunkpkg.FindPhraseOffset(path, phrase)
		if err != nil {
			if utf8.Valid(bookData) && utf8.ValidString(phrase) {
				t.Fatalf("valid inputs returned error: %v", err)
			}
			return
		}
		if !found {
			if utf8.Valid(bookData) && utf8.ValidString(phrase) && strings.Contains(string(bookData), phrase) {
				t.Fatalf("phrase exists but was not found: %q", phrase)
			}
			return
		}

		if pos < 0 || pos > int64(len(bookData)) {
			t.Fatalf("found position is outside book: %d of %d", pos, len(bookData))
		}
		ok, err := chunkpkg.IsFileUTF8Boundary(path, pos, int64(len(bookData)))
		if err != nil {
			t.Fatalf("failed to validate found position boundary: %v", err)
		}
		if !ok {
			t.Fatalf("found position is inside UTF-8 rune: %d", pos)
		}
		if phrase == "" {
			if pos != 0 {
				t.Fatalf("empty phrase must resolve to zero, got %d", pos)
			}
			return
		}
		if utf8.Valid(bookData) && utf8.ValidString(phrase) {
			start := int(pos)
			end := start + len(phrase)
			if end > len(bookData) || string(bookData[start:end]) != phrase {
				t.Fatalf("found position does not point to phrase: pos=%d phrase=%q", pos, phrase)
			}
		}
	})
}

func normalizeFuzzLimit(limit int) int {
	if limit < 0 {
		limit = -limit
	}
	return limit%512 + 1
}

func expectedUTF8Boundary(data []byte, pos int64) bool {
	if pos < 0 || pos > int64(len(data)) {
		return false
	}
	if pos == 0 || pos == int64(len(data)) {
		return true
	}
	// Еталон — послідовне декодування: range рахує кожен пошкоджений байт окремо.
	for offset := range string(data) {
		if int64(offset) == pos {
			return true
		}
	}
	return false
}

func writeFuzzFile(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "book.txt")
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatalf("failed to write fuzz file: %v", err)
	}
	return path
}

func mustProgressJSON(t testing.TB, progress progresspkg.Progress) []byte {
	t.Helper()
	data, err := json.Marshal(progress)
	if err != nil {
		t.Fatalf("failed to marshal progress seed: %v", err)
	}
	return data
}

func newProgressLoadFixture(t *testing.T, data []byte) (*App, bookpkg.Book) {
	t.Helper()
	path := writeFuzzFile(t, data)
	identity, err := bookpkg.InspectFile(path)
	if err != nil {
		t.Fatalf("не вдалося отримати реальну identity книги: %v", err)
	}
	savePath := filepath.Join(filepath.Dir(path), "progress.json")
	return &App{
		cfg:    tts.Config{BookFile: path, SaveFile: savePath},
		book:   identity,
		stdout: io.Discard,
		stderr: io.Discard,
	}, progresspkg.BookForProgress(path, savePath, identity)
}

func loadProgressData(t *testing.T, app *App, data []byte) (int64, bool, error) {
	t.Helper()
	if err := os.WriteFile(app.cfg.SaveFile, data, 0600); err != nil {
		t.Fatalf("не вдалося записати progress fixture: %v", err)
	}
	return app.loadProgress(app.book)
}

func assertProgressRestore(t *testing.T, app *App, progressBook bookpkg.Book, position int64) {
	t.Helper()
	p := progresspkg.ProgressForBook(progressBook, position)
	got, hasSave, err := loadProgressData(t, app, mustProgressJSON(t, p))
	wantPosition, wantSave := position, true
	if position == progressBook.Size {
		wantPosition, wantSave = 0, false
	}
	if err != nil || got != wantPosition || hasSave != wantSave {
		t.Fatalf("відновлення позиції %d: отримано (%d, %v, %v), очікувалося (%d, %v, nil)",
			position, got, hasSave, err, wantPosition, wantSave)
	}
}
