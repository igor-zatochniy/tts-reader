package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	bookpkg "github.com/igor-zatochniy/tts-reader/internal/book"
	chunkpkg "github.com/igor-zatochniy/tts-reader/internal/chunk"
	progresspkg "github.com/igor-zatochniy/tts-reader/internal/progress"
	"github.com/igor-zatochniy/tts-reader/internal/tts"
)

func TestRunMissingBookReturnsFailure(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := runWithOptions([]string{"-book", filepath.Join(t.TempDir(), "missing.txt")}, &stdout, &stderr, testSpeaker(nil), false)

	if code != 1 {
		t.Fatalf("очікував exit code 1, отримав %d", code)
	}
	if !strings.Contains(stderr.String(), "не вдалося прочитати файл книги") {
		t.Fatalf("очікував помилку читання книги, stderr=%q", stderr.String())
	}
}

func TestRunRejectsUnexpectedPositionalArguments(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{"unknown_subcommand", []string{"typo"}},
		{"legacy", []string{"-book", "unused.txt", "unexpected"}},
		{"read", []string{"read", "-book", "unused.txt", "unexpected"}},
		{"serve", []string{"serve", "-addr", "127.0.0.1:0", "unexpected"}},
		{"before_flags", []string{"read", "unexpected", "-chunk", "1"}},
		{"after_delimiter", []string{"serve", "--", "unexpected"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Перевірка parser перед run запобігає запуску сервера при регресії.
			var parseErr error
			switch tc.args[0] {
			case "serve":
				_, parseErr = parseServeConfig(tc.args[1:], io.Discard)
			case "read":
				_, parseErr = parseConfig(tc.args[1:], io.Discard)
			default:
				_, parseErr = parseConfig(tc.args, io.Discard)
			}
			if parseErr == nil {
				t.Fatal("parser прийняв неочікувані аргументи")
			}
			var stdout, stderr bytes.Buffer
			code := runWithOptions(tc.args, &stdout, &stderr, testSpeaker(nil), false)
			if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "неочікувані аргументи") {
				t.Fatalf("очікував usage error без запуску читання: code=%d, stdout=%q, stderr=%q", code, stdout.String(), stderr.String())
			}
		})
	}
}

func TestRunRejectsInvalidChunk(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := runWithOptions([]string{"-chunk", "0"}, &stdout, &stderr, testSpeaker(nil), false)

	if code != 2 {
		t.Fatalf("очікував exit code 2, отримав %d", code)
	}
	if !strings.Contains(stderr.String(), "-chunk") || !strings.Contains(stderr.String(), "10000") {
		t.Fatalf("очікував помилку валідації chunk, stderr=%q", stderr.String())
	}
}

func TestRunRejectsChunkAboveMaximum(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := runWithOptions([]string{"-chunk", "10001"}, &stdout, &stderr, testSpeaker(nil), false)

	if code != 2 {
		t.Fatalf("очікував exit code 2, отримав %d", code)
	}
	if !strings.Contains(stderr.String(), "-chunk") || !strings.Contains(stderr.String(), "10000") {
		t.Fatalf("очікував помилку валідації максимального chunk, stderr=%q", stderr.String())
	}
}

func TestRunRejectsInvalidTTSTimeout(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := runWithOptions([]string{"-tts-timeout", "0s"}, &stdout, &stderr, testSpeaker(nil), false)

	if code != 2 {
		t.Fatalf("очікував exit code 2, отримав %d", code)
	}
	if !strings.Contains(stderr.String(), "tts-timeout") {
		t.Fatalf("очікував помилку валідації tts-timeout, stderr=%q", stderr.String())
	}
}

func TestRunEmptyBookDoesNotPrintNaN(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "book.txt")
	save := filepath.Join(dir, "save.json")
	mustWriteFile(t, book, "")

	var stdout, stderr bytes.Buffer
	code := runWithOptions([]string{"-book", book, "-save", save}, &stdout, &stderr, testSpeaker(nil), false)

	if code != 0 {
		t.Fatalf("очікував успішний запуск, отримав %d, stderr=%q", code, stderr.String())
	}
	if strings.Contains(stdout.String(), "Прогрес: NaN") {
		t.Fatalf("прогрес не має містити NaN, stdout=%q", stdout.String())
	}
	assertSavedPosition(t, save, 0)
}

