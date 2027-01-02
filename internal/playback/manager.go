package playback

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	bookpkg "github.com/igor-zatochniy/tts-reader/internal/book"
	"github.com/igor-zatochniy/tts-reader/internal/chunk"
	"github.com/igor-zatochniy/tts-reader/internal/events"
	"github.com/igor-zatochniy/tts-reader/internal/progress"
	"github.com/igor-zatochniy/tts-reader/internal/tts"
)

const (
	Stopped  = "stopped"
	Stopping = "stopping"
	Playing  = "playing"
	Paused   = "paused"
	Finished = "finished"
	Failed   = "failed"
)

var (
	ErrActive              = errors.New("playback active")
	ErrStopping            = errors.New("playback stopping")
	ErrNotPlaying          = errors.New("playback not playing")
	ErrNotPaused           = errors.New("playback not paused")
	ErrShuttingDown        = errors.New("playback manager shutting down")
	ErrBookIDRequired      = errors.New("book_id required")
	ErrCurrentByteRequired = errors.New("current_byte required")
	ErrVoiceSettings       = errors.New("invalid speech rate or volume")
)

type PlaybackSnapshot struct {
	State           string  `json:"state"`
	BookID          string  `json:"book_id,omitempty"`
	ProgressPercent float64 `json:"progress_percent"`
	SpokenByte      int64   `json:"spoken_byte,omitempty"`
	CurrentByte     int64   `json:"current_byte"`
	Voice           string  `json:"voice,omitempty"`
	ChunkSize       int     `json:"chunk_size,omitempty"`
	ErrorCode       string  `json:"error_code,omitempty"`
}

type StartRequest struct {
	Rate      int    `json:"rate,omitempty"`
	Volume    *int   `json:"volume,omitempty"`
	BookID    string `json:"book_id"`
	Voice     string `json:"voice,omitempty"`
	ChunkSize *int   `json:"chunk_size,omitempty"`
}

type SetPositionRequest struct {
	BookID      string `json:"book_id"`
	CurrentByte *int64 `json:"current_byte"`
}

type PlaybackEvent struct {
	Seq      uint64           `json:"seq"`
	Type     string           `json:"type"`
	Time     time.Time        `json:"time"`
	Playback PlaybackSnapshot `json:"playback"`
}

type EventBroker struct {
	broker *events.Broker[PlaybackEvent]
}

type playbackEventStream interface {
	subscribeSnapshot(PlaybackSnapshot) (<-chan PlaybackEvent, func())
	PublishPlayback(string, PlaybackSnapshot)
}

type EngineFactory = tts.EngineFactory
type ProgressStore = progress.ProgressStore
type TTSEngine = tts.Engine

func NewEventBroker() *EventBroker {
	return &EventBroker{
		broker: events.NewBroker(events.Options[PlaybackEvent]{
			IsLossy: func(event PlaybackEvent) bool {
				return event.Type == "speech.progress" || event.Type == "chunk.started" || event.Type == "progress.updated"
			},
			Sequence: func(event PlaybackEvent) uint64 {
				return event.Seq
			},
			WithMetadata: func(event PlaybackEvent, seq uint64, at time.Time) PlaybackEvent {
				event.Seq = seq
				event.Time = at
				return event
			},
		}),
	}
}

func (b *EventBroker) subscribeSnapshot(snapshot PlaybackSnapshot) (<-chan PlaybackEvent, func()) {
	return b.broker.SubscribeWithInitial(PlaybackEvent{
		Type:     "playback.snapshot",
		Playback: snapshot,
	})
}

func (b *EventBroker) Publish(event PlaybackEvent) {
	b.broker.Publish(event)
}

func (b *EventBroker) PublishPlayback(eventType string, snapshot PlaybackSnapshot) {
	b.broker.Publish(PlaybackEvent{Type: eventType, Playback: snapshot})
}

type playbackSession struct {
	id            uint64
	ctx           context.Context
	cancel        context.CancelFunc
	done          chan struct{}
	engine        TTSEngine
	progressLease *progress.Lease
	stopDone      chan struct{}
	stopStarted   bool
	stopFinished  bool
	engineStopErr error
	finalErr      error
	resumeAt      *int64 // Тільки явна зміна налаштувань або перехід, не звичайний Stop.
	coldPause     bool
}

