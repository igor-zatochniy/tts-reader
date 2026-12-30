package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/igor-zatochniy/tts-reader/internal/book"
	"github.com/igor-zatochniy/tts-reader/internal/chunk"
	"github.com/igor-zatochniy/tts-reader/internal/progress"
	"github.com/igor-zatochniy/tts-reader/internal/tts"
)

const (
	defaultTTSTimeout = 2 * time.Minute
	previewRuneLimit  = 70
)

type App struct {
	cfg     tts.Config
	speaker tts.SpeakFunc
	stdout  io.Writer
	stderr  io.Writer
	ctx     context.Context
	pos     atomic.Int64
	canSave atomic.Bool
	book    book.FileIdentity
}

func main() {
	if desktopLauncher != nil && len(os.Args) == 1 {
		os.Exit(desktopLauncher())
	}
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, newSpeaker))
}

// Лише збірка з тегом desktop запускає вікно без аргументів.
var desktopLauncher func() int

func run(args []string, stdout, stderr io.Writer, makeSpeaker tts.SpeakerFactory) int {
	return runWithOptions(args, stdout, stderr, makeSpeaker, true)
}

func runWithOptions(args []string, stdout, stderr io.Writer, makeSpeaker tts.SpeakerFactory, enableSignals bool) (exitCode int) {
	if len(args) > 0 {
		switch args[0] {
		case "serve":
			return runServe(args[1:], stdout, stderr, makeSpeaker, listVoices, enableSignals)
		case "read":
			args = args[1:]
		}
	}

	cfg, err := parseConfig(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "Помилка: %v\n", err)
		return 2
	}
	sameFile, err := book.PathsReferToSameFile(cfg.BookFile, cfg.SaveFile)
	if err != nil {
		fmt.Fprintf(stderr, "Помилка: не вдалося перевірити шляхи книги та прогресу: %v\n", err)
		return 2
	}
	if sameFile {
		fmt.Fprintln(stderr, "Помилка: файл книги та файл прогресу мають бути різними")
		return 2
	}
	progressLease, err := progress.AcquireLease(cfg.SaveFile)
	if err != nil {
		if errors.Is(err, progress.ErrInUse) {
			fmt.Fprintf(stderr, "Помилка: файл прогресу вже використовується іншим процесом: %s\n", cfg.SaveFile)
		} else {
			fmt.Fprintf(stderr, "Помилка: не вдалося заблокувати файл прогресу %q: %v\n", cfg.SaveFile, err)
		}
		return 1
	}
	defer progressLease.Close()

	ctx := context.Background()
	cleanupSignals := func() {}
	if enableSignals {
		ctx, cleanupSignals = interruptContext()
	}
	defer cleanupSignals()

	var speak tts.SpeakFunc
	if tts.IsNeural(cfg.Voice) {
		engine := newPlaybackEngines(makeSpeaker, listVoices)(cfg)
		if live, ok := engine.(tts.LiveEngine); ok {
			defer live.Close()
		}
		speak = engine.Speak
	} else {
		speak = makeSpeaker(cfg)
	}
	app := &App{
		cfg:     cfg,
		speaker: speak,
		stdout:  stdout,
		stderr:  stderr,
		ctx:     ctx,
	}

	// Після panic зберігаємо позицію лише тоді, коли наявний progress уже перевірено.
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(stderr, "\n[КРИТИЧНА ПОМИЛКА] Паніка: %v\n", r)
			if app.canSave.Load() {
				if err := app.saveProgress(app.pos.Load()); err != nil {
					fmt.Fprintf(stderr, "Помилка: не вдалося зберегти прогрес після паніки: %v\n", err)
				}
			}
			exitCode = 1
		}
	}()

	bookIdentity, err := book.InspectFileContext(app.ctx, cfg.BookFile)
	if errors.Is(err, book.ErrNotUTF8) {
		fmt.Fprintf(stderr, "Помилка: файл книги %q не є текстом у кодуванні UTF-8; збережи його в UTF-8 і повтори запуск\n", cfg.BookFile)
		return 1
	}
	if err != nil {
		fmt.Fprintf(stderr, "Помилка: не вдалося прочитати файл книги %q: %v\n", cfg.BookFile, err)
		return 1
	}
	app.book = bookIdentity
	savedPos, hasSave, err := app.loadProgress(bookIdentity)
	if err != nil {
		fmt.Fprintf(stderr, "Помилка: %v\n", err)
		return 1
	}
	app.pos.Store(savedPos)
	app.canSave.Store(true)

	bookSize := bookIdentity.Size
	if bookSize == 0 {
		fmt.Fprintln(stdout, "--- ПОРОЖНЯ КНИГА ---")
		fmt.Fprintf(stdout, "Книга: %s\n", cfg.BookFile)
		fmt.Fprintf(stdout, "Збереження: %s\n", cfg.SaveFile)
		fmt.Fprintln(stdout, "Прогрес: 100.00%")
		if err := app.saveProgress(0); err != nil {
			fmt.Fprintf(stderr, "Помилка: не вдалося записати прогрес: %v\n", err)
			return 1
		}
		return 0
	}

	startPos, err := app.resolveStartPosition(savedPos, hasSave)
	if err != nil {
		fmt.Fprintf(stderr, "Помилка: %v\n", err)
		return 1
	}
	app.pos.Store(startPos)

	preview, err := chunk.PreviewTextFromFile(cfg.BookFile, startPos, previewRuneLimit)
	if err != nil {
		fmt.Fprintf(stderr, "Помилка: не вдалося прочитати попередній перегляд книги: %v\n", err)
		return 1
	}

	fmt.Fprintf(stdout, "Книга: %s\n", cfg.BookFile)
	fmt.Fprintf(stdout, "Збереження: %s\n", cfg.SaveFile)
	fmt.Fprintf(stdout, "Розмір фрагмента: %d символів\n", cfg.ChunkSize)
	if cfg.Voice == "" {
		fmt.Fprintln(stdout, "Голос: системний за замовчуванням")
	} else {
		fmt.Fprintf(stdout, "Голос: %s\n", cfg.Voice)
	}
	fmt.Fprintf(stdout, "Прогрес: %.2f%%\n", progress.Percent(startPos, bookSize))
	fmt.Fprintf(stdout, "Текст: \"...%s...\"\n", preview)
	fmt.Fprintln(stdout, "Ctrl+C для виходу.")
	fmt.Fprintln(stdout, "------------------------------------------------")

	bookFile, stableIdentity, err := book.OpenStableReadContext(app.ctx, cfg.BookFile)
	if err != nil {
		fmt.Fprintf(stderr, "Помилка: не вдалося відкрити файл книги %q: %v\n", cfg.BookFile, err)
		return 1
	}
	defer bookFile.Close()
	if !book.SameFile(app.book, stableIdentity) {
		fmt.Fprintln(stderr, "Помилка: файл книги змінено перед початком читання")
		return 1
	}

	if _, err := bookFile.Seek(startPos, io.SeekStart); err != nil {
		fmt.Fprintf(stderr, "Помилка: не вдалося перейти до позиції %d bytes у книзі: %v\n", startPos, err)
		return 1
	}

	reader, err := chunk.NewStreamingReader(bookFile, startPos, cfg.ChunkSize)
	if err != nil {
		fmt.Fprintf(stderr, "Помилка: %v\n", err)
		return 1
	}

	for {
		if app.ctx.Err() != nil {
			return app.persistInterruptedProgress()
		}

		chunk, err := reader.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			pos := app.pos.Load()
			fmt.Fprintf(stderr, "\n[ПОМИЛКА ЧИТАННЯ] Не вдалося прочитати фрагмент на позиції %d bytes: %v\n", pos, err)
			if saveErr := app.saveProgress(pos); saveErr != nil {
				fmt.Fprintf(stderr, "Помилка: не вдалося зберегти прогрес після збою читання: %v\n", saveErr)
			}
			return 1
		}
		if chunk.EndByte > bookSize {
			pos := app.pos.Load()
			fmt.Fprintln(stderr, "\n[ПОМИЛКА КНИГИ] Файл книги змінено під час читання: фрагмент виходить за початковий розмір")
			if saveErr := app.saveProgress(pos); saveErr != nil {
				fmt.Fprintf(stderr, "Помилка: не вдалося зберегти прогрес після зміни книги: %v\n", saveErr)
			}
			return 1
		}
		info, statErr := bookFile.Stat()
		if statErr != nil || !book.SameFileMetadata(app.book, info) {
			pos := app.pos.Load()
			if statErr != nil {
				fmt.Fprintf(stderr, "\n[ПОМИЛКА КНИГИ] Не вдалося перевірити файл перед озвученням фрагмента: %v\n", statErr)
			} else {
				fmt.Fprintln(stderr, "\n[ПОМИЛКА КНИГИ] Файл книги змінено під час читання")
			}
			if saveErr := app.saveProgress(pos); saveErr != nil {
				fmt.Fprintf(stderr, "Помилка: не вдалося зберегти прогрес після зміни книги: %v\n", saveErr)
			}
			return 1
		}

		app.pos.Store(chunk.StartByte)
		if err := app.speaker(app.ctx, chunk.Text); err != nil {
			if app.ctx.Err() != nil {
				return app.persistInterruptedProgress()
			}
			pos := app.pos.Load()
			engine := "Windows SAPI"
			if voice, ok := tts.ParseSelection(cfg.Voice); ok {
				if voice.Provider == tts.Supertonic {
					engine = "Supertonic 3"
				} else {
					engine = "Google Chirp 3 HD"
				}
			} else if tts.IsNeural(cfg.Voice) {
				engine = "TTS"
			}
			fmt.Fprintf(stderr, "\n[ПОМИЛКА TTS] %s, позиція %d bytes: %v\n", engine, pos, err)
			if saveErr := app.saveProgress(pos); saveErr != nil {
				fmt.Fprintf(stderr, "Помилка: не вдалося зберегти прогрес після збою TTS: %v\n", saveErr)
			}
			return 1
		}

		app.pos.Store(chunk.EndByte)
		if err := app.saveProgress(app.pos.Load()); err != nil {
			fmt.Fprintf(stderr, "Помилка: не вдалося записати прогрес: %v\n", err)
			return 1
		}
	}

	currentBook, err := book.InspectFileContext(app.ctx, cfg.BookFile)
	if err != nil || !book.SameFile(app.book, currentBook) {
		pos := app.pos.Load()
		if err != nil {
			fmt.Fprintf(stderr, "\n[ПОМИЛКА КНИГИ] Не вдалося перевірити файл після читання: %v\n", err)
		} else {
			fmt.Fprintln(stderr, "\n[ПОМИЛКА КНИГИ] Файл книги змінено під час читання")
		}
		if saveErr := app.saveProgress(pos); saveErr != nil {
			fmt.Fprintf(stderr, "Помилка: не вдалося зберегти прогрес після зміни книги: %v\n", saveErr)
		}
		return 1
	}

	if err := app.saveProgress(0); err != nil {
		fmt.Fprintf(stderr, "Помилка: не вдалося скинути прогрес після завершення: %v\n", err)
		return 1
	}
	return 0
}