func TestRunEmptyBookRejectsMismatchedProgressWithoutOverwrite(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*testing.T, string, string) string
	}{
		{
			name: "інша книга",
			setup: func(t *testing.T, dir string, save string) string {
				firstBook := filepath.Join(dir, "first.txt")
				emptyBook := filepath.Join(dir, "empty.txt")
				mustWriteFile(t, firstBook, "Збережений прогрес першої книги.")
				mustWriteFile(t, emptyBook, "")
				mustWriteProgress(t, save, progressForPath(t, firstBook, save, int64(len("Зб"))))
				return emptyBook
			},
		},
		{
			name: "та сама книга після скорочення",
			setup: func(t *testing.T, dir string, save string) string {
				book := filepath.Join(dir, "book.txt")
				mustWriteFile(t, book, "Збережений прогрес книги.")
				mustWriteProgress(t, save, progressForPath(t, book, save, int64(len("Зб"))))
				mustWriteFile(t, book, "")
				return book
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			save := filepath.Join(dir, "progress.json")
			book := tc.setup(t, dir, save)
			before, err := os.ReadFile(save)
			if err != nil {
				t.Fatalf("не вдалося прочитати початковий progress: %v", err)
			}

			var stdout, stderr bytes.Buffer
			code := runWithOptions([]string{"-book", book, "-save", save}, &stdout, &stderr, testSpeaker(nil), false)

			if code != 1 {
				t.Fatalf("очікував exit code 1, отримав %d, stdout=%q, stderr=%q", code, stdout.String(), stderr.String())
			}
			if !strings.Contains(stderr.String(), "іншій книзі") {
				t.Fatalf("очікував помилку несумісного progress, stderr=%q", stderr.String())
			}
			after, err := os.ReadFile(save)
			if err != nil {
				t.Fatalf("не вдалося прочитати progress після відмови: %v", err)
			}
			if !bytes.Equal(after, before) {
				t.Fatalf("progress змінено після відмови:\nдо: %s\nпісля: %s", before, after)
			}
		})
	}
}

