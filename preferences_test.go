package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/igor-zatochniy/tts-reader/internal/progress"
)

const (
	oneMark  = `{"marks":[{"key":"book","byte":0,"note":"Remember the boat"}]}`
	twoMarks = `{"marks":[{"key":"book","byte":0,"note":"Remember the boat"},{"key":"book","byte":12}]}`
)

func preferencesRequest(t *testing.T, api *LocalAPI, method, tag, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "http://127.0.0.1:8080/library/preferences", strings.NewReader(body))
	req.Host = "127.0.0.1:8080"
	req.Header.Set("X-TTS-Token", api.token)
	req.Header.Set("Content-Type", "application/json")
	if tag != "" {
		req.Header.Set("If-Match", tag)
	}
	rec := httptest.NewRecorder()
	api.Routes().ServeHTTP(rec, req)
	return rec
}

func TestPreferencesKeepWhatAnotherWindowSaved(t *testing.T) {
	first := newTestLocalAPI(t, nil)
	first.shelf.dir = t.TempDir()
	second := newTestLocalAPI(t, nil) // Другий процес із тією самою бібліотекою.
	second.shelf.dir = first.shelf.dir

	empty := preferencesRequest(t, first, "GET", "", "")
	if empty.Code != 200 || empty.Header().Get("ETag") != "" || strings.TrimSpace(empty.Body.String()) != "{}" {
		t.Fatalf("новий профіль: %d %q", empty.Code, empty.Body.String())
	}
	saved := preferencesRequest(t, first, "PUT", "", oneMark)
	tag := saved.Header().Get("ETag")
	if saved.Code != 204 || tag == "" {
		t.Fatalf("перший запис: %d", saved.Code)
	}
	for _, stale := range []string{"", `"other"`} {
		assertErrorCode(t, preferencesRequest(t, second, "PUT", stale, `{"marks":[]}`), 412, "preferences_changed")
	}
	latest := preferencesRequest(t, second, "GET", "", "")
	if strings.TrimSpace(latest.Body.String()) != oneMark || latest.Header().Get("ETag") != tag {
		t.Fatalf("закладку втрачено: %s", latest.Body.String())
	}
	if rec := preferencesRequest(t, second, "PUT", tag, twoMarks); rec.Code != 204 {
		t.Fatalf("актуальний запис відхилено: %d", rec.Code)
	}
	assertErrorCode(t, preferencesRequest(t, first, "PUT", tag, `{}`), 412, "preferences_changed")
}

func TestDamagedPreferencesFallBackToTheBackup(t *testing.T) {
	for name, damaged := range map[string]string{
		"truncated":  `{"marks":[1,2]`,
		"wrong type": `{"marks":"not-an-array"}`,
		"bad entry":  `{"marks":[{"key":"book","byte":0},null]}`,
	} {
		t.Run(name, func(t *testing.T) { checkPreferencesRecovery(t, damaged) })
	}
}

func checkPreferencesRecovery(t *testing.T, damaged string) {
	t.Helper()
	api := newTestLocalAPI(t, nil)
	api.shelf.dir = t.TempDir()
	tag := preferencesRequest(t, api, "PUT", "", oneMark).Header().Get("ETag")
	preferencesRequest(t, api, "PUT", tag, twoMarks)
	path := filepath.Join(api.shelf.dir, preferencesFile)
	if err := os.WriteFile(path, []byte(damaged), 0600); err != nil {
		t.Fatal(err)
	}

	rec := preferencesRequest(t, api, "GET", "", "")
	if rec.Code != 200 || rec.Header().Get("X-Folio-Recovered") != "backup" || strings.TrimSpace(rec.Body.String()) != oneMark {
		t.Fatalf("резервну копію не використано: %d %s", rec.Code, rec.Body.String())
	}
	if data, _ := os.ReadFile(path); string(data) != damaged {
		t.Fatal("читання змінило пошкоджений файл")
	}
	if rec := preferencesRequest(t, api, "PUT", rec.Header().Get("ETag"), oneMark); rec.Code != 204 {
		t.Fatalf("запис після відновлення: %d", rec.Code)
	}
	if data, _ := os.ReadFile(filepath.Join(api.shelf.dir, preferencesDamaged)); string(data) != damaged {
		t.Fatalf("пошкоджений файл не збережено: %q", data)
	}
	if data, _ := os.ReadFile(filepath.Join(api.shelf.dir, preferencesBackup)); string(data) != oneMark {
		t.Fatalf("пошкоджений файл замінив резервну копію: %q", data)
	}
}