type sessionResult struct {
	state    string
	position int64
	err      error
}

// controlGate серіалізує команди з можливістю скасувати очікування без окремої goroutine.
type controlGate chan struct{}

func (g controlGate) Lock() {
	g <- struct{}{}
}

func (g controlGate) LockContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case g <- struct{}{}:
		if err := ctx.Err(); err != nil {
			g.Unlock()
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g controlGate) Unlock() {
	<-g
}

type PlaybackManager struct {
	controlMu  controlGate
	mu         sync.Mutex
	cond       *sync.Cond
	engines    EngineFactory
	ttsTimeout time.Duration
	events     playbackEventStream
	progress   ProgressStore

	state             string
	book              bookpkg.Book
	currentByte       int64
	spokenByte        int64
	currentChunkStart int64
	durablePosition   int64
	voice             string
	chunkSize         int
	lastErr           error
	nextID            uint64
	active            *playbackSession
	shuttingDown      atomic.Bool
}

func ValidateStartRequest(req StartRequest) (int, error) {
	if req.Rate < -10 || req.Rate > 10 || req.Volume != nil && (*req.Volume < 0 || *req.Volume > 100) {
		return 0, ErrVoiceSettings
	}
	if strings.TrimSpace(req.BookID) == "" {
		return 0, ErrBookIDRequired
	}
	if req.ChunkSize == nil {
		return chunk.DefaultSize, nil
	}
	if err := chunk.ValidateSize(*req.ChunkSize); err != nil {
		return 0, err
	}
	return *req.ChunkSize, nil
}

func ValidateSetPositionRequest(req SetPositionRequest) (int64, error) {
	if strings.TrimSpace(req.BookID) == "" {
		return 0, ErrBookIDRequired
	}
	if req.CurrentByte == nil {
		return 0, ErrCurrentByteRequired
	}
	if *req.CurrentByte < 0 {
		return 0, progress.ErrPositionOutside
	}
	return *req.CurrentByte, nil
}

func NewManager(engines EngineFactory, ttsTimeout time.Duration, events *EventBroker) *PlaybackManager {
	return NewManagerWithProgress(engines, ttsTimeout, events, progress.JSONProgressStore{})
}

func NewManagerWithProgress(engines EngineFactory, ttsTimeout time.Duration, events *EventBroker, progressStore ProgressStore) *PlaybackManager {
	if events == nil {
		events = NewEventBroker()
	}
	return newManagerWithEventStream(engines, ttsTimeout, events, progressStore)
}

func newManagerWithEventStream(engines EngineFactory, ttsTimeout time.Duration, events playbackEventStream, progressStore ProgressStore) *PlaybackManager {
	if progressStore == nil {
		progressStore = progress.JSONProgressStore{}
	}
	m := &PlaybackManager{
		controlMu:  make(controlGate, 1),
		engines:    engines,
		ttsTimeout: ttsTimeout,
		events:     events,
		progress:   progressStore,
		state:      Stopped,
		chunkSize:  chunk.DefaultSize,
	}
	m.cond = sync.NewCond(&m.mu)
	return m
}

func (m *PlaybackManager) Start(book bookpkg.Book, req StartRequest) (PlaybackSnapshot, error) {
	return m.StartContext(context.Background(), book, req)
}

func (m *PlaybackManager) StartContext(opCtx context.Context, book bookpkg.Book, req StartRequest) (PlaybackSnapshot, error) {
	if opCtx == nil {
		opCtx = context.Background()
	}
	if err := opCtx.Err(); err != nil {
		return PlaybackSnapshot{}, err
	}
	if err := m.controlMu.LockContext(opCtx); err != nil {
		return PlaybackSnapshot{}, err
	}
	defer m.controlMu.Unlock()

	return m.startLocked(opCtx, book, req, false)
}

