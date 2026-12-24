//go:build windows

package progress

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// openWithoutDeleteShare відтворює антивірус, який тримає файл без FILE_SHARE_DELETE.
func openWithoutDeleteShare(t *testing.T, path string) syscall.Handle {
	t.Helper()
	pathPtr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := syscall.CreateFile(pathPtr, syscall.GENERIC_READ, syscall.FILE_SHARE_READ,
		nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	return handle
}

func TestWriteFileReplaceWaitsForTemporaryLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "progress.json")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	handle := openWithoutDeleteShare(t, path)
	closed := make(chan error, 1)
	go func() {
		time.Sleep(100 * time.Millisecond)
		closed <- syscall.CloseHandle(handle)
	}()

	err := WriteFileReplace(path, []byte("new"), 0600)
	if closeErr := <-closed; closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatalf("тимчасове блокування зірвало збереження: %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "new" {
		t.Fatalf("progress не замінено: %q, %v", data, err)
	}
}

func TestWriteFileReplaceReportsPermanentLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "progress.json")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	handle := openWithoutDeleteShare(t, path)
	err := WriteFileReplace(path, []byte("new"), 0600)
	if closeErr := syscall.CloseHandle(handle); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err == nil {
		t.Fatal("постійне блокування не повернуло помилку")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "old" {
		t.Fatalf("старий progress пошкоджено: %q, %v", data, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("тимчасовий файл не видалено: %v, %v", entries, err)
	}
}
