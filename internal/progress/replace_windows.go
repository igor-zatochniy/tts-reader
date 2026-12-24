//go:build windows

package progress

import (
	"errors"
	"syscall"
	"time"
	"unsafe"
)

const (
	movefileReplaceExisting = 0x1
	movefileWriteThrough    = 0x8
)

var procMoveFileExW = syscall.NewLazyDLL("kernel32.dll").NewProc("MoveFileExW")

func replaceProgressFile(tmpName string, targetName string) error {
	tmpPtr, err := syscall.UTF16PtrFromString(tmpName)
	if err != nil {
		return err
	}
	targetPtr, err := syscall.UTF16PtrFromString(targetName)
	if err != nil {
		return err
	}

	return retryReplace(func() error {
		return moveFileReplace(tmpPtr, targetPtr)
	}, isTransientReplaceError, time.Sleep)
}

func moveFileReplace(tmpPtr *uint16, targetPtr *uint16) error {
	result, _, callErr := procMoveFileExW.Call(
		uintptr(unsafe.Pointer(tmpPtr)),
		uintptr(unsafe.Pointer(targetPtr)),
		uintptr(movefileReplaceExisting|movefileWriteThrough),
	)
	if result != 0 {
		return nil
	}
	if callErr != syscall.Errno(0) {
		return callErr
	}
	return syscall.EINVAL
}

// isTransientReplaceError: MoveFileEx повертає access denied і тоді, коли target відкрито іншим процесом.
func isTransientReplaceError(err error) bool {
	return errors.Is(err, syscall.ERROR_ACCESS_DENIED) ||
		errors.Is(err, windowsErrorSharingViolation) ||
		errors.Is(err, windowsErrorLockViolation)
}