func parseConfig(args []string, output io.Writer) (tts.Config, error) {
	fs := flag.NewFlagSet("audiobook", flag.ContinueOnError)
	fs.SetOutput(output)

	cfg := tts.Config{}
	fs.StringVar(&cfg.BookFile, "book", "book.txt", "Шлях до текстового файлу книги")
	fs.StringVar(&cfg.SaveFile, "save", "", "Шлях до файлу прогресу")
	fs.StringVar(&cfg.StartPhrase, "start", "", "Фраза для старту, яка ігнорує збережену позицію після перевірки progress")
	fs.StringVar(&cfg.Voice, "voice", "", "Назва SAPI, supertonic:uk:F1 (локально) або chirp:ru:Charon (Google Cloud)")
	fs.IntVar(&cfg.ChunkSize, "chunk", chunk.DefaultSize, "Розмір фрагмента для озвучення у символах")
	fs.DurationVar(&cfg.TTSTimeout, "tts-timeout", defaultTTSTimeout, "Максимальний час очікування одного TTS-фрагмента")

	if err := fs.Parse(args); err != nil {
		return tts.Config{}, err
	}
	if fs.NArg() != 0 {
		return tts.Config{}, fmt.Errorf("неочікувані аргументи: %v", fs.Args())
	}
	if err := chunk.ValidateSize(cfg.ChunkSize); err != nil {
		return tts.Config{}, fmt.Errorf("значення -chunk має бути між 1 і %d: %w", chunk.MaxSize, err)
	}
	if cfg.TTSTimeout <= 0 {
		return tts.Config{}, fmt.Errorf("значення -tts-timeout має бути більшим за 0")
	}
	if strings.TrimSpace(cfg.SaveFile) == "" {
		cfg.SaveFile = book.DefaultProgressPath(cfg.BookFile)
	}
	return cfg, nil
}

