//go:build windows && desktop

package main

import (
	"runtime"
	"testing"
	"time"
	"unsafe"

	webview "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
)

type testWindow struct {
	webview.WebView
	hwnd uintptr
}

func (w testWindow) Window() unsafe.Pointer         { return *(*unsafe.Pointer)(unsafe.Pointer(&w.hwnd)) }
func (w testWindow) Dispatch(f func())              { f() }
func (w testWindow) SetSize(int, int, webview.Hint) {}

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
	mini := desktopMini(testWindow{hwnd: hwnd})
	topmost := func() bool {
		ex, _, _ := user.NewProc("GetWindowLongPtrW").Call(hwnd, ^uintptr(19))
		return ex&8 != 0
	}
	mini(true, true)
	if !topmost() || bounds() == start {
		t.Fatalf("mini player: %+v, topmost=%t", bounds(), topmost())
	}
	mini(true, false)
	if topmost() {
		t.Fatal("mini player remained pinned")
	}
	mini(false, false)
	if bounds() != start || topmost() {
		t.Fatalf("mini restore: %+v", bounds())
	}
}

// Після F5 панель просить звичайне вікно, хоча воно могло ним і бути.
func TestReloadLeavesAnOrdinaryWindowAlone(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	user := windows.NewLazySystemDLL("user32.dll")
	class, _ := windows.UTF16PtrFromString("STATIC")
	hwnd, _, err := user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), 0, 0xcf0000, 30, 25, 420, 510, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal(err)
	}
	defer user.NewProc("DestroyWindow").Call(hwnd)
	state := func() (r windows.Rect, style uintptr) {
		user.NewProc("GetWindowRect").Call(hwnd, uintptr(unsafe.Pointer(&r)))
		style, _, _ = user.NewProc("GetWindowLongPtrW").Call(hwnd, ^uintptr(15))
		return r, style
	}
	bounds, style := state()
	desktopFullscreen(testWindow{hwnd: hwnd})(false)
	desktopMini(testWindow{hwnd: hwnd})(false, false)
	if r, s := state(); r != bounds || s != style {
		t.Fatalf("window changed: %+v, style=%x", r, s)
	}
}

func TestSecondFolioShowsTheFirst(t *testing.T) {
	const name = `Local\Folio.Test`
	release, running := claimDesktop(name, func() bool { t.Fatal("no other window yet"); return false }, 0)
	if running {
		t.Fatal("the first window was refused")
	}
	shown := 0
	if _, running := claimDesktop(name, func() bool { shown++; return true }, time.Minute); !running || shown != 1 {
		t.Fatalf("second window: running=%t, shown=%d", running, shown)
	}
	// A process without a window must not block the start forever.
	if _, running := claimDesktop(name, func() bool { return false }, 0); running {
		t.Fatal("a hung process blocked the start")
	}
	// The first window closes while the second one is waiting.
	calls := 0
	last, running := claimDesktop(name, func() bool {
		if calls++; calls == 2 {
			release()
		}
		return false
	}, time.Minute)
	if running || calls != 2 {
		t.Fatalf("after closing: running=%t, calls=%d", running, calls)
	}
	last()
}