func TestRunRejectsProgressPathEqualToBook(t *testing.T) {
	book := filepath.Join(t.TempDir(), "book.txt")
	mustWriteFile(t, book, "")

	var stdout, stderr bytes.Buffer
	code := runWithOptions([]string{"-book", book, "-save", book}, &stdout, &stderr, testSpeaker(nil), false)

	if code != 2 {
		t.Fatalf("очікував exit code 2, отримав %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "мають бути різними") {
		t.Fatalf("очікував помилку колізії шляхів, stderr=%q", stderr.String())
	}
	content, err := os.ReadFile(book)
	if err != nil {
		t.Fatalf("не вдалося прочитати книгу після відмови: %v", err)
	}
	if len(content) != 0 {
		t.Fatalf("файл книги змінено: %q", content)
	}
}

func TestRunRejectsProgressHardlinkToBook(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "book.txt")
	progressAlias := filepath.Join(dir, "progress.json")
	mustWriteFile(t, book, "Аудіокнига")
	if err := os.Link(book, progressAlias); err != nil {
		t.Skipf("файлова система не підтримує hardlink: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := runWithOptions([]string{"-book", book, "-save", progressAlias}, &stdout, &stderr, testSpeaker(nil), false)

	if code != 2 {
		t.Fatalf("очікував exit code 2, отримав %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "мають бути різними") {
		t.Fatalf("очікував помилку файлової ідентичності, stderr=%q", stderr.String())
	}
	content, err := os.ReadFile(book)
	if err != nil {
		t.Fatalf("не вдалося прочитати книгу після відмови: %v", err)
	}
	if string(content) != "Аудіокнига" {
		t.Fatalf("файл книги змінено: %q", content)
	}
}

func TestRunRejectsNegativeProgress(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "book.txt")
	save := filepath.Join(dir, "save.json")
	mustWriteFile(t, book, "Аудіокнига")
	mustWriteProgress(t, save, progressForPath(t, book, save, -1))

	var stdout, stderr bytes.Buffer
	code := runWithOptions([]string{"-book", book, "-save", save}, &stdout, &stderr, testSpeaker(nil), false)

	if code != 1 {
		t.Fatalf("очікував exit code 1, отримав %d", code)
	}
	if !strings.Contains(stderr.String(), "поза межами книги") {
		t.Fatalf("очікував помилку меж прогресу, stderr=%q", stderr.String())
	}
}

func TestRunRejectsProgressInsideUTF8Rune(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "book.txt")
	save := filepath.Join(dir, "save.json")
	mustWriteFile(t, book, "Аудіо")
	mustWriteProgress(t, save, progressForPath(t, book, save, 1))

	var stdout, stderr bytes.Buffer
	code := runWithOptions([]string{"-book", book, "-save", save}, &stdout, &stderr, testSpeaker(nil), false)

	if code != 1 {
		t.Fatalf("очікував exit code 1, отримав %d", code)
	}
	if !strings.Contains(stderr.String(), "UTF-8") {
		t.Fatalf("очікував помилку UTF-8 межі, stderr=%q", stderr.String())
	}
}

func TestRunRejectsProgressFromDifferentBook(t *testing.T) {
	dir := t.TempDir()
	firstBook := filepath.Join(dir, "first.txt")
	secondBook := filepath.Join(dir, "second.txt")
	save := filepath.Join(dir, "shared.progress.json")
	mustWriteFile(t, firstBook, "abcdef")
	mustWriteFile(t, secondBook, "uvwxyz")
	mustWriteProgress(t, save, progressForPath(t, firstBook, save, 3))

	var stdout, stderr bytes.Buffer
	code := runWithOptions([]string{"-book", secondBook, "-save", save}, &stdout, &stderr, testSpeaker(nil), false)

	if code != 1 {
		t.Fatalf("очікував exit code 1, отримав %d", code)
	}
	if !strings.Contains(stderr.String(), "іншій книзі") {
		t.Fatalf("очікував помилку несумісного progress, stderr=%q", stderr.String())
	}
}

func TestRunStartPhraseRejectsMismatchedProgressWithoutOverwrite(t *testing.T) {
	dir := t.TempDir()
	firstBook := filepath.Join(dir, "first.txt")
	secondBook := filepath.Join(dir, "second.txt")
	save := filepath.Join(dir, "shared.progress.json")
	mustWriteFile(t, firstBook, "Прогрес першої книги.")
	mustWriteFile(t, secondBook, "Початок другої книги.")
	mustWriteProgress(t, save, progressForPath(t, firstBook, save, int64(len("Пр"))))
	before, err := os.ReadFile(save)
	if err != nil {
		t.Fatalf("не вдалося прочитати початковий progress: %v", err)
	}

	speakerCalls := 0
	failingSpeaker := testSpeaker(func(string) error {
		speakerCalls++
		return errors.New("TTS не має запускатися")
	})
	var stdout, stderr bytes.Buffer
	code := runWithOptions(
		[]string{"-book", secondBook, "-save", save, "-start", "Початок"},
		&stdout,
		&stderr,
		failingSpeaker,
		false,
	)

	if code != 1 {
		t.Fatalf("очікував exit code 1, отримав %d, stdout=%q, stderr=%q", code, stdout.String(), stderr.String())
	}
	if speakerCalls != 0 {
		t.Fatalf("TTS запущено до перевірки progress: %d викликів", speakerCalls)
	}
	if !strings.Contains(stderr.String(), "іншій книзі") {
		t.Fatalf("очікував помилку несумісного progress, stderr=%q", stderr.String())
	}
	after, err := os.ReadFile(save)
	if err != nil {
		t.Fatalf("не вдалося прочитати progress після відмови: %v", err)
	}
	if !bytes.Equal(after, before) {
		t.Fatalf("progress змінено після відмови:\nдо: %s\nпісля: %s", before, after)
	}
}

type panicOutputWriter struct{}

func (panicOutputWriter) Write([]byte) (int, error) {
	panic("збій виведення до вибору стартової позиції")
}

func TestRunPanicBeforeStartSelectionPreservesSavedProgress(t *testing.T) {
	for _, startPhrase := range []string{"", "Другий"} {
		t.Run("start="+startPhrase, func(t *testing.T) {
			dir := t.TempDir()
			book := filepath.Join(dir, "book.txt")
			save := filepath.Join(dir, "progress.json")
			mustWriteFile(t, book, "Перший розділ. Другий розділ.")
			pos := int64(len("Перший"))
			mustWriteProgress(t, save, progressForPath(t, book, save, pos))
			args := []string{"-book", book, "-save", save}
			if startPhrase != "" {
				args = append(args, "-start", startPhrase)
			}

			var stderr bytes.Buffer
			speakerCalls := 0
			code := runWithOptions(args, panicOutputWriter{}, &stderr, testSpeaker(func(string) error {
				speakerCalls++
				return nil
			}), false)
			if code != 1 || !strings.Contains(stderr.String(), "Паніка") {
				t.Fatalf("очікував оброблену panic: code=%d, stderr=%q", code, stderr.String())
			}
			if speakerCalls != 0 {
				t.Fatalf("TTS запущено до вибору стартової позиції: %d викликів", speakerCalls)
			}
			assertSavedPosition(t, save, pos)
		})
	}
}

func TestRunRejectsOversizedProgressFile(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "book.txt")
	save := filepath.Join(dir, "progress.json")
	mustWriteFile(t, book, "Книга")
	if err := os.WriteFile(save, nil, 0600); err != nil {
		t.Fatalf("не вдалося створити progress-файл: %v", err)
	}
	if err := os.Truncate(save, progresspkg.MaxProgressFileSize+1); err != nil {
		t.Fatalf("не вдалося збільшити progress-файл: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := runWithOptions([]string{"-book", book, "-save", save}, &stdout, &stderr, testSpeaker(nil), false)

	if code != 1 {
		t.Fatalf("очікував exit code 1, отримав %d", code)
	}
	if !strings.Contains(stderr.String(), "непідтримуваний формат") {
		t.Fatalf("очікував помилку формату progress, stderr=%q", stderr.String())
	}
}

func TestDefaultProgressPathUsesSeparateHashedFiles(t *testing.T) {
	dir := t.TempDir()
	txt := filepath.Join(dir, "novel.txt")
	md := filepath.Join(dir, "novel.md")

	txtProgress := bookpkg.DefaultProgressPath(txt)
	mdProgress := bookpkg.DefaultProgressPath(md)
	if filepath.Dir(txtProgress) == filepath.Dir(txt) {
		t.Fatalf("progress не має зберігатися поруч із книгою: %q", txtProgress)
	}
	if txtProgress == mdProgress {
		t.Fatalf("progress paths collide: %q", txtProgress)
	}
}

func TestRunRejectsProgressFileUsedByAnotherProcess(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "book.txt")
	save := filepath.Join(dir, "progress.json")
	mustWriteFile(t, book, "Книга.")
	lease, err := progresspkg.AcquireLease(save)
	if err != nil {
		t.Fatalf("не вдалося підготувати progress lease: %v", err)
	}
	defer lease.Close()

	var stdout, stderr bytes.Buffer
	code := runWithOptions([]string{"-book", book, "-save", save}, &stdout, &stderr, testSpeaker(nil), false)
	if code != 1 {
		t.Fatalf("очікував exit code 1 для зайнятого progress, отримав %d", code)
	}
	if !strings.Contains(stderr.String(), "вже використовується іншим процесом") {
		t.Fatalf("очікував повідомлення про зайнятий progress, stderr=%q", stderr.String())
	}
}

func TestWriteFileReplaceReplacesProgressAndCleansTemp(t *testing.T) {
	dir := t.TempDir()
	save := filepath.Join(dir, "book_save.json")
	mustWriteFile(t, save, "old-progress")

	if err := progresspkg.WriteFileReplace(save, []byte("new-progress"), 0644); err != nil {
		t.Fatalf("не вдалося замінити progress: %v", err)
	}

	data, err := os.ReadFile(save)
	if err != nil {
		t.Fatalf("не вдалося прочитати progress: %v", err)
	}
	if string(data) != "new-progress" {
		t.Fatalf("progress не оновився: %q", data)
	}
	assertNoProgressTemps(t, dir, save)
}

func TestWriteFileReplaceKeepsTargetWhenReplaceFails(t *testing.T) {
	dir := t.TempDir()
	save := filepath.Join(dir, "book_save.json")
	mustWriteFile(t, save, "old-progress")
	replaceErr := errors.New("replace failed")

	err := progresspkg.WriteFileReplaceWith(save, []byte("new-progress"), 0644, func(tmpName string, targetName string) error {
		if targetName != save {
			t.Fatalf("неочікуваний target: %q", targetName)
		}
		if _, err := os.Stat(tmpName); err != nil {
			t.Fatalf("temp-файл має існувати перед replace: %v", err)
		}
		return replaceErr
	})
	if !errors.Is(err, replaceErr) {
		t.Fatalf("очікував replaceErr, отримав %v", err)
	}

	data, err := os.ReadFile(save)
	if err != nil {
		t.Fatalf("не вдалося прочитати старий progress: %v", err)
	}
	if string(data) != "old-progress" {
		t.Fatalf("старий progress не має втрачатися після помилки replace: %q", data)
	}
	assertNoProgressTemps(t, dir, save)
}

func TestRunUsesStartPhraseAndResetsProgressAfterSuccess(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "book.txt")
	save := filepath.Join(dir, "save.json")
	mustWriteFile(t, book, "Перший розділ. Другий розділ.")
	mustWriteProgress(t, save, progressForPath(t, book, save, int64(len("Перший"))))

	var spoken []string
	speaker := testSpeaker(func(text string) error {
		spoken = append(spoken, text)
		return nil
	})

	var stdout, stderr bytes.Buffer
	code := runWithOptions([]string{"-book", book, "-save", save, "-start", "Другий", "-chunk", "100"}, &stdout, &stderr, speaker, false)

	if code != 0 {
		t.Fatalf("очікував успішний запуск, отримав %d, stderr=%q", code, stderr.String())
	}
	if len(spoken) != 1 || spoken[0] != "Другий розділ." {
		t.Fatalf("неочікуваний озвучений текст: %#v", spoken)
	}
	assertSavedPosition(t, save, 0)
}

