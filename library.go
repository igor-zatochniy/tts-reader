package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/igor-zatochniy/tts-reader/internal/book"
	"github.com/igor-zatochniy/tts-reader/internal/playback"
	"github.com/igor-zatochniy/tts-reader/internal/progress"
	"github.com/igor-zatochniy/tts-reader/internal/tts"
)

//go:embed editions/*.txt
var classics embed.FS

const maxImport = 16 << 20

type edition struct {
	Key      string `json:"key"`
	Title    string `json:"title"`
	Author   string `json:"author"`
	Size     int64  `json:"size"`
	Position int64  `json:"position"`
	Added    int64  `json:"added"`
	HasCover bool   `json:"hasCover,omitempty"`
}

type library struct {
	dir string
	mu  sync.Mutex
}

func newLibrary() *library {
	root, err := os.UserCacheDir()
	if err != nil {
		return &library{}
	}
	return &library{dir: filepath.Join(root, "tts-reader", "library")}
}

func digest(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func validKey(key string) bool {
	if len(key) != 64 {
		return false
	}
	_, err := hex.DecodeString(key)
	return err == nil && strings.ToLower(key) == key
}

func (l *library) path(key string) string { return filepath.Join(l.dir, key+".txt") }

// Назва книги ніколи не стає частиною шляху. Однаковий текст має одну копію і спільний прогрес.
func (l *library) importText(title string, data []byte) (edition, error) {
	key := digest(data)
	item := edition{Key: key, Title: title, Size: int64(len(data))}
	if err := l.materialize(item, data); err != nil {
		return edition{}, err
	}
	if _, ok := builtins[key]; !ok {
		if err := progress.WriteFileReplace(filepath.Join(l.dir, key+".title"), []byte(title), 0600); err != nil {
			return edition{}, err
		}
	} else {
		item = builtins[key]
	}
	return item, nil
}

func (l *library) materialize(item edition, data []byte) error {
	path := l.path(item.Key)
	info, err := os.Lstat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		if !info.Mode().IsRegular() {
			return book.ErrNotReadable
		}
		// Пошкоджену копію замінюємо: data вже збігається з ключем.
		if _, err := l.content(item.Key); err == nil {
			return nil
		}
	}
	return progress.WriteFileReplace(path, data, 0600)
}

func (l *library) content(key string) ([]byte, error) {
	if !validKey(key) {
		return nil, book.ErrNotFound
	}
	path := l.path(key)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxImport {
		return nil, book.ErrNotReadable
	}
	data, err := os.ReadFile(path)
	if err != nil || digest(data) != key {
		return nil, book.ErrModified
	}
	return data, nil
}

var originals = []struct{ file, title, author string }{
	{"215", "The Call of the Wild", "Jack London"},
	{"1342", "Pride and Prejudice", "Jane Austen"},
	{"35", "The Time Machine", "H. G. Wells"},
	{"64317", "The Great Gatsby", "F. Scott Fitzgerald"},
	{"17396", "The Secret Garden", "Frances Hodgson Burnett"},
	{"2701", "Moby Dick", "Herman Melville"},
}

var builtins, order = func() (map[string]edition, []string) {
	items := make(map[string]edition)
	var keys []string
	for _, b := range originals {
		data, err := classics.ReadFile("editions/" + b.file + ".txt")
		if err != nil {
			panic(err)
		}
		key := digest(data)
		items[key] = edition{Key: key, Title: b.title, Author: b.author, Size: int64(len(data))}
		keys = append(keys, key)
	}
	return items, keys
}()

