//go:build windows && desktop

package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"github.com/igor-zatochniy/tts-reader/internal/book"
	"github.com/igor-zatochniy/tts-reader/internal/playback"
	webview "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

func init() { desktopLauncher = runDesktop }

func showProblem(message string) int {
	title, _ := windows.UTF16PtrFromString("Folio")
	text, _ := windows.UTF16PtrFromString(message)
	_, _ = windows.MessageBox(0, text, title, windows.MB_ICONERROR)
	return 1
}

func runDesktop() int {
	// Не шукаємо завантажувач WebView2 поруч із завантаженим exe або в поточному каталозі.
	if err := windows.SetDefaultDllDirectories(windows.LOAD_LIBRARY_SEARCH_SYSTEM32); err != nil {
		return showProblem("Windows could not initialize Folio.")
	}
	if v, err := webviewloader.GetInstalledVersion(); err != nil || v == "" {
		return showProblem("Install Microsoft Edge WebView2 Runtime, then reopen Folio.")
	}
	root, err := os.UserCacheDir()
	if err != nil {
		return showProblem("Windows could not open your local library.")
	}
	token, err := generateAPIToken()
	if err != nil {
		return showProblem("Could not create a local session.")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return showProblem("Could not start the local reader.")
	}
	defer listener.Close()
	engines := newPlaybackEngines(newSpeaker, listVoices)
	api := NewLocalAPI(book.NewStore(), playback.NewManager(engines, defaultTTSTimeout, playback.NewEventBroker()), engines, token)
	addr := listener.Addr().String()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	routes := api.Routes()
	server := newLocalHTTPServer(addr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != addr || (!api.authorized(r) && (r.URL.Path == "/api/v1/books" || r.URL.Path == "/api/v1/playback")) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		routes.ServeHTTP(w, r)
	}), ctx)
	// Вікно не має JS-містка до ОС. Усі операції проходять через локальний HTTP API.
	metrics := windows.NewLazySystemDLL("user32.dll").NewProc("GetSystemMetrics")
	width, _, _ := metrics.Call(0)
	height, _, _ := metrics.Call(1)
	window := webview.NewWithOptions(webview.WebViewOptions{
		AutoFocus: true, DataPath: filepath.Join(root, "tts-reader", "webview"),
		WindowOptions: webview.WindowOptions{Title: "Folio  |  Audiobook TTS Reader", Width: min(1360, uint(width)*95/100), Height: min(936, uint(height)*90/100), Center: true, IconId: 1},
	})
	if window == nil {
		return showProblem("Could not open the reader window.")
	}
	defer window.Destroy()
	window.SetSize(360, 520, webview.HintMin)
	api.fullscreen = desktopFullscreen(window)
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	window.Navigate("http://" + addr + "/?token=" + token)
	window.Run()
	api.BeginShutdown()
	cancel()
	shutdown, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	httpErr := server.Shutdown(shutdown)
	if httpErr != nil {
		_ = server.Close()
	}
	playbackCtx, finish := context.WithTimeout(context.Background(), 10*time.Second)
	defer finish()
	_, playErr := api.playback.Stop(playbackCtx)
	if serveErr := <-done; !errors.Is(serveErr, http.ErrServerClosed) || httpErr != nil || playErr != nil {
		return showProblem("Folio could not close cleanly. Check your last saved position when you reopen the book.")
	}
	return 0
}

// Зберігаємо межі й стиль саме цього вікна, зокрема на додатковому моніторі.
func desktopFullscreen(window webview.WebView) func(bool) {
	user := windows.NewLazySystemDLL("user32.dll")
	hwnd := uintptr(window.Window())
	styleIndex := ^uintptr(15)
	var saved windows.Rect
	var style uintptr
	var full bool
	return func(enabled bool) {
		window.Dispatch(func() {
			if full == enabled {
				return
			}
			target := saved
			newStyle := style
			if enabled {
				var monitor struct {
					Size         uint32
					Bounds, Work windows.Rect
					Flags        uint32
				}
				monitor.Size = uint32(unsafe.Sizeof(monitor))
				screen, _, _ := user.NewProc("MonitorFromWindow").Call(hwnd, 2)
				ok, _, _ := user.NewProc("GetMonitorInfoW").Call(screen, uintptr(unsafe.Pointer(&monitor)))
				if ok == 0 {
					return
				}
				ok, _, _ = user.NewProc("GetWindowRect").Call(hwnd, uintptr(unsafe.Pointer(&saved)))
				if ok == 0 {
					return
				}
				style, _, _ = user.NewProc("GetWindowLongPtrW").Call(hwnd, styleIndex)
				if style == 0 {
					return
				}
				newStyle = style &^ 0x00cf0000 // WS_OVERLAPPEDWINDOW
				target = monitor.Bounds
			}
			user.NewProc("SetWindowLongPtrW").Call(hwnd, styleIndex, newStyle)
			user.NewProc("SetWindowPos").Call(hwnd, 0, uintptr(target.Left), uintptr(target.Top), uintptr(target.Right-target.Left), uintptr(target.Bottom-target.Top), 0x24)
			full = enabled
		})
	}
}