func TestRunReadSubcommandUsesCLIReader(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "book.txt")
	save := filepath.Join(dir, "save.json")
	mustWriteFile(t, book, "Текст.")

	var stdout, stderr bytes.Buffer
	code := runWithOptions([]string{"read", "-book", book, "-save", save}, &stdout, &stderr, testSpeaker(nil), false)

	if code != 0 {
		t.Fatalf("очікував успішний запуск, отримав %d, stderr=%q", code, stderr.String())
	}
	assertSavedPosition(t, save, 0)
}

func TestRunPersistsPositionOnSpeakerFailure(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "book.txt")
	save := filepath.Join(dir, "save.json")
	mustWriteFile(t, book, "Текст для збою.")

	speakerErr := errors.New("tts failed")
	var stdout, stderr bytes.Buffer
	code := runWithOptions([]string{"-book", book, "-save", save, "-chunk", "100"}, &stdout, &stderr, testSpeaker(func(text string) error {
		return speakerErr
	}), false)

	if code != 1 {
		t.Fatalf("очікував exit code 1, отримав %d", code)
	}
	if !strings.Contains(stderr.String(), "ПОМИЛКА TTS") {
		t.Fatalf("очікував TTS помилку, stderr=%q", stderr.String())
	}
	assertSavedPosition(t, save, 0)
}