// RestartContext змінює голос або позицію активної книги. Без target беремо
// останнє слово SAPI, а без подій слова — початок поточного фрагмента.
// Поки триває перехід, інший запит не може підмінити книгу чи зняти паузу.
func (m *PlaybackManager) RestartContext(ctx context.Context, req StartRequest, target *int64, play bool) (PlaybackSnapshot, error) {
	if _, err := ValidateStartRequest(req); err != nil {
		return PlaybackSnapshot{}, err
	}
	if err := m.controlMu.LockContext(ctx); err != nil {
		return PlaybackSnapshot{}, err
	}
	defer m.controlMu.Unlock()
	m.mu.Lock()
	if m.shuttingDown.Load() {
		m.mu.Unlock()
		return PlaybackSnapshot{}, ErrShuttingDown
	}
	session, book := m.active, m.book
	if session == nil || book.ID != req.BookID || (m.state != Playing && m.state != Paused) {
		m.mu.Unlock()
		return PlaybackSnapshot{}, ErrNotPlaying
	}
	paused := m.state == Paused && !play
	at := max(m.spokenByte, m.currentByte)
	m.mu.Unlock()
	if target != nil {
		at = *target
	}
	if at < 0 || at >= book.Size {
		return PlaybackSnapshot{}, progress.ErrPositionOutside
	}
	if ok, err := chunk.IsFileUTF8Boundary(book.Path, at, book.Size); err != nil {
		return PlaybackSnapshot{}, err
	} else if !ok {
		return PlaybackSnapshot{}, progress.ErrPositionInside
	}
	if err := ctx.Err(); err != nil {
		return PlaybackSnapshot{}, err
	}
	m.mu.Lock()
	if m.active != session || session.stopStarted || m.shuttingDown.Load() {
		m.mu.Unlock()
		return PlaybackSnapshot{}, ErrNotPlaying
	}
	session.resumeAt = &at
	// stopLocked приймає вже захоплений mu і звільняє його до зупинки рушія.
	if snap, err := m.stopLocked(ctx); err != nil {
		return snap, err
	}
	return m.startLocked(ctx, book, req, paused)
}

func (m *PlaybackManager) startLocked(opCtx context.Context, book bookpkg.Book, req StartRequest, paused bool) (PlaybackSnapshot, error) {
	if m.shuttingDown.Load() {
		return PlaybackSnapshot{}, ErrShuttingDown
	}

	chunkSize, err := ValidateStartRequest(req)
	if err != nil {
		return PlaybackSnapshot{}, err
	}
	m.mu.Lock()
	if m.state == Stopping {
		m.mu.Unlock()
		return PlaybackSnapshot{}, ErrStopping
	}
	if m.active != nil || m.state == Playing || m.state == Paused {
		m.mu.Unlock()
		return PlaybackSnapshot{}, ErrActive
	}
	m.mu.Unlock()

	currentFile, err := bookpkg.InspectFileContext(opCtx, book.Path)
	if err != nil {
		return PlaybackSnapshot{}, fmt.Errorf("inspect current book file: %w", err)
	}
	if !bookpkg.SameFile(book.File, currentFile) {
		return PlaybackSnapshot{}, fmt.Errorf("%w: book file changed after registration", bookpkg.ErrModified)
	}
	book.Size = currentFile.Size
	book.File = currentFile

	progressLease, err := progress.AcquireLease(book.SaveFile)
	if err != nil {
		return PlaybackSnapshot{}, err
	}
	leaseOwned := true
	defer func() {
		if leaseOwned {
			_ = progressLease.Close()
		}
	}()

	startPos, err := m.progress.Load(book, currentFile.Size)
	if err != nil {
		return PlaybackSnapshot{}, err
	}
	if err := opCtx.Err(); err != nil {
		return PlaybackSnapshot{}, err
	}
	if m.shuttingDown.Load() {
		return PlaybackSnapshot{}, ErrShuttingDown
	}

	ctx, cancel := context.WithCancel(context.Background())
	engine := m.engines(tts.Config{
		BookFile:   book.Path,
		SaveFile:   book.SaveFile,
		Voice:      req.Voice,
		Rate:       req.Rate,
		Volume:     req.Volume,
		ChunkSize:  chunkSize,
		TTSTimeout: m.ttsTimeout,
	})

	if m.shuttingDown.Load() {
		cancel()
		return PlaybackSnapshot{}, ErrShuttingDown
	}

	m.mu.Lock()
	if m.shuttingDown.Load() {
		m.mu.Unlock()
		cancel()
		return PlaybackSnapshot{}, ErrShuttingDown
	}
	if m.state == Stopping {
		m.mu.Unlock()
		cancel()
		return PlaybackSnapshot{}, ErrStopping
	}
	if m.active != nil || m.state == Playing || m.state == Paused {
		m.mu.Unlock()
		cancel()
		return PlaybackSnapshot{}, ErrActive
	}
	m.nextID++
	session := &playbackSession{
		id:            m.nextID,
		ctx:           ctx,
		cancel:        cancel,
		done:          make(chan struct{}),
		engine:        engine,
		progressLease: progressLease,
		stopDone:      make(chan struct{}),
	}
	event := "playback.started"
	m.state = Playing
	if paused {
		m.state, event = Paused, "playback.paused"
		session.coldPause = true
	}
	m.book = book
	m.spokenByte = 0
	m.currentByte = startPos
	m.currentChunkStart = startPos
	m.durablePosition = startPos
	m.voice = req.Voice
	m.chunkSize = chunkSize
	m.lastErr = nil
	m.active = session
	snapshot := m.publishLocked(event)
	m.mu.Unlock()
	leaseOwned = false

	go m.play(session, book, startPos, chunkSize)
	return snapshot, nil
}

