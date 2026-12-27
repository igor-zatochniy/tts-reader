package chunk

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
)

func readAll(t *testing.T, text string, limit int) []Chunk {
	t.Helper()
	reader, err := NewStreamingReader(strings.NewReader(text), 0, limit)
	if err != nil {
		t.Fatal(err)
	}
	var chunks []Chunk
	for {
		chunk, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return chunks
		}
		if err != nil {
			t.Fatal(err)
		}
		chunks = append(chunks, chunk)
	}
}

// Ті самі приклади перевіряє ui/navigation.test.cjs.
func TestSentencesMatchTheReader(t *testing.T) {
	data, err := os.ReadFile("../../testdata/sentences.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Text      string
		Sentences []string
	}
	if err := json.Unmarshal(data, &cases); err != nil || len(cases) == 0 {
		t.Fatalf("немає прикладів: %v", err)
	}
	for _, tc := range cases {
		runes := []rune(tc.Text)
		p := passage{}
		for _, value := range runes {
			p.items = append(p.items, chunkRune{value: value})
		}
		var got []string
		start := 0
		for i := range runes {
			if i == len(runes)-1 || p.endsSentence(i) {
				if sentence := strings.TrimSpace(string(runes[start : i+1])); sentence != "" {
					got = append(got, sentence)
				}
				start = i + 1
			}
		}
		if !slices.Equal(got, tc.Sentences) {
			t.Errorf("%q:\n got %q\nwant %q", tc.Text, got, tc.Sentences)
		}
	}
}

func TestPassagesEndAtSentences(t *testing.T) {
	text := "Mr. Bennet was among the earliest of those who waited on Mr. Bingley. He had always intended to visit him. " +
		"“It is more than I engage for,” said Mrs. Bennet to her husband. Mr. Bennet made no answer."
	for _, chunk := range readAll(t, text, 120) {
		trimmed := strings.TrimSpace(chunk.Text)
		if !strings.HasSuffix(trimmed, ".") || strings.HasSuffix(trimmed, "Mr.") || strings.HasSuffix(trimmed, "Mrs.") {
			t.Errorf("фрагмент обірвано: %q", chunk.Text)
		}
	}
}

func TestLongSentenceBreaksAtPunctuation(t *testing.T) {
	text := "One long sentence without a full stop, which goes on and on; then it continues for quite a while longer and never really ends"
	chunks := readAll(t, text, 80)
	if got := strings.TrimSpace(chunks[0].Text); !strings.HasSuffix(got, "on;") {
		t.Fatalf("перший фрагмент: %q", got)
	}
}

func TestPassageAtTheEndOfTheBook(t *testing.T) {
	// Останній фрагмент рівно вміщується в ліміт: наступного символу немає, і це не обрив.
	text := "Ending words"
	if chunks := readAll(t, text, len(text)); len(chunks) != 1 || chunks[0].Text != text {
		t.Fatalf("отримано %#v", chunks)
	}
	// Символи, прочитані наперед, лишаються в наступному фрагменті.
	text = strings.Repeat("Слово за словом. ", 400) + "Кінець"
	var joined strings.Builder
	next := int64(0)
	for _, chunk := range readAll(t, text, 37) {
		if chunk.StartByte != next {
			t.Fatalf("пропуск на %d замість %d", chunk.StartByte, next)
		}
		next = chunk.EndByte
		joined.WriteString(chunk.Text)
	}
	if joined.String() != text || next != int64(len(text)) {
		t.Fatal("текст змінився")
	}
}