func TestRunPersistsCompletedStreamingPositionOnSecondChunkFailure(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "book.txt")
	save := filepath.Join(dir, "save.json")
	mustWriteFile(t, book, "Перший. Другий.")

	speakerErr := errors.New("tts failed")
	call := 0
	var stdout, stderr bytes.Buffer
	code := runWithOptions([]string{"-book", book, "-save", save, "-chunk", "8"}, &stdout, &stderr, testSpeaker(func(text string) error {
		call++
		if call == 2 {
			return speakerErr
		}
		return nil
	}), false)

	if code != 1 {
		t.Fatalf("очікував exit code 1, отримав %d", code)
	}
	assertSavedPosition(t, save, int64(len("Перший.")))
}

func TestRunDoesNotResetProgressWhenBookChangesDuringPlayback(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "book.txt")
	save := filepath.Join(dir, "save.json")
	mustWriteFile(t, book, strings.Repeat("Фрагмент тексту. ", 400))

	firstChunk := true
	var truncateErr error
	var stdout, stderr bytes.Buffer
	code := runWithOptions([]string{"-book", book, "-save", save, "-chunk", "32"}, &stdout, &stderr, testSpeaker(func(text string) error {
		if firstChunk {
			firstChunk = false
			truncateErr = os.Truncate(book, 0)
			if runtime.GOOS == "windows" {
				return nil
			}
			return truncateErr
		}
		return nil
	}), false)
	if runtime.GOOS == "windows" {
		if code != 0 {
			t.Fatalf("stable playback має завершитися без зміни книги, code=%d stderr=%q", code, stderr.String())
		}
		if !errors.Is(truncateErr, syscall.Errno(32)) {
			t.Fatalf("очікувалася Windows sharing violation, отримано %v", truncateErr)
		}
		assertSavedPosition(t, save, 0)
		return
	}

	if code != 1 {
		t.Fatalf("очікував exit code 1 після зміни книги, отримав %d", code)
	}
	if !strings.Contains(stderr.String(), "змінено під час читання") {
		t.Fatalf("очікував помилку зміни книги, stderr=%q", stderr.String())
	}
	data, err := os.ReadFile(save)
	if err != nil {
		t.Fatalf("не вдалося прочитати progress: %v", err)
	}
	var saved progresspkg.Progress
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatalf("не вдалося декодувати progress: %v", err)
	}
	if saved.LastPosition <= 0 {
		t.Fatalf("progress не має скидатися після зміни книги: %#v", saved)
	}
}