func (m *PlaybackManager) Pause() (PlaybackSnapshot, error) {
	return m.changePause(Playing, Paused, "playback.paused", ErrNotPlaying, nil)
}

func (m *PlaybackManager) Resume() (PlaybackSnapshot, error) {
	return m.changePause(Paused, Playing, "playback.resumed", ErrNotPaused, nil)
}

// ResumeSelection binds a window's permission to the exact book and voice
// it checked. A different window can change either while the dialog is open.
type ResumeSelection struct {
	BookID string `json:"book_id"`
	Voice  string `json:"voice"`
}

func (m *PlaybackManager) ResumeFor(selection ResumeSelection) (PlaybackSnapshot, error) {
	return m.changePause(Paused, Playing, "playback.resumed", ErrNotPaused, &selection)
}

func (m *PlaybackManager) changePause(from, to, event string, invalid error, expected *ResumeSelection) (PlaybackSnapshot, error) {
	m.controlMu.Lock()
	defer m.controlMu.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.shuttingDown.Load() {
		return m.snapshotLocked(), ErrShuttingDown
	}
	session := m.active
	if m.state != from || session == nil {
		return m.snapshotLocked(), invalid
	}
	if expected != nil && (m.book.ID != expected.BookID || m.voice != expected.Voice) {
		return m.snapshotLocked(), ErrNotPaused
	}
	if live, ok := session.engine.(tts.LiveEngine); ok && !session.coldPause {
		// Не тримаємо mu, поки Windows підтверджує команду.
		m.mu.Unlock()
		err := live.SetPaused(session.ctx, to == Paused)
		m.mu.Lock()
		if m.active != session || m.state != from {
			return m.snapshotLocked(), invalid
		}
		if err != nil {
			return m.snapshotLocked(), err
		}
	}
	m.state = to
	session.coldPause = false
	if to == Playing {
		m.cond.Broadcast()
	}
	return m.publishLocked(event), nil
}

func (m *PlaybackManager) SetVolume(ctx context.Context, volume int) error {
	if volume < 0 || volume > 100 {
		return ErrVoiceSettings
	}
	if err := m.controlMu.LockContext(ctx); err != nil {
		return err
	}
	defer m.controlMu.Unlock()
	m.mu.Lock()
	session := m.active
	available := session != nil && (m.state == Playing || m.state == Paused)
	m.mu.Unlock()
	if !available || m.shuttingDown.Load() {
		return ErrNotPlaying
	}
	live, ok := session.engine.(tts.LiveEngine)
	if !ok {
		return ErrVoiceSettings
	}
	return live.SetVolume(ctx, volume)
}

func (m *PlaybackManager) Stop(ctx context.Context) (PlaybackSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	// Після BeginShutdown нова сесія вже не може пройти фінальну перевірку Start.
	// Це дозволяє Stop не чекати controlMu, зайнятий тривалим файловим I/O.
	if !m.shuttingDown.Load() {
		if err := m.controlMu.LockContext(ctx); err != nil {
			return m.Snapshot(), err
		}
		defer m.controlMu.Unlock()
	}

	m.mu.Lock()
	return m.stopLocked(ctx)
}

