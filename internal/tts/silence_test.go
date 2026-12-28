package tts

import (
	"strings"
	"testing"
	"time"
)

func TestSilentVoiceIsRecognized(t *testing.T) {
	passage := strings.Repeat("Реве та стогне Дніпр широкий. ", 8) // 192 літери
	for _, tc := range []struct {
		name  string
		text  string
		rate  int
		spent time.Duration
		want  bool
	}{
		{"skipped at once", passage, 0, 30 * time.Millisecond, true},
		{"only pauses at full stops", passage, 0, 2 * time.Second, true},
		{"normal speech", passage, 0, 13 * time.Second, false},
		{"fast voice", passage, 0, 7 * time.Second, false},
		{"fast speech", passage, 4, 7 * time.Second, false},
		{"fastest speech", passage, 10, 3 * time.Second, false},
		{"slow speech skipped", passage, -4, 3 * time.Second, true},
		{"short heading", "Розділ 1", 0, 0, false},
		{"numbers", "1914 1918 1939 1945 2024 2025", 0, 0, false},
		{"empty", "", 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Silent(tc.text, tc.rate, tc.spent); got != tc.want {
				t.Fatalf("Silent = %t for %d letters in %v", got, Letters(tc.text), tc.spent)
			}
		})
	}
}
