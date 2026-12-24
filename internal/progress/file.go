package progress

import (
	"os"
	"path/filepath"
	"time"
)

// Антивірус або індексатор Windows може на мить утримувати файл; разом паузи тривають до 0,63 с.
var replaceRetryDelays = []time.Duration{
	10 * time.Millisecond,
	20 * time.Millisecond,
	40 * time.Millisecond,
	80 * time.Millisecond,
	160 * time.Millisecond,
	320 * time.Millisecond,
}

func WriteFileReplace(path string, data []byte, perm os.FileMode) error {
	return WriteFileReplaceWith(path, data, perm, replaceProgressFile)
}

func WriteFileReplaceWith(path string, data []byte, perm os.FileMode, replace func(string, string) error) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	base := filepath.Base(path)
	tmp, err := os.CreateTemp(dir, "."+base+".tmp-*")
	if err != nil {
		return err
	}

	tmpName := tmp.Name()
	keepTemp := true
	defer func() {
		if keepTemp {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	if err := replace(tmpName, path); err != nil {
		return err
	}

	keepTemp = false
	return nil
}

// retryReplace повторює заміну лише після тимчасових помилок і повертає останню з них.
func retryReplace(replace func() error, isTransient func(error) bool, sleep func(time.Duration)) error {
	err := replace()
	for _, delay := range replaceRetryDelays {
		if err == nil || !isTransient(err) {
			return err
		}
		sleep(delay)
		err = replace()
	}
	return err
}

func Percent(pos int64, total int64) float64 {
	if total == 0 {
		return 100
	}
	return (float64(pos) / float64(total)) * 100
}