func TestRunDoesNotSpeakSameSizeBookEdit(t *testing.T) {
	dir := t.TempDir()
	bookPath := filepath.Join(dir, "book.txt")
	save := filepath.Join(dir, "save.json")
	mustWriteFile(t, bookPath, strings.Repeat("a", 256<<10))
	identity, err := bookpkg.InspectFile(bookPath)
	if err != nil {
		t.Fatalf("не вдалося перевірити тестову книгу: %v", err)
	}

	firstChunk := true
	var writeErr error
	var spoken []string
	var stdout, stderr bytes.Buffer
	code := runWithOptions([]string{"-book", bookPath, "-save", save, "-chunk", "10000"}, &stdout, &stderr, testSpeaker(func(text string) error {
		spoken = append(spoken, text)
		if !firstChunk {
			return nil
		}
		firstChunk = false

		file, err := os.OpenFile(bookPath, os.O_WRONLY, 0)
		if err != nil {
			writeErr = err
			return nil
		}
		if _, err := file.WriteAt([]byte("changed-middle"), 128<<10); err != nil {
			_ = file.Close()
			return err
		}
		if err := file.Close(); err != nil {
			return err
		}
		changedTime := identity.ModifiedAt.Add(2 * time.Second)
		return os.Chtimes(bookPath, changedTime, changedTime)
	}), false)
	if runtime.GOOS == "windows" {
		if code != 0 {
			t.Fatalf("stable playback має завершитися без зміни книги, code=%d stderr=%q", code, stderr.String())
		}
		if !errors.Is(writeErr, syscall.Errno(32)) {
			t.Fatalf("очікувалася Windows sharing violation, отримано %v", writeErr)
		}
		if heard := strings.Join(spoken, ""); strings.Contains(heard, "changed-middle") {
			t.Fatalf("змінений фрагмент не можна передавати до TTS: %q", heard)
		}
		return
	}

	if code != 1 {
		t.Fatalf("очікував exit code 1 після зміни книги, отримав %d", code)
	}
	if !strings.Contains(stderr.String(), "змінено під час читання") {
		t.Fatalf("очікував помилку зміни книги, stderr=%q", stderr.String())
	}
	if heard := strings.Join(spoken, ""); strings.Contains(heard, "changed-middle") {
		t.Fatalf("змінений фрагмент не можна передавати до TTS: %q", heard)
	}
	data, err := os.ReadFile(save)
	if err != nil {
		t.Fatalf("не вдалося прочитати progress: %v", err)
	}
	var saved progresspkg.Progress
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatalf("не вдалося декодувати progress: %v", err)
	}
	if saved.LastPosition <= 0 {
		t.Fatalf("progress не має скидатися після зміни книги: %#v", saved)
	}
}

func TestRunStartPhraseNotFoundPreservesSavedProgress(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "book.txt")
	save := filepath.Join(dir, "save.json")
	mustWriteFile(t, book, "Перший розділ. Другий розділ.")
	pos := int64(len("Перший розділ. "))
	mustWriteProgress(t, save, progressForPath(t, book, save, pos))

	speakerCalls := 0
	var stdout, stderr bytes.Buffer
	code := runWithOptions([]string{"-book", book, "-save", save, "-start", "Третій"}, &stdout, &stderr, testSpeaker(func(string) error {
		speakerCalls++
		return nil
	}), false)

	if code != 1 || speakerCalls != 0 {
		t.Fatalf("очікував відмову без озвучення: code=%d, calls=%d", code, speakerCalls)
	}
	if !strings.Contains(stderr.String(), "Третій") || !strings.Contains(stderr.String(), "не знайдено") {
		t.Fatalf("очікував помилку з фразою, stderr=%q", stderr.String())
	}
	assertSavedPosition(t, save, pos)
}

func TestRunResumesBookAfterModificationTimeChange(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "book.txt")
	save := filepath.Join(dir, "save.json")
	mustWriteFile(t, book, "Перший розділ. Другий розділ.")
	mustWriteProgress(t, save, progressForPath(t, book, save, int64(len("Перший розділ. "))))
	changed := time.Now().Add(time.Hour)
	if err := os.Chtimes(book, changed, changed); err != nil {
		t.Fatalf("не вдалося змінити mtime: %v", err)
	}

	var spoken []string
	var stdout, stderr bytes.Buffer
	code := runWithOptions([]string{"-book", book, "-save", save}, &stdout, &stderr, testSpeaker(func(text string) error {
		spoken = append(spoken, text)
		return nil
	}), false)
	if code != 0 || strings.Join(spoken, "") != "Другий розділ." {
		t.Fatalf("читання не продовжилося: code=%d, spoken=%q, stderr=%q", code, spoken, stderr.String())
	}
}

func TestRunMismatchedProgressErrorNamesFile(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "book.txt")
	save := filepath.Join(dir, "save.json")
	mustWriteFile(t, book, "Стара версія.")
	mustWriteProgress(t, save, progressForPath(t, book, save, 0))
	mustWriteFile(t, book, "Нова версія тексту.")

	var stdout, stderr bytes.Buffer
	code := runWithOptions([]string{"-book", book, "-save", save}, &stdout, &stderr, testSpeaker(nil), false)
	if code != 1 || !strings.Contains(stderr.String(), "save.json") || !strings.Contains(stderr.String(), "-save") {
		t.Fatalf("помилка не пояснює, як почати заново: code=%d, stderr=%q", code, stderr.String())
	}
}