// Викликається під m.mu. На всіх шляхах повернення m.mu вже звільнений.
func (m *PlaybackManager) stopLocked(ctx context.Context) (PlaybackSnapshot, error) {
	session := m.active
	if session == nil {
		m.state = Stopped
		m.lastErr = nil
		snapshot := m.publishLocked("playback.stopped")
		m.mu.Unlock()
		return snapshot, nil
	}

	startStop := !session.stopStarted
	if startStop {
		session.stopStarted = true
		m.state = Stopping
		m.lastErr = nil
		m.cond.Broadcast()
		m.publishLocked("playback.stopping")
	}
	m.mu.Unlock()

	if startStop {
		session.cancel()
		engineStopErr := session.engine.Stop(ctx)
		m.mu.Lock()
		if !session.stopFinished {
			session.engineStopErr = engineStopErr
			session.stopFinished = true
			close(session.stopDone)
		}
		m.mu.Unlock()
	}

	return m.waitForSessionStop(ctx, session)
}

func (m *PlaybackManager) waitForSessionStop(ctx context.Context, session *playbackSession) (PlaybackSnapshot, error) {
	select {
	case <-session.done:
		m.mu.Lock()
		snapshot := m.snapshotLocked()
		finalErr := session.finalErr
		m.mu.Unlock()
		return snapshot, finalErr
	case <-ctx.Done():
		select {
		case <-session.done:
			m.mu.Lock()
			snapshot := m.snapshotLocked()
			finalErr := session.finalErr
			m.mu.Unlock()
			return snapshot, finalErr
		default:
		}
	}

	m.mu.Lock()
	snapshot := m.snapshotLocked()
	if m.active != session {
		finalErr := session.finalErr
		m.mu.Unlock()
		return snapshot, finalErr
	}
	engineStopErr := session.engineStopErr
	m.mu.Unlock()
	snapshot.ErrorCode = "playback_stopping"
	return snapshot, errors.Join(engineStopErr, ctx.Err(), ErrStopping)
}

func (m *PlaybackManager) SetPosition(book bookpkg.Book, pos int64) (PlaybackSnapshot, error) {
	return m.SetPositionContext(context.Background(), book, pos)
}

func (m *PlaybackManager) SetPositionContext(opCtx context.Context, book bookpkg.Book, pos int64) (PlaybackSnapshot, error) {
	if opCtx == nil {
		opCtx = context.Background()
	}
	if err := opCtx.Err(); err != nil {
		return PlaybackSnapshot{}, err
	}
	if err := m.controlMu.LockContext(opCtx); err != nil {
		return PlaybackSnapshot{}, err
	}
	defer m.controlMu.Unlock()

	if m.shuttingDown.Load() {
		return m.Snapshot(), ErrShuttingDown
	}

	m.mu.Lock()
	if m.state == Stopping {
		snapshot := m.snapshotLocked()
		m.mu.Unlock()
		return snapshot, ErrStopping
	}
	if m.active != nil || m.state == Playing || m.state == Paused {
		snapshot := m.snapshotLocked()
		m.mu.Unlock()
		return snapshot, ErrActive
	}
	m.mu.Unlock()

	currentFile, err := bookpkg.InspectFileContext(opCtx, book.Path)
	if err != nil {
		return PlaybackSnapshot{}, fmt.Errorf("inspect current book file: %w", err)
	}
	if !bookpkg.SameFile(book.File, currentFile) {
		return PlaybackSnapshot{}, fmt.Errorf("%w: book file changed after registration", bookpkg.ErrModified)
	}
	book.Size = currentFile.Size
	book.File = currentFile

	if pos < 0 || pos > currentFile.Size {
		return PlaybackSnapshot{}, progress.ErrPositionOutside
	}
	ok, err := chunk.IsFileUTF8Boundary(book.Path, pos, currentFile.Size)
	if err != nil {
		return PlaybackSnapshot{}, fmt.Errorf("check UTF-8 boundary: %w", err)
	}
	if !ok {
		return PlaybackSnapshot{}, progress.ErrPositionInside
	}
	if err := opCtx.Err(); err != nil {
		return PlaybackSnapshot{}, err
	}
	progressLease, err := progress.AcquireLease(book.SaveFile)
	if err != nil {
		return PlaybackSnapshot{}, err
	}
	defer progressLease.Close()
	if err := m.progress.Save(book, pos); err != nil {
		return PlaybackSnapshot{}, fmt.Errorf("save position: %w", err)
	}

	m.mu.Lock()
	m.book = book
	m.currentByte = pos
	m.spokenByte = 0
	m.currentChunkStart = pos
	m.durablePosition = pos
	m.state = Stopped
	m.lastErr = nil
	snapshot := m.publishLocked("position.updated")
	m.mu.Unlock()

	return snapshot, nil
}