func (a *App) resolveStartPosition(savedPos int64, hasSave bool) (int64, error) {
	if a.cfg.StartPhrase != "" {
		fmt.Fprintf(a.stdout, "--- ПОШУК ФРАЗИ: %q ---\n", a.cfg.StartPhrase)
		idx, found, err := chunk.FindPhraseOffset(a.cfg.BookFile, a.cfg.StartPhrase)
		if err != nil {
			return 0, fmt.Errorf("не вдалося знайти стартову фразу: %w", err)
		}
		if !found {
			// Старт з початку перезаписав би збережену позицію, тому помилка у фразі має зупиняти запуск.
			return 0, fmt.Errorf("стартову фразу %q не знайдено; збережений прогрес не змінено", a.cfg.StartPhrase)
		}
		fmt.Fprintln(a.stdout, "Фразу знайдено. Починаю читання з неї.")
		return idx, nil
	}

	if hasSave {
		fmt.Fprintln(a.stdout, "--- ЗАВАНТАЖЕННЯ ПРОГРЕСУ ---")
		return savedPos, nil
	}

	fmt.Fprintln(a.stdout, "--- НОВЕ ЧИТАННЯ ---")
	return 0, nil
}

func (a *App) loadProgress(bookIdentity book.FileIdentity) (int64, bool, error) {
	file, err := progress.ReadForBook(progress.BookForProgress(a.cfg.BookFile, a.cfg.SaveFile, bookIdentity))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, false, nil
		}
		if errors.Is(err, progress.ErrFormat) {
			return 0, false, fmt.Errorf("файл прогресу має непідтримуваний формат: %w", err)
		}
		return 0, false, fmt.Errorf("не вдалося прочитати файл прогресу %q: %w", a.cfg.SaveFile, err)
	}

	var p progress.Progress
	if err := json.Unmarshal(file, &p); err != nil {
		return 0, false, fmt.Errorf("файл прогресу має некоректний JSON: %w", err)
	}
	pos, err := progress.ValidateForBook(progress.BookForProgress(a.cfg.BookFile, a.cfg.SaveFile, bookIdentity), p, bookIdentity.Size)
	if err != nil {
		switch {
		case errors.Is(err, progress.ErrBookMismatch):
			return 0, false, fmt.Errorf("файл прогресу %q належить іншій книзі або попередній версії тексту; щоб почати книгу заново, видали цей файл або вкажи інший через -save", a.cfg.SaveFile)
		case errors.Is(err, progress.ErrPositionOutside):
			return 0, false, fmt.Errorf("файл прогресу має позицію поза межами книги: %d", p.LastPosition)
		case errors.Is(err, progress.ErrFormat):
			return 0, false, fmt.Errorf("файл прогресу має непідтримуваний формат: %w", err)
		default:
			return 0, false, fmt.Errorf("файл прогресу несумісний з поточною книгою: %w", err)
		}
	}
	isBoundary, err := chunk.IsFileUTF8Boundary(a.cfg.BookFile, pos, bookIdentity.Size)
	if err != nil {
		return 0, false, fmt.Errorf("не вдалося перевірити UTF-8 межу прогресу: %w", err)
	}
	if !isBoundary {
		return 0, false, fmt.Errorf("файл прогресу має позицію всередині UTF-8 символу: %d", pos)
	}
	if pos == bookIdentity.Size {
		return 0, false, nil
	}
	return pos, true, nil
}

