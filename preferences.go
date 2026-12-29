package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"

	"github.com/igor-zatochniy/tts-reader/internal/progress"
)

const (
	preferencesFile    = "preferences.json"
	preferencesBackup  = "preferences.backup.json"
	preferencesDamaged = "preferences.damaged.json"
	bookmarkLimit      = 100
)

var (
	errPreferencesChanged = errors.New("preferences changed since they were read")
	errPreferencesBusy    = errors.New("preferences are being saved by another window")
	errBookmarkLimit      = errors.New("bookmark limit reached")
)

// savedPreferences — те, що бачить панель. tag описує саме файл на диску, навіть
// якщо він пошкоджений і панель отримала резервну копію.
type savedPreferences struct {
	data      []byte
	tag       string
	recovered string // "backup" або "empty", якщо основний файл пошкоджено.
}

func preferencesTag(data []byte) string { return `"` + digest(data) + `"` }

func validPreferences(data []byte) bool {
	var fields map[string]any
	if !utf8.Valid(data) || json.Unmarshal(data, &fields) != nil || fields == nil {
		return false
	}
	// Відсутні поля старих версій допустимі. Якщо колекція є, панель має
	// прочитати її без втрат, перш ніж файл може стати резервною копією.
	for key, value := range fields {
		switch key {
		case "marks", "favorites", "finished", "recent":
			items, ok := value.([]any)
			if !ok {
				return false
			}
			for _, item := range items {
				if key == "marks" {
					if !validBookmark(item) {
						return false
					}
				} else if _, ok := item.(string); !ok {
					return false
				}
			}
		case "profiles":
			profiles, ok := value.(map[string]any)
			if !ok {
				return false
			}
			for _, profile := range profiles {
				if _, ok := profile.(map[string]any); !ok {
					return false
				}
			}
		}
	}
	return true
}

func validBookmark(item any) bool {
	mark, ok := item.(map[string]any)
	if !ok {
		return false
	}
	key, _ := mark["key"].(string)
	offset, ok := mark["byte"].(float64)
	if key == "" || !ok || offset < 0 || offset >= 1<<53 || math.Trunc(offset) != offset {
		return false
	}
	for _, field := range []string{"name", "note", "label"} {
		if value, exists := mark[field]; exists {
			if _, ok := value.(string); !ok {
				return false
			}
		}
	}
	return true
}

// Помилка читання повертається панелі як помилка: порожні налаштування замість неї
// призвели б до втрати закладок і нотаток під час наступного запису.
func (l *library) readPreferences() (savedPreferences, error) {
	data, err := readLibraryFile(filepath.Join(l.dir, preferencesFile))
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return savedPreferences{}, err
	}
	saved := savedPreferences{data: data}
	if !missing {
		saved.tag = preferencesTag(data)
		if validPreferences(data) {
			return saved, nil
		}
	}
	backup, err := readLibraryFile(filepath.Join(l.dir, preferencesBackup))
	switch {
	case err == nil && validPreferences(backup):
		saved.data, saved.recovered = backup, "backup"
	case err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, progress.ErrFormat):
		return savedPreferences{}, err
	default:
		saved.data = []byte("{}")
		if !missing {
			saved.recovered = "empty"
		}
	}
	return saved, nil
}

func bookmarkCount(data []byte) int {
	var prefs struct {
		Marks []json.RawMessage `json:"marks"`
	}
	if json.Unmarshal(data, &prefs) != nil {
		return 0
	}
	return len(prefs.Marks)
}

// writePreferences замінює лише ту версію, яку панель справді бачила. Lease охоплює
// перевірку й запис, бо друге вікно може належати іншому процесу.
func (l *library) writePreferences(data []byte, expected string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	path := filepath.Join(l.dir, preferencesFile)
	lease, err := progress.AcquireLease(path)
	for attempt := 0; errors.Is(err, progress.ErrInUse) && attempt < 40; attempt++ {
		time.Sleep(25 * time.Millisecond)
		lease, err = progress.AcquireLease(path)
	}
	if errors.Is(err, progress.ErrInUse) {
		return "", errPreferencesBusy
	}
	if err != nil {
		return "", err
	}
	defer lease.Close()

	current, err := readLibraryFile(path)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return "", err
	}
	tag := ""
	if !missing {
		tag = preferencesTag(current)
	}
	if tag != expected {
		return "", errPreferencesChanged
	}
	// У старих версіях дві вкладки могли перевищити ліміт. Залишаємо
	// такі закладки доступними для редагування й видалення.
	if n := bookmarkCount(data); n > bookmarkLimit {
		saved, err := l.readPreferences()
		if err != nil {
			return "", err
		}
		if n > bookmarkCount(saved.data) {
			return "", errBookmarkLimit
		}
	}
	if !missing && !bytes.Equal(current, data) {
		keep := preferencesBackup
		if !validPreferences(current) {
			keep = preferencesDamaged
		}
		if err := progress.WriteFileReplace(filepath.Join(l.dir, keep), current, 0600); err != nil {
			return "", err
		}
	}
	if err := progress.WriteFileReplace(path, data, 0600); err != nil {
		return "", err
	}
	return preferencesTag(data), nil
}

func (l *library) preferences(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		saved, err := l.readPreferences()
		if err != nil {
			writeAPIError(w, err)
			return
		}
		if saved.tag != "" {
			w.Header().Set("ETag", saved.tag)
		}
		if saved.recovered != "" {
			w.Header().Set("X-Folio-Recovered", saved.recovered)
		}
		writeJSON(w, 200, json.RawMessage(saved.data))
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSONBodySize))
	if err != nil || !validPreferences(data) {
		writeAPIError(w, ErrInvalidJSON)
		return
	}
	tag, err := l.writePreferences(data, r.Header.Get("If-Match"))
	switch {
	case errors.Is(err, errPreferencesChanged):
		writeError(w, http.StatusPreconditionFailed, "preferences_changed", "Another window saved newer settings.")
	case errors.Is(err, errBookmarkLimit):
		writeError(w, http.StatusUnprocessableEntity, "bookmark_limit", "Remove a bookmark before adding another one.")
	case errors.Is(err, errPreferencesBusy):
		writeError(w, http.StatusServiceUnavailable, "preferences_busy", "Another window is saving settings.")
	case err != nil:
		writeAPIError(w, err)
	default:
		w.Header().Set("ETag", tag)
		w.WriteHeader(http.StatusNoContent)
	}
}