func (m *PlaybackManager) Snapshot() PlaybackSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotLocked()
}

// BeginShutdown забороняє запуск нових операцій відтворення перед фінальним Stop.
func (m *PlaybackManager) BeginShutdown() {
	m.mu.Lock()
	m.shuttingDown.Store(true)
	m.mu.Unlock()
}

// SubscribeEvents атомарно підписує клієнта та ставить актуальний snapshot першим у чергу.
func (m *PlaybackManager) SubscribeEvents() (<-chan PlaybackEvent, func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.events.subscribeSnapshot(m.snapshotLocked())
}

func (m *PlaybackManager) play(session *playbackSession, book bookpkg.Book, startPos int64, chunkSize int) {
	defer close(session.done)
	defer session.progressLease.Close()
	result := m.runPlayback(session, book, startPos, chunkSize)
	if live, ok := session.engine.(tts.LiveEngine); ok {
		live.Close()
	}
	session.cancel()
	m.finalizeSession(session, book, result)
}

func (m *PlaybackManager) runPlayback(session *playbackSession, book bookpkg.Book, startPos int64, chunkSize int) sessionResult {
	file, stableIdentity, err := bookpkg.OpenStableReadContext(session.ctx, book.Path)
	if err != nil {
		if session.ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return sessionResult{state: Stopped, position: startPos}
		}
		return sessionResult{state: Failed, position: startPos, err: err}
	}
	defer file.Close()
	if !bookpkg.SameFile(book.File, stableIdentity) {
		return sessionResult{
			state:    Failed,
			position: startPos,
			err:      fmt.Errorf("%w: stable playback handle does not match registered book", bookpkg.ErrModified),
		}
	}

	if _, err := file.Seek(startPos, io.SeekStart); err != nil {
		return sessionResult{state: Failed, position: startPos, err: err}
	}

	reader, err := chunk.NewStreamingReader(file, startPos, chunkSize)
	if err != nil {
		return sessionResult{state: Failed, position: startPos, err: err}
	}
	durablePosition := startPos
	quiet := quietVoice{start: startPos}

	for {
		if !m.waitUntilPlayable(session) {
			return sessionResult{state: Stopped}
		}

		chunk, err := reader.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				if err := validatePlaybackBookUnchanged(session.ctx, book); err != nil {
					if session.ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
						return sessionResult{state: Stopped, position: durablePosition}
					}
					return sessionResult{state: Failed, position: durablePosition, err: err}
				}
				if quiet.unheard() {
					return sessionResult{state: Failed, position: startPos, err: tts.ErrSilent}
				}
				return sessionResult{state: Finished, position: book.Size}
			}
			return sessionResult{state: Failed, position: m.current(), err: err}
		}
		if chunk.EndByte > book.Size {
			return sessionResult{
				state:    Failed,
				position: durablePosition,
				err:      fmt.Errorf("%w: chunk ends past registered book size", bookpkg.ErrModified),
			}
		}
		if err := validatePlaybackBookMetadata(file, book.File); err != nil {
			return sessionResult{state: Failed, position: durablePosition, err: err}
		}

		if !m.admitChunk(session, chunk.StartByte) {
			return sessionResult{state: Stopped}
		}
		if live, ok := session.engine.(tts.LiveEngine); ok {
			err = live.SpeakTracked(session.ctx, chunk.Text, func(offset int) {
				if offset < 0 || offset >= len(chunk.Text) {
					return
				}
				m.mu.Lock()
				if m.active == session && m.state == Playing && m.currentChunkStart == chunk.StartByte {
					m.spokenByte = chunk.BookByte(offset)
					m.publishLocked("speech.progress")
				}
				m.mu.Unlock()
			})
		} else {
			err = session.engine.Speak(session.ctx, chunk.Text)
		}
		if err == nil || (errors.Is(err, tts.ErrSilent) && !errors.Is(err, tts.ErrIncomplete)) {
			if quiet.note(chunk.StartByte, tts.Letters(chunk.Text), err != nil) {
				return sessionResult{state: Failed, position: quiet.start, err: err}
			}
			err = nil
		}
		if err != nil {
			if session.ctx.Err() != nil {
				return sessionResult{state: Stopped}
			}
			return sessionResult{state: Failed, position: chunk.StartByte, err: err}
		}
		if session.ctx.Err() != nil {
			return sessionResult{state: Stopped}
		}
		if err := m.progress.Save(book, chunk.EndByte); err != nil {
			return sessionResult{state: Failed, position: chunk.StartByte, err: fmt.Errorf("save progress: %w", err)}
		}
		m.markDurablePosition(session.id, chunk.EndByte)
		durablePosition = chunk.EndByte
		m.updateProgress(session.id, "progress.updated", chunk.EndByte)
	}
}

