//go:build windows && desktop && amd64

package main

import (
	"syscall"
	"unsafe"

	"github.com/igor-zatochniy/tts-reader/internal/playback"
	webview "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
)

// The desktop build is a Win32 window, not a UWP view. Attach SMTC to
// its HWND in the WebView's STA (ISystemMediaTransportControlsInterop).
// The CLI and browser don't need WinRT.
var combase = windows.NewLazySystemDLL("combase.dll")

type mediaObject struct{ methods *[36]uintptr }

// Method numbers below follow windows.media.idl (six IInspectable slots).
//
//go:uintptrescapes
func (o *mediaObject) call(method int, args ...uintptr) bool {
	r, _, _ := syscall.SyscallN(o.methods[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return int32(r) >= 0
}

func mediaString(s string) uintptr {
	text, _ := windows.UTF16FromString(s)
	var h uintptr
	combase.NewProc("WindowsCreateString").Call(uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)-1), uintptr(unsafe.Pointer(&h)))
	return h
}

func openMediaControls(hwnd uintptr) *mediaObject {
	class := mediaString("Windows.Media.SystemMediaTransportControls")
	if class == 0 {
		return nil
	}
	defer combase.NewProc("WindowsDeleteString").Call(class)
	interop, _ := windows.GUIDFromString("{ddb0472d-c911-4a1f-86d9-dc3d71a95f5a}")
	iid, _ := windows.GUIDFromString("{99fa3ff4-1742-42a6-902e-087d41f965ec}")
	var factory, controls *mediaObject
	hr, _, _ := combase.NewProc("RoGetActivationFactory").Call(class, uintptr(unsafe.Pointer(&interop)), uintptr(unsafe.Pointer(&factory)))
	if int32(hr) < 0 || factory == nil {
		return nil
	}
	defer factory.call(2)
	if !factory.call(6, hwnd, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&controls))) {
		return nil
	}
	return controls
}

// Keep book titles and excerpts off the Windows lock screen.
func (o *mediaObject) label() {
	var display, music *mediaObject
	if !o.call(8, uintptr(unsafe.Pointer(&display))) || display == nil {
		return
	}
	defer display.call(2)
	if !display.call(7, 1) || !display.call(12, uintptr(unsafe.Pointer(&music))) || music == nil {
		return
	}
	defer music.call(2)
	name := mediaString("Folio")
	defer combase.NewProc("WindowsDeleteString").Call(name)
	music.call(7, name)
	display.call(17) // Update
}

// The stateless delegate and vtable have process lifetime. Never block
// Windows on the UI thread or invoke WebView directly from a COM callback.
var mediaButtons = make(chan uint32, 16)
var (
	unknownIID, _ = windows.GUIDFromString("{00000000-0000-0000-c000-000000000046}")
	agileIID, _   = windows.GUIDFromString("{94ea2b94-e9cc-49e0-c0ff-ee64ca8f5b90}")
	buttonIID, _  = windows.GUIDFromString("{0557e996-7b23-5bae-aa81-ea0d671143a4}")
)
var buttonMethods = [4]uintptr{
	windows.NewCallback(func(this uintptr, iid *windows.GUID, out *uintptr) uintptr {
		*out = 0
		if *iid != unknownIID && *iid != agileIID && *iid != buttonIID {
			return 0x80004002
		}
		*out = this
		return 0
	}),
	windows.NewCallback(func(uintptr) uintptr { return 2 }),
	windows.NewCallback(func(uintptr) uintptr { return 1 }),
	windows.NewCallback(func(_ uintptr, _ uintptr, args *mediaObject) uintptr {
		var button uint32
		if args != nil && args.call(6, uintptr(unsafe.Pointer(&button))) {
			select {
			case mediaButtons <- button:
			default:
			}
		}
		return 0
	}),
}
var buttonDelegate = &buttonMethods

func desktopMedia(window webview.WebView, manager *playback.PlaybackManager) func() {
	noop := func() {}
	hr, _, _ := combase.NewProc("RoInitialize").Call(0)
	if int32(hr) < 0 {
		return noop
	}
	exit := func() { combase.NewProc("RoUninitialize").Call() }
	controls := openMediaControls(uintptr(window.Window()))
	if controls == nil {
		return exit
	}
	var token int64
	if !controls.call(32, uintptr(unsafe.Pointer(&buttonDelegate)), uintptr(unsafe.Pointer(&token))) {
		controls.call(2)
		return exit
	}
	controls.call(11, 0)
	for _, method := range []int{13, 15, 17, 25, 27} { // Play, Stop, Pause, Previous, Next
		controls.call(method, 1)
	}
	controls.label()
	events, unsubscribe := manager.SubscribeEvents()
	done := make(chan struct{})
	go func() {
		actions := map[uint32]string{0: "play", 1: "pause", 2: "stop", 6: "nexttrack", 7: "previoustrack"}
		var last string
		for {
			select {
			case <-done:
				return
			case button := <-mediaButtons:
				if action, ok := actions[button]; ok {
					// Only fixed commands from the table above reach the document.
					window.Dispatch(func() { window.Eval("window.mediaAction?.('" + action + "')") })
				}
			case e, ok := <-events:
				if !ok {
					return
				}
				state := e.Playback.State
				if state == last || state == playback.Stopping {
					continue
				}
				last = state
				window.Dispatch(func() {
					switch state {
					case playback.Playing:
						controls.call(7, 3)
						controls.call(11, 1)
					case playback.Paused:
						controls.call(7, 4)
						controls.call(11, 1)
					default:
						controls.call(7, 2)
						controls.call(11, 0)
					}
				})
			}
		}
	}()
	return func() {
		close(done)
		unsubscribe()
		controls.call(33, uintptr(token))
		controls.call(11, 0)
		controls.call(2)
		exit()
	}
}
