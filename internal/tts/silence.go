package tts

import (
	"errors"
	"fmt"
	"math"
	"time"
	"unicode"
)

// ErrSilent означає, що голос завершив фрагмент, майже нічого не вимовивши.
var ErrSilent = errors.New("voice did not speak the text")

// ErrIncomplete means a provider stopped inside a passage. Unlike SAPI's
// silence heuristic it must never be treated as a completed passage.
var ErrIncomplete = fmt.Errorf("incomplete passage: %w", ErrSilent)

const (
	// MinJudgedLetters — коротші фрагменти (заголовок, «Так.») ні про що не свідчать.
	MinJudgedLetters = 20
	lettersPerSecond = 15 // Звичайний темп голосів Windows за Rate 0.
)

// Letters рахує літери: розділові знаки й цифри не показують, чи знає голос мову.
func Letters(text string) int {
	n := 0
	for _, r := range text {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}

// Silent розпізнає голос, який не знає мови тексту. SAPI не повідомляє про це:
// голос пропускає незнайомі літери й одразу завершує фрагмент. Чверть звичайного
// часу лишає запас для швидких голосів і пауз на розділових знаках.
func Silent(text string, rate int, spent time.Duration) bool {
	n := Letters(text)
	if n < MinJudgedLetters {
		return false
	}
	usual := float64(n) / lettersPerSecond / math.Pow(3, float64(rate)/10)
	return spent.Seconds() < usual/4
}