func (l *library) list() ([]edition, error) {
	var items []edition
	for _, key := range order {
		items = append(items, builtins[key])
	}
	entries, err := os.ReadDir(l.dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, entry := range entries {
		key, ok := strings.CutSuffix(entry.Name(), ".title")
		if !ok || !validKey(key) {
			continue
		}
		if _, exists := builtins[key]; exists {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 1024 {
			continue
		}
		title, err := os.ReadFile(filepath.Join(l.dir, entry.Name()))
		if err != nil {
			continue
		}
		text, err := os.Lstat(l.path(key))
		if err != nil || !text.Mode().IsRegular() || text.Size() > maxImport {
			continue
		}
		cover, err := os.Lstat(filepath.Join(l.dir, key+".jpg"))
		hasCover := err == nil && cover.Mode().IsRegular() && cover.Size() <= maxJSONBodySize
		items = append(items, edition{Key: key, Title: string(title), Size: text.Size(), Added: info.ModTime().UnixMilli(), HasCover: hasCover})
	}
	imported := items[len(order):]
	sort.SliceStable(imported, func(i, j int) bool { return imported[i].Added > imported[j].Added })
	for i := range items {
		it := &items[i]
		// Каталог лише відображає позицію. Перед запуском менеджер повторно перевіряє її під lease.
		data, err := progress.ReadFile(book.DefaultProgressPath(l.path(it.Key)))
		var p progress.Progress
		if err == nil && json.Unmarshal(data, &p) == nil && p.Version == progress.Version && p.PositionUnit == progress.Unit && p.BookFingerprint == it.Key && p.BookSize == it.Size && p.LastPosition > 0 && p.LastPosition <= it.Size {
			it.Position = p.LastPosition
		}
	}
	return items, nil
}

// Внутрішні маршрути панелі не приймають шляхів і не читають довільні файли через BookStore.
func (api *LocalAPI) libraryRequest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if api.token == "" || !api.authorized(r) {
		writeError(w, 401, "api_token_required", "API token is required")
		return
	}
	l := api.shelf
	if l.dir == "" {
		writeAPIError(w, book.ErrNotReadable)
		return
	}
	switch {
	case r.URL.Path == "/library/cover":
		l.cover(w, r)
	case r.Method == "POST" && r.URL.Path == "/library/restart":
		var input struct {
			playback.StartRequest
			Target *int64 `json:"target"`
			Play   bool   `json:"play"`
		}
		if err := readJSON(w, r, &input); err != nil {
			writeAPIError(w, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		s, err := api.playback.RestartContext(ctx, input.StartRequest, input.Target, input.Play)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writePlaybackSnapshot(w, 200, s)
	case r.Method == "POST" && r.URL.Path == "/library/preview":
		api.previewVoice(w, r)
	case r.Method == "POST" && r.URL.Path == "/library/resume":
		var selection playback.ResumeSelection
		if err := readJSON(w, r, &selection); err != nil || selection.BookID == "" {
			writeAPIError(w, ErrInvalidJSON)
			return
		}
		s, err := api.playback.ResumeFor(selection)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writePlaybackSnapshot(w, http.StatusOK, s)
	case r.Method == "PUT" && r.URL.Path == "/library/mini" && api.mini != nil:
		var input struct {
			Enabled *bool `json:"enabled"`
			Pinned  bool  `json:"pinned"`
		}
		if err := readJSON(w, r, &input); err != nil || input.Enabled == nil {
			writeAPIError(w, ErrInvalidJSON)
			return
		}
		api.mini(*input.Enabled, input.Pinned)
		w.WriteHeader(http.StatusNoContent)
	case r.Method == "GET" && r.URL.Path == "/library/books":
		items, err := l.list()
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, 200, items)
	case r.Method == "POST" && r.URL.Path == "/library/import":
		title := strings.TrimSpace(r.URL.Query().Get("title"))
		if title == "" {
			writeError(w, 400, "invalid_title", "Enter a title.")
			return
		}
		if len(title) > 512 || !utf8.ValidString(title) {
			writeError(w, 400, "invalid_title", "Enter a shorter title.")
			return
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImport))
		if err != nil {
			writeError(w, 413, "too_large", "Choose a text file up to 16 MB.")
			return
		}
		data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
		if len(bytes.TrimSpace(data)) == 0 || bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
			writeAPIError(w, book.ErrNotUTF8)
			return
		}
		l.mu.Lock()
		item, err := l.importText(title, data)
		l.mu.Unlock()
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, 201, item)
	case r.Method == "DELETE" && r.URL.Path == "/library/book":
		key := r.URL.Query().Get("key")
		if _, classic := builtins[key]; classic || !validKey(key) {
			writeAPIError(w, book.ErrNotFound)
			return
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		title := filepath.Join(l.dir, key+".title")
		if info, err := os.Lstat(title); err != nil || !info.Mode().IsRegular() {
			writeAPIError(w, book.ErrNotFound)
			return
		}
		lease, err := progress.AcquireLease(book.DefaultProgressPath(l.path(key)))
		if err != nil {
			writeAPIError(w, err)
			return
		}
		defer lease.Close()
		// Вміст не перевіряємо: пошкоджену копію теж треба вміти видалити.
		if info, err := os.Lstat(l.path(key)); err == nil && !info.Mode().IsRegular() {
			writeAPIError(w, book.ErrNotReadable)
			return
		}
		if err := os.Remove(l.path(key)); err != nil && !errors.Is(err, os.ErrNotExist) {
			writeAPIError(w, err)
			return
		}
		if err := os.Remove(title); err != nil {
			writeAPIError(w, err)
			return
		}
		if err := os.Remove(filepath.Join(l.dir, key+".jpg")); err != nil && !errors.Is(err, os.ErrNotExist) {
			writeAPIError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case r.Method == "POST" && r.URL.Path == "/library/open":
		key := r.URL.Query().Get("key")
		if !validKey(key) {
			writeAPIError(w, book.ErrNotFound)
			return
		}
		items, err := l.list()
		if err != nil {
			writeAPIError(w, err)
			return
		}
		for i, item := range items {
			if item.Key != key {
				continue
			}
			if i < len(order) {
				data, _ := classics.ReadFile("editions/" + originals[i].file + ".txt")
				if err := l.materialize(item, data); err != nil {
					writeAPIError(w, err)
					return
				}
			}
			text, err := l.content(key)
			if err != nil {
				writeAPIError(w, err)
				return
			}
			b, err := api.store.AddContext(r.Context(), book.AddRequest{Path: l.path(key), Title: item.Title})
			if err != nil {
				writeAPIError(w, err)
				return
			}
			if b.File.Fingerprint != key {
				writeAPIError(w, book.ErrModified)
				return
			}
			writeJSON(w, 200, map[string]any{"id": b.ID, "text": string(text), "position": item.Position, "recovered": setAsideDamagedPlace(b)})
			return
		}
		writeAPIError(w, book.ErrNotFound)
	case r.Method == "PUT" && r.URL.Path == "/library/fullscreen":
		var input struct {
			Enabled *bool `json:"enabled"`
		}
		if err := readJSON(w, r, &input); err != nil || input.Enabled == nil {
			writeAPIError(w, ErrInvalidJSON)
			return
		}
		if api.fullscreen != nil {
			api.fullscreen(*input.Enabled)
		}
		w.WriteHeader(http.StatusNoContent)
	case r.Method == "PUT" && r.URL.Path == "/library/volume":
		var input struct {
			Volume *int `json:"volume"`
		}
		if err := readJSON(w, r, &input); err != nil || input.Volume == nil {
			writeAPIError(w, ErrInvalidJSON)
			return
		}
		if err := api.playback.SetVolume(r.Context(), *input.Volume); err != nil {
			writeAPIError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case r.URL.Path == "/library/preferences" && (r.Method == "GET" || r.Method == "PUT"):
		l.preferences(w, r)
	default:
		http.NotFound(w, r)
	}
}

// Пошкоджений файл позиції назавжди заблокував би Play: книгу з каталогу не можна
// перевстановити, а його вміст уже не прочитати. Відкладаємо файл поруч, і панель
// повертає місце з налаштувань. Новіший формат або чужу позицію не чіпаємо.
func setAsideDamagedPlace(b book.Book) bool {
	if _, err := os.Lstat(b.SaveFile); err != nil {
		return false
	}
	lease, err := progress.AcquireLease(b.SaveFile)
	if err != nil {
		return false // Книга вже звучить, тобто файл прочитано.
	}
	defer lease.Close()
	_, err = progress.JSONProgressStore{}.Load(b, b.Size)
	if !errors.Is(err, progress.ErrDamaged) && !errors.Is(err, progress.ErrPositionOutside) && !errors.Is(err, progress.ErrPositionInside) {
		return false
	}
	return os.Rename(b.SaveFile, strings.TrimSuffix(b.SaveFile, ".json")+".damaged.json") == nil
}

// Нотатки й цитати можуть перевищити 64 КіБ. Ліміт файлу прогресу не змінюємо.
func readLibraryFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxJSONBodySize {
		return nil, progress.ErrFormat
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxJSONBodySize+1))
	if len(data) > maxJSONBodySize {
		return nil, progress.ErrFormat
	}
	return data, err
}

