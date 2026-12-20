//go:build darwin

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"
)

var mainThreadTasks = make(chan func())

func init() {
	goruntime.LockOSThread()
}

func TestMain(m *testing.M) {
	done := make(chan int, 1)
	go func() {
		done <- m.Run()
	}()
	for {
		select {
		case fn := <-mainThreadTasks:
			fn()
		case code := <-done:
			os.Exit(code)
		}
	}
}

func runOnMainThread(fn func()) {
	done := make(chan struct{})
	mainThreadTasks <- func() {
		defer close(done)
		fn()
	}
	<-done
}

func TestUnlockHighRefreshRateToggle(t *testing.T) {
	if unlockWebViewHighRefresh(nil) {
		t.Fatal("expected nil window to return false")
	}
	var before, after int
	var ok bool
	runOnMainThread(func() {
		before, after, ok = probeHighRefreshRateToggle()
	})
	if before == -1 {
		t.Skip("WebKit PreferPageRenderingUpdatesNear60FPSEnabled feature not exposed on this macOS version")
	}
	if before != 1 {
		t.Fatalf("expected 60fps cap enabled by default, got %d", before)
	}
	if !ok {
		t.Fatal("expected 60fps cap disable helper to succeed")
	}
	if after != 0 {
		t.Fatalf("expected 60fps cap disabled after toggle, got %d", after)
	}
}

func TestActivateNativeWindowSafetyAndSelectors(t *testing.T) {
	if activateNativeWindow(nil) {
		t.Fatal("expected nil window handle to return false")
	}
	if activateNativeWindowIfVisible(nil) {
		t.Fatal("expected nil window handle to return false")
	}
	var appOK, winOK bool
	runOnMainThread(func() {
		appOK, winOK = probeActivationSelectors()
	})
	if !appOK {
		t.Fatal("expected NSApplication to respond to activateIgnoringOtherApps:")
	}
	if !winOK {
		t.Fatal("expected NSWindow to respond to makeKeyAndOrderFront:")
	}
}

func TestReaderURLAndPrefsSanitize(t *testing.T) {
	if !isReaderURL("https://weread.qq.com/web/reader/abc123") {
		t.Fatal("expected valid WeRead reader URL to pass")
	}
	if isReaderURL("https://weread.qq.com/web/shelf") || isReaderURL("http://weread.qq.com/web/reader/abc") {
		t.Fatal("expected non-reader or insecure URL to fail")
	}
	p := Prefs{Theme: "invalid", ScrollSpeed: 999, StealthAlpha: -5}
	p.sanitize()
	if p.Theme != "auto" || p.ScrollSpeed != 400 || p.StealthAlpha != 0 {
		t.Fatalf("unexpected sanitized prefs: %+v", p)
	}
}

func TestOffscreenRecoveryAndAlphaHeal(t *testing.T) {
	var res offscreenRecoveryProbeResult
	runOnMainThread(func() {
		res = probeOffscreenRecovery()
	})
	if !res.healed {
		t.Fatal("expected offscreen window to be healed")
	}
	if !res.onScreenAfter {
		t.Fatal("expected healed window to intersect a visible screen")
	}
	if res.alphaAfter < 0.99 {
		t.Fatalf("expected alphaValue restored to 1.0, got %v", res.alphaAfter)
	}
}

func TestWantDarkModeAndActivationCancel(t *testing.T) {
	cases := []struct {
		p       Prefs
		sysDark bool
		want    bool
	}{
		{Prefs{Theme: "auto"}, false, false},
		{Prefs{Theme: "auto"}, true, true},
		{Prefs{Theme: "light"}, true, false},
		{Prefs{Theme: "dark"}, false, true},
		{Prefs{Theme: "light", Stealth: true}, false, true},
	}
	for _, tc := range cases {
		if got := wantDarkMode(tc.p, tc.sysDark); got != tc.want {
			t.Fatalf("wantDarkMode(%+v, %v) = %v, want %v", tc.p, tc.sysDark, got, tc.want)
		}
	}
	before := windowActivateGen.Load()
	cancelWindowActivation()
	if after := windowActivateGen.Load(); after != before+1 {
		t.Fatalf("expected activation gen to increment from %d to %d, got %d", before, before+1, after)
	}
	if healBlankWebView(nil) {
		t.Fatal("expected nil window handle to return false")
	}
}

func TestAtomicSaveConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	want := defaultConfig()
	want.Prefs.Theme = "dark"
	want.LastURL = "https://weread.qq.com/web/reader/abc"
	if err := saveConfigTo(path, want); err != nil {
		t.Fatalf("saveConfigTo failed: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read saved config: %v", err)
	}
	var got Config
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal saved config: %v", err)
	}
	if got.Prefs.Theme != "dark" || got.LastURL != want.LastURL {
		t.Fatalf("unexpected round-trip config: %+v", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "config.json" {
		t.Fatalf("expected only config.json in dir, got %d entries", len(entries))
	}
}
