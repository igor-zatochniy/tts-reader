package chunk

import (
	"strings"
	"unicode"
)

// Ті самі правила має ui/assets/navigation.js; testdata/sentences.json перевіряє обидві реалізації.
const (
	wrappedLine   = 45  // Коротший рядок без розділового знака — радше заголовок або вірш.
	longestLine   = 100 // Довший рядок — радше цілий абзац, а не перенесений текст.
	lookahead     = 24
	longestAbbrev = 6
)

var titleAbbreviations = wordSet("Mr Mrs Ms Mme Mlle Messrs Dr Prof Capt Col Gen Lt Maj Sgt Cpl Rev Hon St Mt Gov Sen")
var wordAbbreviations = wordSet("п пп ім им вул ул просп пл проф акад доц св гр тов м г див рис табл")

func wordSet(words string) map[string]bool {
	set := make(map[string]bool)
	for _, word := range strings.Fields(words) {
		set[word] = true
	}
	return set
}

// passage — вікно фрагмента разом із кількома наступними символами. За межами
// відомого тексту at повертає 0.
type passage struct {
	items []chunkRune
	next  []rune
}

func (p passage) at(i int) rune {
	if i < 0 {
		return 0
	}
	if i < len(p.items) {
		return p.items[i].value
	}
	if i -= len(p.items); i < len(p.next) {
		return p.next[i]
	}
	return 0
}

func isStop(value rune) bool {
	return value == '.' || value == '!' || value == '?' || value == '…'
}

func isCloser(value rune) bool { return strings.ContainsRune("\"”’»')]", value) }

func isWordRune(value rune) bool { return unicode.IsLetter(value) || unicode.IsNumber(value) }

// stopBefore повертає індекс розділового знака, що закінчує речення перед i включно,
// пропускаючи лапки й дужки, або -1.
func (p passage) stopBefore(i int) int {
	for isCloser(p.at(i)) {
		i--
	}
	if isStop(p.at(i)) {
		return i
	}
	return -1
}

// startsLower: після пропусків і тире діалогу йде мала літера, тобто речення триває.
func (p passage) startsLower(i int) bool {
	for unicode.IsSpace(p.at(i)) || strings.ContainsRune("—–-", p.at(i)) {
		i++
	}
	return unicode.IsLower(p.at(i))
}

// wordBefore повертає коротке слово перед крапкою stop та індекс його початку.
func (p passage) wordBefore(stop int) (string, int) {
	start := stop
	for isWordRune(p.at(start-1)) || p.at(start-1) == '№' {
		start--
		if stop-start > longestAbbrev {
			return "", start
		}
	}
	word := make([]rune, 0, longestAbbrev)
	for i := start; i < stop; i++ {
		word = append(word, p.at(i))
	}
	return string(word), start
}

func (p passage) titled(stop int) bool {
	text, _ := p.wordBefore(stop)
	return p.at(stop) == '.' && titleAbbreviations[text]
}

func (p passage) abbreviated(stop int) bool {
	if p.at(stop) != '.' {
		return false
	}
	text, start := p.wordBefore(stop)
	if titleAbbreviations[text] {
		return true
	}
	if wordAbbreviations[strings.ToLower(text)] {
		before := start - 1
		if unicode.IsSpace(p.at(before)) {
			before--
		}
		return !unicode.IsDigit(p.at(before)) // «100 м.» і «1990 г.» закінчують речення.
	}
	if text == "No" || text == "Nos" || text == "№" {
		i := stop + 1
		for unicode.IsSpace(p.at(i)) {
			i++
		}
		return unicode.IsDigit(p.at(i))
	}
	initial := []rune(text)
	return len(initial) == 1 && unicode.IsUpper(initial[0]) && initial[0] != 'I' && initial[0] != 'Я'
}

// endsSentence: чи закінчується речення або абзац одразу після символу i.
func (p passage) endsSentence(i int) bool {
	if p.at(i) == '\n' {
		return p.endsLine(i)
	}
	stop := p.stopBefore(i)
	if stop < 0 {
		return false
	}
	return unicode.IsSpace(p.at(i+1)) && !p.startsLower(i+1) && !p.abbreviated(stop)
}

func (p passage) endsLine(i int) bool {
	body := i - 1
	for unicode.IsSpace(p.at(body)) {
		if p.at(body) == '\n' {
			return true
		}
		body--
	}
	if body < 0 {
		return true
	}
	for next := i + 1; unicode.IsSpace(p.at(next)); next++ {
		if p.at(next) == '\n' {
			return true
		}
	}
	stop := p.stopBefore(body)
	if p.startsLower(i+1) || p.titled(stop) {
		return false
	}
	length := 0
	for body-length >= 0 && p.at(body-length) != '\n' {
		length++
	}
	if length < wrappedLine || length > longestLine {
		return true
	}
	return stop >= 0 && !p.abbreviated(stop)
}

// cut вибирає довжину фрагмента: кінець речення, далі межа частини речення, далі слово.
func (p passage) cut() int {
	size := len(p.items)
	if size <= 1 {
		return size
	}
	half := size / 2
	last := func(from, to int, match func(int) bool) int {
		for i := to - 1; i >= from; i-- {
			if match(i) {
				return i + 1
			}
		}
		return 0
	}
	space := func(i int) bool { return unicode.IsSpace(p.at(i)) }
	clause := func(marks string) func(int) bool {
		return func(i int) bool {
			return strings.ContainsRune(marks, p.at(i)) && (space(i+1) || isCloser(p.at(i+1)))
		}
	}
	for _, n := range []int{
		last(half, size, p.endsSentence),
		// Коротке, але ціле речення краще за обірване наступне.
		last(max(1, size/5), half, p.endsSentence),
		last(half, size, clause(";:—–")),
		last(half, size, clause(",")),
		last(half, size, space),
	} {
		if n > 0 {
			return n
		}
	}
	return size
}
