package main

import (
	"os"
	"strings"
	"testing"

	"github.com/igor-zatochniy/tts-reader/internal/book"
	"github.com/igor-zatochniy/tts-reader/internal/progress"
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
	assertErrorCode(t, performJSON(t, routes, "DELETE", endpoint, nil), 409, "book_modified")
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	if rec := performJSON(t, routes, "DELETE", endpoint, nil); rec.Code != 204 {
		t.Fatalf("копію не видалено: %d", rec.Code)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("копія залишилася на диску")
	}
}

func TestPlaybackVoiceLimits(t *testing.T) {
	routes := newTestLocalAPI(t, nil).Routes()
	for _, fields := range []string{`"rate":11`, `"rate":-11`, `"volume":101`, `"volume":-1`} {
		assertErrorCode(t, performRawJSON(t, routes, "POST", "/api/v1/playback", `{"book_id":"id",`+fields+`}`), 400, "invalid_voice_settings")
	}
}
