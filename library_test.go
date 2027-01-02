package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"os"
	"strings"
	"testing"

	"github.com/igor-zatochniy/tts-reader/internal/book"
	"github.com/igor-zatochniy/tts-reader/internal/progress"
	"github.com/igor-zatochniy/tts-reader/internal/tts"
)

func TestLibraryPrivacyAndOfflineEditions(t *testing.T) {
	api := newTestLocalAPI(t, nil)
	api.shelf.dir = t.TempDir()
	routes := api.Routes()
	for _, request := range [][2]string{{"GET", "/library/books"}, {"GET", "/library/preferences"}, {"POST", "/library/open?key=" + order[0]}, {"DELETE", "/library/book?key=" + order[0]}} {
		assertErrorCode(t, performJSONWithoutToken(t, routes, request[0], request[1], nil), 401, "api_token_required")
	}
	for _, key := range order {
		rec := performJSON(t, routes, "POST", "/library/open?key="+key, nil)
		var item struct{ ID, Text string }
		decodeJSON(t, rec, &item)
		if rec.Code != 200 || item.ID == "" || digest([]byte(item.Text)) != key {
			t.Fatalf("некоректна вбудована книга %s", key)
		}
	}
	for _, key := range []string{order[0], "../book", "C:%5Cbook.txt", strings.Repeat("b", 64)} {
		assertErrorCode(t, performJSON(t, routes, "DELETE", "/library/book?key="+key, nil), 404, "book_not_found")
	}
}

func TestImportExplainsABadTitle(t *testing.T) {
	api := newTestLocalAPI(t, nil)
	api.shelf.dir = t.TempDir()
	for title, want := range map[string]string{"": "Enter a title.", "%20%20": "Enter a title.", strings.Repeat("a", 513): "Enter a shorter title."} {
		rec := performRawJSON(t, api.Routes(), "POST", "/library/import?title="+title, "Текст.")
		body := rec.Body.String()
		assertErrorCode(t, rec, 400, "invalid_title")
		if !strings.Contains(body, want) {
			t.Fatalf("назва %q: %s", title, body)
		}
	}
}