func (a *App) saveProgress(pos int64) error {
	progressBook := progress.BookForProgress(a.cfg.BookFile, a.cfg.SaveFile, a.book)
	if progressBook.File.Fingerprint == "" {
		identity, err := book.InspectFile(a.cfg.BookFile)
		if err != nil {
			return fmt.Errorf("не вдалося отримати ідентичність книги для прогресу: %w", err)
		}
		progressBook = progress.BookForProgress(a.cfg.BookFile, a.cfg.SaveFile, identity)
	}

	data, err := json.Marshal(progress.ProgressForBook(progressBook, pos))
	if err != nil {
		return fmt.Errorf("не вдалося серіалізувати прогрес: %w", err)
	}
	if err := progress.WriteFileReplace(a.cfg.SaveFile, data, 0600); err != nil {
		return fmt.Errorf("не вдалося записати файл %q: %w", a.cfg.SaveFile, err)
	}
	return nil
}

func interruptContext() (context.Context, func()) {
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	ctx, cleanup := interruptContextWithSignals(signals, os.Exit)

	return ctx, func() {
		signal.Stop(signals)
		cleanup()
	}
}

func interruptContextWithSignals(signals <-chan os.Signal, exit func(int)) (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	stop := make(chan struct{})
	done := make(chan struct{})
	var cleanupOnce sync.Once

	go func() {
		defer close(done)
		select {
		case <-signals:
			cancel()
		case <-stop:
			return
		}

		select {
		case <-signals:
			exit(130)
		case <-stop:
			return
		}
	}()

	return ctx, func() {
		cleanupOnce.Do(func() {
			close(stop)
			cancel()
		})
		<-done
	}
}