// Книгу з пошкодженими байтами можна дочитати, перериваючись після кожного фрагмента.
func TestRunReadsAndResumesBookWithDamagedBytes(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "book.txt")
	save := filepath.Join(dir, "save.json")
	content := strings.Repeat("Ціле речення. ", 4) + "Би\xffті.\x80\x80\xd0. Кінець.\xe2\x82"
	mustWriteFile(t, book, content)

	var heard strings.Builder
	for run := 0; ; run++ {
		if run > 2*len(content) {
			t.Fatal("читання не просувається")
		}
		calls := 0
		var stdout, stderr bytes.Buffer
		code := runWithOptions([]string{"-book", book, "-save", save, "-chunk", "3"}, &stdout, &stderr, testSpeaker(func(text string) error {
			if calls++; calls > 1 {
				return errors.New("перервано")
			}
			heard.WriteString(text)
			return nil
		}), false)
		if code == 0 {
			break
		}
		if !strings.Contains(stderr.String(), "перервано") {
			t.Fatalf("запуск %d не зміг продовжити: %s", run, stderr.String())
		}
	}
	if want := string([]rune(content)); heard.String() != want {
		t.Fatalf("озвучено %q, очікував %q", heard.String(), want)
	}

	var spoken []string
	var stdout, stderr bytes.Buffer
	code := runWithOptions([]string{"-book", book, "-save", save, "-start", "Кінець"}, &stdout, &stderr, testSpeaker(func(text string) error {
		spoken = append(spoken, text)
		return nil
	}), false)
	if code != 0 || !strings.HasPrefix(strings.Join(spoken, ""), "Кінець.") {
		t.Fatalf("-start після пошкоджених байтів не працює: code=%d, spoken=%q, stderr=%q", code, spoken, stderr.String())
	}
}

func TestRunPreviewKeepsWindowsLinesTogether(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "book.txt")
	mustWriteFile(t, book, "Розділ 1\r\nБула ніч.\rІшов дощ.\nКінець.")
	var stdout, stderr bytes.Buffer
	if code := runWithOptions([]string{"-book", book, "-save", filepath.Join(dir, "save.json")}, &stdout, &stderr, testSpeaker(nil), false); code != 0 {
		t.Fatalf("code=%d, stderr=%q", code, stderr.String())
	}
	// Повернення каретки стерло б початок рядка в консолі.
	if strings.Contains(stdout.String(), "\r") || !strings.Contains(stdout.String(), "Розділ 1 Була ніч. Ішов дощ. Кінець.") {
		t.Fatalf("попередній перегляд: %q", stdout.String())
	}
}

