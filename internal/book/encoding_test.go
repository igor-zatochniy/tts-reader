package book

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

const encodingSample = "Її дім стояв на краю села. Щовечора він читав дітям казки, і рада рідня слухала їх до півночі. "

// encodeCyrillic кодує лише українські літери тестового тексту однобайтовою таблицею.
func encodeCyrillic(t *testing.T, text string, upper, lower string, extra map[rune]byte) []byte {
	t.Helper()
	var out []byte
	for _, r := range text {
		switch {
		case r < utf8.RuneSelf:
			out = append(out, byte(r))
		case extra[r] != 0:
			out = append(out, extra[r])
		case r >= 'А' && r <= 'Я':
			out = append(out, upper[r-'А'])
		case r >= 'а' && r <= 'я':
			out = append(out, lower[r-'а'])
		default:
			t.Fatalf("немає коду для %q", r)
		}
	}
	return out
}

func byteRange(from, count int) string {
	out := make([]byte, count)
	for i := range out {
		out[i] = byte(from + i)
	}
	return string(out)
}

func TestInspectFileChecksEncoding(t *testing.T) {
	text := strings.Repeat(encodingSample, 50)
	cp1251 := encodeCyrillic(t, text, byteRange(0xc0, 32), byteRange(0xe0, 32),
		map[rune]byte{'І': 0xb2, 'і': 0xb3, 'Ї': 0xaf, 'ї': 0xbf, 'Є': 0xaa, 'є': 0xba})
	cp866 := encodeCyrillic(t, text, byteRange(0x80, 32), byteRange(0xa0, 16)+byteRange(0xe0, 16),
		map[rune]byte{'І': 'I', 'і': 'i', 'Ї': 0xf4, 'ї': 0xf5, 'Є': 0xf2, 'є': 0xf3})
	koi8 := bytes.Repeat([]byte{0xf0, 0xd2, 0xc9, 0xd7, 0xc5, 0xd4, ' '}, 100)

	for _, tc := range []struct {
		name string
		data []byte
		ok   bool
	}{
		{"empty", nil, true},
		{"ascii", []byte("Plain English text."), true},
		{"utf8", []byte(text), true},
		{"utf8_bom", []byte("\ufeff" + text), true},
		{"utf8_replacement_runes", []byte(strings.Repeat("\ufffd", 100)), true},
		{"utf8_damaged_byte", []byte(encodingSample + "\xff" + encodingSample), true},
		{"utf8_truncated_end", []byte(encodingSample + "\xd0"), true},
		{"ascii_damaged_byte", []byte(strings.Repeat("Plain English text. ", 100) + "\xff"), true},
		{"windows1251", cp1251, false},
		{"cp866", cp866, false},
		{"koi8", koi8, false},
		{"windows1252_quotes", bytes.Repeat([]byte("It\x92s only one line of a longer English book. "), 100), false},
		{"utf16le", []byte("\xff\xfeH\x00e\x00l\x00l\x00o\x00" + strings.Repeat(" \x00a\x00", 5000)), false},
		{"utf16be", []byte("\xfe\xff" + strings.Repeat("\x00 \x00a", 5000)), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "book.txt")
			if err := os.WriteFile(path, tc.data, 0600); err != nil {
				t.Fatal(err)
			}
			_, err := InspectFile(path)
			if tc.ok && err != nil || !tc.ok && !errors.Is(err, ErrNotUTF8) {
				t.Fatalf("ok=%v, err=%v", tc.ok, err)
			}
		})
	}
}

// Результат не залежить від того, на які частини файл поділено під час читання.
func TestEncodingStatsHandleSplitReads(t *testing.T) {
	data := []byte("Аудіо 😀\xff €\xe2\x82 x\xf0\x9f\x98 кінець\xf0\x9f")
	var want encodingStats
	want.add(data)
	for size := 1; size < len(data); size++ {
		var got encodingStats
		for rest := data; len(rest) > 0; {
			n := min(size, len(rest))
			got.add(rest[:n])
			rest = rest[n:]
		}
		if got.total != want.total || got.invalid != want.invalid || got.multibyte != want.multibyte ||
			!bytes.Equal(got.tail, want.tail) || !bytes.Equal(got.prefix, want.prefix) {
			t.Fatalf("частини по %d байтів: %+v, очікував %+v", size, got, want)
		}
	}
	valid, invalid := 0, 0
	for _, r := range string(data) {
		if r == utf8.RuneError {
			invalid++
		} else if utf8.RuneLen(r) > 1 {
			valid++
		}
	}
	if int(want.multibyte) != valid || int(want.invalid)+len(want.tail) != invalid {
		t.Fatalf("підрахунок не збігається з декодером: %+v, valid=%d, invalid=%d", want, valid, invalid)
	}
}