func TestLibraryCopiesAreBoundToContent(t *testing.T) {
	api := newTestLocalAPI(t, nil)
	api.shelf.dir = t.TempDir()
	routes := api.Routes()
	text := "Розділ 1. Тестова книга."
	for _, bad := range []string{"", "  ", "\x00test", "\xff\xfe"} {
		assertErrorCode(t, performRawJSON(t, routes, "POST", "/library/import?title=test", bad), 400, "book_not_utf8")
	}
	var item edition
	for i := 0; i < 2; i++ {
		rec := performRawJSON(t, routes, "POST", "/library/import?title=..%2Ftest", "\ufeff"+text)
		decodeJSON(t, rec, &item)
		if rec.Code != 201 || item.Key != digest([]byte(text)) {
			t.Fatal("помилка імпорту")
		}
	}
	items, err := api.shelf.list()
	if err != nil || len(items) != len(originals)+1 {
		t.Fatalf("отримано дублікати: %v", err)
	}
	path := api.shelf.path(item.Key)
	lease, err := progress.AcquireLease(book.DefaultProgressPath(path))
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	endpoint := "/library/book?key=" + item.Key
	assertErrorCode(t, performJSON(t, routes, "DELETE", endpoint, nil), 409, "progress_in_use")
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	assertErrorCode(t, performJSON(t, routes, "POST", "/library/open?key="+item.Key, nil), 409, "book_modified")
	// Пошкоджену копію можна відновити з оригіналу або видалити.
	if rec := performRawJSON(t, routes, "POST", "/library/import?title=test", text); rec.Code != 201 {
		t.Fatalf("копію не відновлено: %d", rec.Code)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != text {
		t.Fatalf("вміст не відновлено: %q, %v", data, err)
	}
	if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if rec := performJSON(t, routes, "DELETE", endpoint, nil); rec.Code != 204 {
		t.Fatalf("копію не видалено: %d", rec.Code)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("копія залишилася на диску")
	}
}

func TestDamagedClassicIsRestored(t *testing.T) {
	api := newTestLocalAPI(t, nil)
	api.shelf.dir = t.TempDir()
	path := api.shelf.path(order[0])
	if err := os.WriteFile(path, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	if rec := performJSON(t, api.Routes(), "POST", "/library/open?key="+order[0], nil); rec.Code != 200 {
		t.Fatalf("вбудовану книгу не відновлено: %d", rec.Code)
	}
	if data, err := os.ReadFile(path); err != nil || digest(data) != order[0] {
		t.Fatalf("копія досі пошкоджена: %v", err)
	}
}

func TestLibraryKeepsAnExactEndBookmark(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("LOCALAPPDATA", cache)
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("HOME", cache)
	api := newTestLocalAPI(t, nil)
	api.store = book.NewStore()
	api.shelf.dir = t.TempDir()
	var item struct{ ID string }
	rec := performJSON(t, api.Routes(), "POST", "/library/open?key="+order[0], nil)
	decodeJSON(t, rec, &item)
	b, ok := api.store.Get(item.ID)
	if !ok {
		t.Fatal("book not open")
	}
	if err := progress.SaveBook(b, b.Size); err != nil {
		t.Fatal(err)
	}
	books, err := api.shelf.list()
	if err != nil {
		t.Fatal(err)
	}
	if got := books[0].Position; got != b.Size {
		t.Fatalf("end position = %d, want %d", got, b.Size)
	}
}

func TestDamagedPlaceDoesNotBlockTheBook(t *testing.T) {
	api := newTestLocalAPI(t, nil)
	api.shelf.dir = t.TempDir()
	routes := api.Routes()
	open := func() (book.Book, bool) {
		var item struct {
			ID        string
			Recovered bool
		}
		rec := performJSON(t, routes, "POST", "/library/open?key="+order[0], nil)
		decodeJSON(t, rec, &item)
		b, ok := api.store.Get(item.ID)
		if rec.Code != 200 || !ok {
			t.Fatalf("книгу не відкрито: %d", rec.Code)
		}
		return b, item.Recovered
	}
	b, recovered := open()
	if recovered {
		t.Fatal("немає чого відновлювати")
	}
	if err := progress.SaveBook(b, 500); err != nil {
		t.Fatal(err)
	}
	if _, recovered = open(); recovered {
		t.Fatal("справну позицію відкладено")
	}
	outside, _ := json.Marshal(progress.ProgressForBook(b, b.Size+1))
	for _, damaged := range []string{"", strings.Repeat("\x00", 180), `{"version":4,"last_po`, string(outside)} {
		if err := os.WriteFile(b.SaveFile, []byte(damaged), 0600); err != nil {
			t.Fatal(err)
		}
		if _, recovered = open(); !recovered {
			t.Fatalf("файл досі блокує книгу: %q", damaged)
		}
		if data, err := os.ReadFile(strings.TrimSuffix(b.SaveFile, ".json") + ".damaged.json"); err != nil || string(data) != damaged {
			t.Fatalf("пошкоджений файл не збережено: %v", err)
		}
		if at, err := (progress.JSONProgressStore{}).Load(b, b.Size); err != nil || at != 0 {
			t.Fatalf("Play досі недоступний: %d, %v", at, err)
		}
	}
	// Дані новішої версії не пошкоджені, тому залишаються на місці.
	newer := `{"version":5}`
	if err := os.WriteFile(b.SaveFile, []byte(newer), 0600); err != nil {
		t.Fatal(err)
	}
	if _, recovered = open(); recovered {
		t.Fatal("новіший формат відкладено")
	}
	if data, _ := os.ReadFile(b.SaveFile); string(data) != newer {
		t.Fatalf("новіший формат змінено: %q", data)
	}
}

func TestPreviewExplainsASilentVoice(t *testing.T) {
	routes := newTestLocalAPI(t, func(string) error { return tts.ErrSilent }).Routes()
	assertErrorCode(t, performRawJSON(t, routes, "POST", "/library/preview", `{"voice":"","rate":0,"volume":50,"sample":"Перше речення."}`), 422, "voice_silent")
}

func TestPlaybackVoiceLimits(t *testing.T) {
	routes := newTestLocalAPI(t, nil).Routes()
	for _, fields := range []string{`"rate":11`, `"rate":-11`, `"volume":101`, `"volume":-1`} {
		assertErrorCode(t, performRawJSON(t, routes, "POST", "/api/v1/playback", `{"book_id":"id",`+fields+`}`), 400, "invalid_voice_settings")
	}
}

func TestLibraryCoversStayPrivateAndFollowTheCopy(t *testing.T) {
	api := newTestLocalAPI(t, nil)
	api.shelf.dir = t.TempDir()
	routes := api.Routes()
	item, err := api.shelf.importText("Роман", []byte("Початок."))
	if err != nil {
		t.Fatal(err)
	}
	base := "/library/cover?key="
	url := base + item.Key
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		assertErrorCode(t, performJSONWithoutToken(t, routes, method, url, nil), 401, "api_token_required")
	}
	for _, key := range []string{order[0], "../file", strings.Repeat("f", 64)} {
		assertErrorCode(t, performJSON(t, routes, "GET", base+key, nil), 404, "book_not_found")
	}
	assertErrorCode(t, performRawJSON(t, routes, "PUT", url, "invalid"), 400, "invalid_cover")
	var data bytes.Buffer
	if err := jpeg.Encode(&data, image.NewGray(image.Rect(0, 0, 480, 720)), nil); err != nil {
		t.Fatal(err)
	}
	if rec := performRawJSON(t, routes, "PUT", url, data.String()); rec.Code != 204 {
		t.Fatal(rec.Body.String())
	}
	got := performJSON(t, routes, "GET", url, nil)
	if got.Code != 200 || got.Header().Get("Content-Type") != "image/jpeg" || !bytes.Equal(got.Body.Bytes(), data.Bytes()) {
		t.Fatal("cover did not round trip")
	}
	items, err := api.shelf.list()
	if err != nil || !items[len(items)-1].HasCover {
		t.Fatalf("cover missing: %v", err)
	}
	if rec := performJSON(t, routes, "DELETE", "/library/book?key="+item.Key, nil); rec.Code != 204 {
		t.Fatal(rec.Body.String())
	}
	if _, err := api.shelf.importText("Роман", []byte("Початок.")); err != nil {
		t.Fatal(err)
	}
	assertErrorCode(t, performJSON(t, routes, "GET", url, nil), 404, "book_not_found")
}

func TestLibraryVoicePreviewDoesNotStartPlayback(t *testing.T) {
	var sample string
	api := newTestLocalAPI(t, func(s string) error { sample = s; return nil })
	api.shelf.dir = t.TempDir()
	routes := api.Routes()
	for _, path := range []string{"/library/preview", "/library/restart"} {
		assertErrorCode(t, performJSONWithoutToken(t, routes, "POST", path, nil), 401, "api_token_required")
	}
	assertErrorCode(t, performRawJSON(t, routes, "POST", "/library/preview", `{"sample":"one","rate":11}`), 400, "invalid_voice_settings")
	before := api.playback.Snapshot()
	rec := performRawJSON(t, routes, "POST", "/library/preview", `{"sample":"Ще одне речення.","rate":2,"volume":0}`)
	if rec.Code != 204 || sample != "Ще одне речення." || api.playback.Snapshot() != before {
		t.Fatalf("preview: %d %q", rec.Code, sample)
	}
}

func TestPreferencesWithLongBookmarks(t *testing.T) {
	api := newTestLocalAPI(t, nil)
	api.shelf.dir = t.TempDir()
	routes := api.Routes()
	body := `{"note":"` + strings.Repeat("Ї", 40000) + `"}`
	if rec := performRawJSON(t, routes, "PUT", "/library/preferences", body); rec.Code != 204 {
		t.Fatal(rec.Body.String())
	}
	if rec := performJSON(t, routes, "GET", "/library/preferences", nil); strings.TrimSpace(rec.Body.String()) != body {
		t.Fatal("truncated notes")
	}
}
