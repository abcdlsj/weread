//go:build darwin

package main

import (
	"os"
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
