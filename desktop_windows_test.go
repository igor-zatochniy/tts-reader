//go:build windows && desktop

package main

import (
	"runtime"
	"testing"
	"unsafe"

	webview "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
)

type testWindow struct {
	webview.WebView
	hwnd uintptr
}

func (w testWindow) Window() unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&w.hwnd)) }
func (w testWindow) Dispatch(f func())      { f() }

func TestDesktopFullscreenRestoresWindow(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	user := windows.NewLazySystemDLL("user32.dll")
	class, _ := windows.UTF16PtrFromString("STATIC")
	hwnd, _, err := user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), 0, 0xcf0000, 30, 25, 420, 510, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal(err)
	}
	defer user.NewProc("DestroyWindow").Call(hwnd)
	bounds := func() windows.Rect {
		var r windows.Rect
		ok, _, err := user.NewProc("GetWindowRect").Call(hwnd, uintptr(unsafe.Pointer(&r)))
		if ok == 0 {
			t.Fatal(err)
		}
		return r
	}
	style := func() uintptr {
		s, _, _ := user.NewProc("GetWindowLongPtrW").Call(hwnd, ^uintptr(15))
		return s
	}
	start, initial := bounds(), style()
	toggle := desktopFullscreen(testWindow{hwnd: hwnd})
	toggle(true)
	toggle(true)
	if bounds() == start || style()&0xcf0000 != 0 {
		t.Fatalf("fullscreen: %+v, style=%x", bounds(), style())
	}
	t.Logf("before=%+v fullscreen=%+v", start, bounds())
	toggle(false)
	if bounds() != start || style() != initial {
		t.Fatalf("restore: %+v, style=%x", bounds(), style())
	}
}