// quietVoice помічає голос, який не вміє читати цю книгу. Без перевірки він за
// хвилину «дочитав» би її в тиші, і збережене місце зникло б. Іншомовна цитата
// не має зупиняти книгу, тому після почутого мовлення терпимо довшу тишу.
type quietVoice struct {
	start   int64 // Початок тиші: сюди повертаємося після помилки.
	letters int
	heard   bool
}

const (
	quietAtStart = 400
	quietLater   = 1500
)

func (q *quietVoice) note(at int64, letters int, silent bool) bool {
	if !silent {
		if letters >= tts.MinJudgedLetters {
			q.heard, q.letters = true, 0
		}
		return false
	}
	if q.heard && q.letters == 0 {
		q.start = at
	}
	q.letters += letters
	return q.letters >= quietLater || !q.heard && q.letters >= quietAtStart
}

// unheard — короткий текст закінчився, а голос так нічого й не вимовив.
func (q *quietVoice) unheard() bool { return !q.heard && q.letters > 0 }

func validatePlaybackBookMetadata(file *os.File, expected bookpkg.FileIdentity) error {
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("%w: stat book before chunk playback: %v", bookpkg.ErrModified, err)
	}
	if !bookpkg.SameFileMetadata(expected, info) {
		return fmt.Errorf("%w: book metadata changed during playback", bookpkg.ErrModified)
	}
	return nil
}

func validatePlaybackBookUnchanged(ctx context.Context, book bookpkg.Book) error {
	currentFile, err := bookpkg.InspectFileContext(ctx, book.Path)
	if err != nil {
		return fmt.Errorf("%w: revalidate book after playback: %v", bookpkg.ErrModified, err)
	}
	if !bookpkg.SameFile(book.File, currentFile) {
		return fmt.Errorf("%w: book file changed during playback", bookpkg.ErrModified)
	}
	return nil
}

func (m *PlaybackManager) waitUntilPlayable(session *playbackSession) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for m.state == Paused && session.ctx.Err() == nil && m.active == session {
		m.cond.Wait()
	}
	return session.ctx.Err() == nil && m.state == Playing && m.active == session
}

// admitChunk не дозволяє вже прочитаному фрагменту перейти до TTS після підтвердження Pause.
func (m *PlaybackManager) admitChunk(session *playbackSession, pos int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for m.state == Paused && session.ctx.Err() == nil && m.active == session {
		m.cond.Wait()
	}
	if session.ctx.Err() != nil || m.state != Playing || m.active != session {
		return false
	}
	m.currentChunkStart = pos
	m.currentByte = pos
	m.spokenByte = 0
	m.publishLocked("chunk.started")
	return true
}

func (m *PlaybackManager) current() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.currentByte
}

