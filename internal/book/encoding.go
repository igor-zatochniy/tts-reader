package book

import "unicode/utf8"

// encodingStats рахує пошкоджені байти під час обчислення fingerprint, без другого читання файла.
type encodingStats struct {
	total     int64
	invalid   int64
	multibyte int64
	prefix    []byte
	tail      []byte
}

func (s *encodingStats) add(data []byte) {
	s.total += int64(len(data))
	if missing := 2 - len(s.prefix); missing > 0 {
		s.prefix = append(s.prefix, data[:min(missing, len(data))]...)
	}

	// Символ може бути розділений між двома читаннями.
	for len(s.tail) > 0 && len(data) > 0 {
		s.tail = append(s.tail, data[0])
		data = data[1:]
		for len(s.tail) > 0 && utf8.FullRune(s.tail) {
			s.tail = s.tail[s.count(s.tail):]
		}
	}
	for len(data) > 0 {
		if data[0] < utf8.RuneSelf {
			data = data[1:]
			continue
		}
		if !utf8.FullRune(data) {
			s.tail = append([]byte(nil), data...)
			return
		}
		data = data[s.count(data):]
	}
}

func (s *encodingStats) count(data []byte) int {
	value, size := utf8.DecodeRune(data)
	if value == utf8.RuneError && size == 1 {
		s.invalid++
	} else if size > 1 {
		s.multibyte++
	}
	return size
}

// looksLikeUTF8 відрізняє UTF-8 з кількома пошкодженими байтами від тексту в іншому кодуванні.
// У Windows-1251 та подібних кодуваннях некоректних байтів завжди більше, ніж випадково коректних
// багатобайтових символів; поодинокий дефект (до 0,1% файла) не блокує навіть суто ASCII-книгу.
func (s *encodingStats) looksLikeUTF8() bool {
	if len(s.prefix) == 2 {
		first, second := s.prefix[0], s.prefix[1]
		if first == 0xff && second == 0xfe || first == 0xfe && second == 0xff {
			return false // BOM UTF-16
		}
	}
	invalid := s.invalid + int64(len(s.tail))
	return invalid <= s.multibyte || invalid*1000 <= s.total
}