func (l *library) cover(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("key")
	if _, classic := builtins[key]; classic || !validKey(key) {
		writeAPIError(w, book.ErrNotFound)
		return
	}
	var data []byte
	if r.Method == "PUT" {
		var err error
		data, err = io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSONBodySize))
		cfg, decodeErr := jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil || decodeErr != nil || cfg.Width != 480 || cfg.Height != 720 {
			writeError(w, 400, "invalid_cover", "Choose a different cover image.")
			return
		}
		if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
			writeError(w, 400, "invalid_cover", "Could not read this image.")
			return
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if info, err := os.Lstat(filepath.Join(l.dir, key+".title")); err != nil || !info.Mode().IsRegular() {
		writeAPIError(w, book.ErrNotFound)
		return
	}
	path := filepath.Join(l.dir, key+".jpg")
	switch r.Method {
	case "GET":
		data, err := readLibraryFile(path)
		if err != nil {
			writeAPIError(w, book.ErrNotFound)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(data)
		return
	case "PUT":
		if err := progress.WriteFileReplace(path, data, 0600); err != nil {
			writeAPIError(w, err)
			return
		}
	case "DELETE":
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			writeAPIError(w, err)
			return
		}
	default:
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (api *LocalAPI) previewVoice(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Voice  string `json:"voice"`
		Rate   int    `json:"rate"`
		Volume *int   `json:"volume"`
		Sample string `json:"sample"`
	}
	if err := readJSON(w, r, &input); err != nil || len(input.Voice) > 512 || utf8.RuneCountInString(input.Sample) > 96 || strings.TrimSpace(input.Sample) == "" {
		writeAPIError(w, ErrInvalidJSON)
		return
	}
	if _, err := playback.ValidateStartRequest(playback.StartRequest{BookID: "preview", Rate: input.Rate, Volume: input.Volume}); err != nil {
		writeAPIError(w, err)
		return
	}
	if api.playback.Snapshot().State == playback.Playing || !api.previewing.CompareAndSwap(false, true) {
		writeAPIError(w, playback.ErrActive)
		return
	}
	defer api.previewing.Store(false)
	timeout := 20 * time.Second
	if tts.IsNeural(input.Voice) {
		// Cold model loads and Google authentication can exceed the SAPI limit.
		timeout = time.Minute
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	engine := api.engines(tts.Config{Voice: input.Voice, Rate: input.Rate, Volume: input.Volume, TTSTimeout: timeout})
	if live, ok := engine.(tts.LiveEngine); ok {
		defer live.Close()
	}
	if err := engine.Speak(ctx, input.Sample); tts.VoiceErrorCode(err) != "" {
		code := tts.VoiceErrorCode(err)
		writeError(w, http.StatusUnprocessableEntity, code, publicErrorMessageForCode(code))
		return
	} else if err != nil {
		writeError(w, 500, "preview_failed", "Could not play the sample with this voice.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