func (m *PlaybackManager) updateProgress(sessionID uint64, eventType string, pos int64) {
	m.mu.Lock()
	if m.active == nil || m.active.id != sessionID {
		m.mu.Unlock()
		return
	}
	if m.state != Playing && m.state != Paused {
		m.mu.Unlock()
		return
	}
	m.currentByte = pos
	m.spokenByte = 0
	m.publishLocked(eventType)
	m.mu.Unlock()
}

func (m *PlaybackManager) finalizeSession(session *playbackSession, book bookpkg.Book, result sessionResult) {
	m.mu.Lock()
	if m.active != session {
		m.mu.Unlock()
		return
	}

	if result.state == Stopped || m.state == Stopping {
		result.state = Stopped
		for session.stopStarted && !session.stopFinished {
			m.mu.Unlock()
			<-session.stopDone
			m.mu.Lock()
			if m.active != session {
				m.mu.Unlock()
				return
			}
		}
	}

	var eventType string
	var finalErr error
	switch result.state {
	case Finished:
		if err := m.progress.Reset(book); err != nil {
			m.state = Failed
			m.currentByte = book.Size
			m.currentChunkStart = book.Size
			finalErr = fmt.Errorf("playback completed but progress reset failed: %w", err)
			eventType = "playback.failed"
		} else {
			m.state = Finished
			m.currentByte = book.Size
			m.currentChunkStart = book.Size
			m.durablePosition = 0
			eventType = "playback.finished"
		}
	case Failed:
		saveErr := m.progress.Save(book, result.position)
		finalErr = errors.Join(result.err, saveErr)
		m.state = Failed
		m.currentByte = result.position
		m.currentChunkStart = result.position
		if saveErr == nil {
			m.durablePosition = result.position
		}
		eventType = "playback.failed"
	default:
		position := m.durablePosition
		if session.resumeAt != nil {
			position = *session.resumeAt
		}
		saveErr := m.progress.Save(book, position)
		if saveErr == nil {
			m.durablePosition = position
		} else {
			position = m.durablePosition
		}
		finalErr = errors.Join(terminalEngineStopError(session.engineStopErr), saveErr)
		m.state = Stopped
		m.currentByte = position
		m.currentChunkStart = position
		eventType = "playback.stopped"
	}
	if err := session.progressLease.Close(); err != nil {
		finalErr = errors.Join(finalErr, err)
		m.state = Failed
		eventType = "playback.failed"
	}

	m.lastErr = finalErr
	m.active = nil
	m.spokenByte = 0
	session.finalErr = finalErr
	m.publishLocked(eventType)
	m.mu.Unlock()

	// Клієнт бачить лише error_code, тому повна причина має залишитися в журналі сервера.
	if finalErr != nil {
		log.Printf("playback %s: %v", book.ID, finalErr)
	}
}

func terminalEngineStopError(err error) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	return err
}

func (m *PlaybackManager) sessionIsActiveLocked(sessionID uint64) bool {
	return m.active != nil && m.active.id == sessionID
}

func (m *PlaybackManager) markDurablePosition(sessionID uint64, pos int64) {
	m.mu.Lock()
	if m.sessionIsActiveLocked(sessionID) {
		m.durablePosition = pos
	}
	m.mu.Unlock()
}

func (m *PlaybackManager) snapshotLocked() PlaybackSnapshot {
	percent := 0.0 // Поки книгу не вибрано, прогресу немає.
	if m.book.ID != "" {
		percent = progress.Percent(m.currentByte, m.book.Size)
	}
	return PlaybackSnapshot{
		State:           m.state,
		BookID:          m.book.ID,
		ProgressPercent: percent,
		CurrentByte:     m.currentByte,
		SpokenByte:      m.spokenByte,
		Voice:           m.voice,
		ChunkSize:       m.chunkSize,
		ErrorCode:       playbackErrorCode(m.lastErr),
	}
}

func playbackErrorCode(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, bookpkg.ErrModified) {
		return "book_modified"
	}
	if errors.Is(err, ErrStopping) {
		return "playback_stopping"
	}
	if code := tts.VoiceErrorCode(err); code != "" {
		return code
	}
	return "internal_error"
}

func (m *PlaybackManager) publishLocked(eventType string) PlaybackSnapshot {
	snapshot := m.snapshotLocked()
	m.events.PublishPlayback(eventType, snapshot)
	return snapshot
}