func TestRunRejectsInvalidUTF8Book(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "book.txt")
	save := filepath.Join(dir, "save.json")
	if err := os.WriteFile(book, []byte{0xff}, 0644); err != nil {
		t.Fatalf("не вдалося записати тестовий файл: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := runWithOptions([]string{"-book", book, "-save", save}, &stdout, &stderr, testSpeaker(nil), false)

	if code != 1 {
		t.Fatalf("очікував exit code 1, отримав %d", code)
	}
	if !strings.Contains(stderr.String(), "UTF-8") {
		t.Fatalf("очікував помилку UTF-8, stderr=%q", stderr.String())
	}
}

func TestFunctionEngineStopCancelsActiveSpeak(t *testing.T) {
	started := make(chan struct{}, 1)
	engine := tts.NewFunctionEngineFactory(
		func(cfg tts.Config) tts.SpeakFunc {
			return func(ctx context.Context, text string) error {
				select {
				case started <- struct{}{}:
				default:
				}
				<-ctx.Done()
				return ctx.Err()
			}
		},
		func(context.Context) ([]string, error) { return nil, nil },
	)(tts.Config{})

	speakDone := make(chan error, 1)
	go func() {
		speakDone <- engine.Speak(context.Background(), "Тест")
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("Speak не стартував")
	}

	stopDone := make(chan error, 1)
	go func() {
		stopDone <- engine.Stop(context.Background())
	}()

	select {
	case err := <-stopDone:
		if err != nil {
			t.Fatalf("очікував успішний Stop, отримав %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Stop не завершився")
	}

	select {
	case err := <-speakDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("очікував context.Canceled від Speak, отримав %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Speak не завершився після Stop")
	}
}

func TestInterruptContextUsesSecondSignalForForcedExit(t *testing.T) {
	signals := make(chan os.Signal, 3)
	exitCodes := make(chan int, 2)
	ctx, cleanup := interruptContextWithSignals(signals, func(code int) {
		exitCodes <- code
	})
	defer cleanup()

	signals <- os.Interrupt
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("перший сигнал не скасував context")
	}
	select {
	case code := <-exitCodes:
		t.Fatalf("перший сигнал не має викликати forced exit: %d", code)
	default:
	}

	signals <- syscall.SIGTERM
	select {
	case code := <-exitCodes:
		if code != 130 {
			t.Fatalf("очікував forced exit code 130, отримав %d", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("другий сигнал не викликав forced exit")
	}

	signals <- os.Interrupt
	select {
	case code := <-exitCodes:
		t.Fatalf("exit callback викликано більше одного разу: %d", code)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestInterruptContextCleanupStopsHandler(t *testing.T) {
	signals := make(chan os.Signal, 1)
	exitCodes := make(chan int, 1)
	ctx, cleanup := interruptContextWithSignals(signals, func(code int) {
		exitCodes <- code
	})

	cleanup()
	cleanup()
	select {
	case <-ctx.Done():
	default:
		t.Fatal("cleanup не скасував context")
	}

	signals <- os.Interrupt
	select {
	case code := <-exitCodes:
		t.Fatalf("signal handler залишився активним після cleanup: %d", code)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestSplitTextSmartKeepsUnicodeText(t *testing.T) {
	chunks := splitTextSmart("Привіт, світе! Наступне речення.", 16)

	if len(chunks) < 2 {
		t.Fatalf("очікував кілька фрагментів, отримав %#v", chunks)
	}
	if strings.Join(chunks, "") != "Привіт, світе! Наступне речення." {
		t.Fatalf("фрагменти не відновлюють початковий текст: %#v", chunks)
	}
}

func TestStreamingChunkReaderKeepsUnicodeTextAndByteOffsets(t *testing.T) {
	text := "Привіт, світе! Наступне речення."
	reader, err := chunkpkg.NewStreamingReader(strings.NewReader(text), 0, 16)
	if err != nil {
		t.Fatalf("не вдалося створити streaming reader: %v", err)
	}

	var joined strings.Builder
	wantStart := int64(0)
	for {
		chunk, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("неочікувана помилка reader.Next: %v", err)
		}
		if chunk.StartByte != wantStart {
			t.Fatalf("очікував start byte %d, отримав %d", wantStart, chunk.StartByte)
		}
		if chunk.EndByte <= chunk.StartByte {
			t.Fatalf("некоректні межі фрагмента: %#v", chunk)
		}
		joined.WriteString(chunk.Text)
		wantStart = chunk.EndByte
	}

	if joined.String() != text {
		t.Fatalf("фрагменти не відновлюють початковий текст: %q", joined.String())
	}
	if wantStart != int64(len(text)) {
		t.Fatalf("очікував фінальний byte offset %d, отримав %d", len(text), wantStart)
	}
}

func testSpeaker(fn func(text string) error) tts.SpeakerFactory {
	return func(cfg tts.Config) tts.SpeakFunc {
		if fn != nil {
			return func(ctx context.Context, text string) error {
				return fn(text)
			}
		}
		return func(ctx context.Context, text string) error {
			return nil
		}
	}
}

func mustWriteFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("не вдалося записати тестовий файл: %v", err)
	}
}

func mustWriteProgress(t *testing.T, path string, progress progresspkg.Progress) {
	t.Helper()
	data, err := json.Marshal(progress)
	if err != nil {
		t.Fatalf("не вдалося серіалізувати прогрес: %v", err)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatalf("не вдалося записати прогрес: %v", err)
	}
}

func progressForPath(t *testing.T, bookPath string, savePath string, pos int64) progresspkg.Progress {
	t.Helper()
	identity, err := bookpkg.InspectFile(bookPath)
	if err != nil {
		t.Fatalf("не вдалося отримати fingerprint книги: %v", err)
	}
	return progresspkg.ProgressForBook(progresspkg.BookForProgress(bookPath, savePath, identity), pos)
}

func assertNoProgressTemps(t *testing.T, dir string, target string) {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "."+filepath.Base(target)+".tmp-*"))
	if err != nil {
		t.Fatalf("не вдалося перевірити temp-файли: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("неочікувані temp-файли progress: %#v", matches)
	}
}

func assertSavedPosition(t *testing.T, path string, want int64) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("не вдалося прочитати прогрес: %v", err)
	}

	var got progresspkg.Progress
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("не вдалося розібрати прогрес: %v", err)
	}
	if got.LastPosition != want {
		t.Fatalf("очікував позицію %d, отримав %d", want, got.LastPosition)
	}
	if got.Version != progresspkg.Version {
		t.Fatalf("очікував version %d, отримав %d", progresspkg.Version, got.Version)
	}
	if got.PositionUnit != progresspkg.Unit {
		t.Fatalf("очікував position_unit %q, отримав %q", progresspkg.Unit, got.PositionUnit)
	}
	if got.BookSize < 0 || got.BookModifiedAtUnixNano == 0 || got.BookFingerprint == "" {
		t.Fatalf("progress не прив'язаний до книги: %#v", got)
	}
}
