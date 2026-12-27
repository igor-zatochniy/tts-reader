//go:build windows && desktop && amd64

package main

import (
	"os"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestWindowsMediaControls(t *testing.T) {
	if os.Getenv("RUN_WINDOWS_SAPI_SMOKE") != "1" {
		t.Skip("SMTC requires an interactive Windows desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := combase.NewProc("RoInitialize").Call(0)
	if int32(hr) < 0 {
		t.Fatalf("RoInitialize: %x", hr)
	}
	defer combase.NewProc("RoUninitialize").Call()
	user := windows.NewLazySystemDLL("user32.dll")
	class, _ := windows.UTF16PtrFromString("STATIC")
	hwnd, _, err := user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), 0, 0xcf0000, 10, 25, 420, 510, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal(err)
	}
	defer user.NewProc("DestroyWindow").Call(hwnd)
	c := openMediaControls(hwnd)
	if c == nil {
		t.Fatal("GetForWindow failed")
	}
	defer c.call(2)
	c.label()
	var token int64
	if !c.call(32, uintptr(unsafe.Pointer(&buttonDelegate)), uintptr(unsafe.Pointer(&token))) {
		t.Fatal("ButtonPressed registration failed")
	}
	defer c.call(33, uintptr(token))
	for _, n := range []int{13, 15, 17, 25, 27} {
		var value uint8
		if !c.call(n, 1) || !c.call(n-1, uintptr(unsafe.Pointer(&value))) || value != 1 {
			t.Fatalf("media button %d", n)
		}
	}
	if !c.call(7, 4) {
		t.Fatal("pause failed")
	}
	var status uint32
	if !c.call(6, uintptr(unsafe.Pointer(&status))) || status != 4 {
		t.Fatalf("pause: %v", status)
	}
}
