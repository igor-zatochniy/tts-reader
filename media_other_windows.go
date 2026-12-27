//go:build windows && desktop && !amd64

package main

import (
	"github.com/igor-zatochniy/tts-reader/internal/playback"
	webview "github.com/jchv/go-webview2"
)

func desktopMedia(webview.WebView, *playback.PlaybackManager) func() { return func() {} }
