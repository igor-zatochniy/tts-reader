package chunk

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

const (
	DefaultSize = 250
	MaxSize     = 10000
)

var ErrInvalidSize = errors.New("invalid chunk_size")

type Chunk struct {
	Text      string
	StartByte int64
	EndByte   int64
	damaged   []int // Зміщення в Text, де U+FFFD замінює один пошкоджений байт книги.
}

// BookByte переводить зміщення в Text у позицію книги. У Text пошкоджений байт
// займає три байти, тому просте додавання до StartByte вело б на інше слово.
func (c Chunk) BookByte(offset int) int64 {
	pos := c.StartByte + int64(offset)
	for _, at := range c.damaged {
		if at >= offset {
			break
		}
		pos -= int64(utf8.RuneLen(utf8.RuneError) - 1)
	}
	return pos
}

type ChunkReader interface {
	Next() (Chunk, error)
}

type chunkRune struct {
	value     rune
	size      int
	startByte int64
}

type StreamingReader struct {
	reader   *bufio.Reader
	limit    int
	nextByte int64
	buffer   []chunkRune
	pending  []chunkRune
	pendingI int
	eof      bool
}

func NewStreamingReader(reader io.Reader, startByte int64, limit int) (*StreamingReader, error) {
	if err := ValidateSize(limit); err != nil {
		return nil, err
	}
	return &StreamingReader{
		reader:   bufio.NewReader(reader),
		limit:    limit,
		nextByte: startByte,
		buffer:   make([]chunkRune, 0, limit),
	}, nil
}

func ValidateSize(size int) error {
	if size < 1 || size > MaxSize {
		return fmt.Errorf("%w: chunk_size must be between 1 and %d", ErrInvalidSize, MaxSize)
	}
	return nil
}

func (r *StreamingReader) Next() (Chunk, error) {
	items := r.buffer[:0]
	for len(items) < r.limit {
		if r.pendingI < len(r.pending) {
			items = append(items, r.pending[r.pendingI])
			r.pendingI++
			if r.pendingI == len(r.pending) {
				r.pending = r.pending[:0]
				r.pendingI = 0
			}
			continue
		}
		if r.eof {
			break
		}

		item, err := readChunkRune(r.reader, r.nextByte)
		if err != nil {
			if err == io.EOF {
				r.eof = true
				break
			}
			return Chunk{}, err
		}
		r.nextByte += int64(item.size)
		items = append(items, item)
	}

	if len(items) == 0 {
		return Chunk{}, io.EOF
	}

	next := r.peek() // Може виявити кінець книги й оновити eof.
	cut := len(items)
	if !r.eof {
		cut = passage{items: items, next: next}.cut()
	}
	if cut < len(items) {
		r.pending = append(r.pending[:0], items[cut:]...)
		r.pendingI = 0
		items = items[:cut]
	}

	text, damaged := chunkRunesToString(items)
	chunk := Chunk{
		Text:      text,
		StartByte: items[0].startByte,
		EndByte:   items[len(items)-1].startByte + int64(items[len(items)-1].size),
		damaged:   damaged,
	}
	r.buffer = items[:0]
	return chunk, nil
}

// readChunkRune замінює пошкоджений байт на U+FFFD, але рахує його як один байт книги.
// Так один дефект не блокує решту тексту, а byte-позиції відповідають файлу.
func readChunkRune(reader *bufio.Reader, startByte int64) (chunkRune, error) {
	value, size, err := reader.ReadRune()
	if err != nil {
		return chunkRune{}, err
	}
	return chunkRune{value: value, size: size, startByte: startByte}, nil
}

// peek читає кілька наступних символів, не просуваючи позицію книги. Буфер pending
// завжди коротший за фрагмент, тож на цей момент він уже вичерпаний.
func (r *StreamingReader) peek() []rune {
	if r.eof {
		return nil
	}
	data, err := r.reader.Peek(lookahead * utf8.UTFMax)
	if errors.Is(err, io.EOF) && len(data) == 0 {
		r.eof = true
	}
	return []rune(string(data))
}

func chunkRunesToString(items []chunkRune) (string, []int) {
	var builder strings.Builder
	var damaged []int
	totalSize := 0
	for _, item := range items {
		totalSize += item.size
	}
	builder.Grow(totalSize)
	for _, item := range items {
		if item.value == utf8.RuneError && item.size == 1 {
			damaged = append(damaged, builder.Len())
		}
		builder.WriteRune(item.value)
	}
	return builder.String(), damaged
}

func FindPhraseOffset(path string, phrase string) (int64, bool, error) {
	if phrase == "" {
		return 0, true, nil
	}
	if !utf8.ValidString(phrase) {
		return 0, false, fmt.Errorf("стартова фраза має некоректний UTF-8")
	}

	file, err := os.Open(path)
	if err != nil {
		return 0, false, err
	}
	defer file.Close()

	want := []rune(phrase)
	window := make([]rune, 0, len(want))
	starts := make([]int64, 0, len(want))
	reader := bufio.NewReader(file)
	pos := int64(0)

	for {
		item, err := readChunkRune(reader, pos)
		if err != nil {
			if err == io.EOF {
				return 0, false, nil
			}
			return 0, false, err
		}
		pos += int64(item.size)

		window = append(window, item.value)
		starts = append(starts, item.startByte)
		if len(window) > len(want) {
			window = window[1:]
			starts = starts[1:]
		}
		if len(window) == len(want) && equalRunes(window, want) {
			return starts[0], true, nil
		}
	}
}

func equalRunes(left []rune, right []rune) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

// IsFileUTF8Boundary повертає false лише для позиції всередині коректного UTF-8 символу.
// Після пошкодженого байта позиція є межею, навіть якщо наступний байт схожий на продовження символу.
func IsFileUTF8Boundary(path string, pos int64, size int64) (bool, error) {
	if pos < 0 || pos > size {
		return false, nil
	}
	if pos == 0 || pos == size {
		return true, nil
	}

	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()

	// Символ, що накриває pos, починається не далі ніж за UTFMax-1 байтів перед нею.
	const around = utf8.UTFMax - 1
	before := int(min(pos, around))
	var buf [2 * around]byte
	n, err := file.ReadAt(buf[:before+around], pos-int64(before))
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	if n <= before {
		return false, io.ErrUnexpectedEOF
	}
	for i := 0; i < before; i++ {
		if _, size := utf8.DecodeRune(buf[i:n]); i+size > before {
			return false, nil
		}
	}
	return true, nil
}

func PreviewTextFromFile(path string, start int64, limit int) (string, error) {
	if limit <= 0 {
		return "", nil
	}

	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()

	if _, err := file.Seek(start, io.SeekStart); err != nil {
		return "", err
	}

	reader := bufio.NewReader(file)
	pos := start
	var builder strings.Builder
	for i := 0; i < limit; i++ {
		item, err := readChunkRune(reader, pos)
		if err != nil {
			if err == io.EOF {
				break
			}
			return "", err
		}
		pos += int64(item.size)
		builder.Grow(item.size)
		builder.WriteRune(item.value)
	}
	return strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(builder.String()), nil
}