func (a *App) persistInterruptedProgress() int {
	fmt.Fprintln(a.stdout, "\n--- ЗБЕРЕЖЕННЯ ПЕРЕД ВИХОДОМ... ---")
	if err := a.saveProgress(a.pos.Load()); err != nil {
		fmt.Fprintf(a.stderr, "Помилка: не вдалося зберегти прогрес: %v\n", err)
		return 1
	}
	return 0
}

// Розбиваємо текст по rune, щоб не різати UTF-8 символи; позиція прогресу рахується у байтах.
func splitTextSmart(text string, limit int) []string {
	if text == "" {
		return nil
	}
	if limit <= 0 {
		return []string{text}
	}

	var chunks []string
	runes := []rune(text)
	for len(runes) > 0 {
		if len(runes) <= limit {
			chunks = append(chunks, string(runes))
			break
		}

		cut := limit
		found := false
		for i := limit; i > limit/2; i-- {
			if runes[i] == '.' || runes[i] == '!' || runes[i] == '?' || runes[i] == '\n' {
				cut = i + 1
				found = true
				break
			}
		}
		if !found {
			for i := limit; i > limit/2; i-- {
				if runes[i] == ' ' {
					cut = i + 1
					found = true
					break
				}
			}
		}
		if !found {
			cut = limit
		}

		chunks = append(chunks, string(runes[:cut]))
		runes = runes[cut:]
	}
	return chunks
}