func TestPreferencesRejectInvalidCollectionsBeforeWriting(t *testing.T) {
	api := newTestLocalAPI(t, nil)
	api.shelf.dir = t.TempDir()
	tag := preferencesRequest(t, api, "PUT", "", oneMark).Header().Get("ETag")
	for _, body := range []string{
		`{"marks":null}`, `{"marks":"not-an-array"}`, `{"marks":[1]}`,
		`{"marks":[{"byte":1}]}`, `{"marks":[{"key":"book"}]}`,
		`{"marks":[{"key":"book","byte":-1}]}`, `{"marks":[{"key":"book","byte":1.5}]}`,
		`{"marks":[{"key":"book","byte":9007199254740992}]}`,
		`{"marks":[{"key":"book","byte":0,"note":false}]}`,
		`{"favorites":{}}`, `{"finished":["book",null]}`, `{"recent":42}`,
		`{"profiles":[]}`, `{"profiles":{"book":"oops"}}`,
	} {
		if rec := preferencesRequest(t, api, "PUT", tag, body); rec.Code != http.StatusBadRequest {
			t.Errorf("PUT %s: %d", body, rec.Code)
		}
	}
	if rec := preferencesRequest(t, api, "GET", "", ""); strings.TrimSpace(rec.Body.String()) != oneMark {
		t.Fatalf("invalid PUT replaced a bookmark: %s", rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(api.shelf.dir, preferencesBackup)); !os.IsNotExist(err) {
		t.Fatal("invalid PUT rotated the backup")
	}
}

func TestBookmarkLimitPreservesExistingProfiles(t *testing.T) {
	api := newTestLocalAPI(t, nil)
	api.shelf.dir = t.TempDir()
	body := func(n int) string {
		marks := make([]string, n)
		for i := range n {
			marks[i] = fmt.Sprintf(`{"key":"book","byte":%d}`, i)
		}
		return `{"marks":[` + strings.Join(marks, ",") + `]}`
	}
	full := preferencesRequest(t, api, "PUT", "", body(100))
	if full.Code != 204 {
		t.Fatal(full.Code)
	}
	tag := full.Header().Get("ETag")
	assertErrorCode(t, preferencesRequest(t, api, "PUT", tag, body(101)), 422, "bookmark_limit")
	if saved := preferencesRequest(t, api, "GET", "", ""); saved.Header().Get("ETag") != tag {
		t.Fatal("rejected add changed the stored bookmarks")
	}
	if err := os.WriteFile(filepath.Join(api.shelf.dir, preferencesFile), []byte(body(102)), 0600); err != nil {
		t.Fatal(err)
	}
	legacy := preferencesRequest(t, api, "GET", "", "")
	if strings.TrimSpace(legacy.Body.String()) != body(102) {
		t.Fatal("legacy bookmarks lost")
	}
	tag = legacy.Header().Get("ETag")
	assertErrorCode(t, preferencesRequest(t, api, "PUT", tag, body(103)), 422, "bookmark_limit")
	for _, n := range []int{102, 101, 100} {
		res := preferencesRequest(t, api, "PUT", tag, body(n))
		if res.Code != 204 {
			t.Fatalf("cannot keep %d existing bookmarks: %d", n, res.Code)
		}
		tag = res.Header().Get("ETag")
	}
}

func TestDamagedPreferencesWithoutBackupAreKept(t *testing.T) {
	api := newTestLocalAPI(t, nil)
	api.shelf.dir = t.TempDir()
	path := filepath.Join(api.shelf.dir, preferencesFile)
	if err := os.WriteFile(path, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	rec := preferencesRequest(t, api, "GET", "", "")
	if rec.Code != 200 || rec.Header().Get("X-Folio-Recovered") != "empty" || strings.TrimSpace(rec.Body.String()) != "{}" {
		t.Fatalf("пошкоджений файл: %d %s", rec.Code, rec.Body.String())
	}
	preferencesRequest(t, api, "PUT", rec.Header().Get("ETag"), `{"marks":[]}`)
	if data, _ := os.ReadFile(filepath.Join(api.shelf.dir, preferencesDamaged)); string(data) != "[]" {
		t.Fatalf("копію пошкодженого файла не залишено: %q", data)
	}
}

func TestUnreadablePreferencesAreAnError(t *testing.T) {
	api := newTestLocalAPI(t, nil)
	api.shelf.dir = t.TempDir()
	// Каталог замість файла: помилка читання, а не пошкоджений JSON.
	if err := os.Mkdir(filepath.Join(api.shelf.dir, preferencesFile), 0700); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GET", "PUT"} {
		if rec := preferencesRequest(t, api, method, "", `{}`); rec.Code < 400 {
			t.Fatalf("%s приховав помилку: %d", method, rec.Code)
		}
	}
}

func TestPreferencesWaitForAnotherProcess(t *testing.T) {
	api := newTestLocalAPI(t, nil)
	api.shelf.dir = t.TempDir()
	lease, err := progress.AcquireLease(filepath.Join(api.shelf.dir, preferencesFile))
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan error, 1)
	go func() {
		time.Sleep(80 * time.Millisecond)
		released <- lease.Close()
	}()
	if rec := preferencesRequest(t, api, "PUT", "", `{"theme":"dark"}`); rec.Code != 204 {
		t.Fatalf("запис не дочекався іншого процесу: %d", rec.Code)
	}
	if err := <-released; err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentPreferenceWritesHaveOneWinner(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	codes := make(chan int, 8)
	for range 8 {
		api := newTestLocalAPI(t, nil)
		api.shelf.dir = dir
		wg.Go(func() { codes <- preferencesRequest(t, api, "PUT", "", oneMark).Code })
	}
	wg.Wait()
	close(codes)
	won := 0
	for code := range codes {
		switch code {
		case http.StatusNoContent:
			won++
		case http.StatusPreconditionFailed:
		default:
			t.Fatalf("неочікуваний статус %d", code)
		}
	}
	if won != 1 {
		t.Fatalf("записів замість одного: %d", won)
	}
}
