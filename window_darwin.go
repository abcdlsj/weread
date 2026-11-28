//go:build darwin

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa -framework WebKit
#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#import <objc/message.h>
#import <objc/runtime.h>
#include <stdlib.h>

static WKWebView *findWebView(NSView *v) {
	if (!v) return nil;
	if ([v isKindOfClass:[WKWebView class]]) return (WKWebView *)v;
	for (NSView *sub in v.subviews) {
		WKWebView *w = findWebView(sub);
		if (w) return w;
	}
	return nil;
}

static WKWebView *findWindowWebView(NSWindow *w) {
	if (!w) return nil;
	SEL webViewSel = NSSelectorFromString(@"webView");
	if ([w respondsToSelector:webViewSel]) {
		id candidate = ((id (*)(id, SEL))objc_msgSend)(w, webViewSel);
		if ([candidate isKindOfClass:[WKWebView class]]) {
			return (WKWebView *)candidate;
		}
	}
	return findWebView(w.contentView);
}

// Disables WebKit's default 60fps cap on ProMotion displays while preserving
// native reader scrolling behavior. Missing SPI degrades cleanly to a no-op.
static int wereadDisable60FPSCapOnPreferences(WKPreferences *prefs) {
	if (!prefs) return 0;
	NSString *targetKey = @"PreferPageRenderingUpdatesNear60FPSEnabled";
	SEL keySel = NSSelectorFromString(@"key");
	struct {
		NSString *listSelName;
		NSString *setSelName;
	} variants[2] = {
		{ @"_features", @"_setEnabled:forFeature:" },
		{ @"_experimentalFeatures", @"_setEnabled:forExperimentalFeature:" },
	};
	Class prefsClass = [WKPreferences class];
	for (int i = 0; i < 2; i++) {
		SEL listSel = NSSelectorFromString(variants[i].listSelName);
		SEL setSel = NSSelectorFromString(variants[i].setSelName);
		if (![prefsClass respondsToSelector:listSel] || ![prefs respondsToSelector:setSel]) {
			continue;
		}
		NSArray *features = ((id (*)(id, SEL))objc_msgSend)(prefsClass, listSel);
		if (![features isKindOfClass:[NSArray class]]) {
			continue;
		}
		for (id feature in features) {
			if (![feature respondsToSelector:keySel]) {
				continue;
			}
			id key = ((id (*)(id, SEL))objc_msgSend)(feature, keySel);
			if ([key isKindOfClass:[NSString class]] && [(NSString *)key isEqualToString:targetKey]) {
				((void (*)(id, SEL, BOOL, id))objc_msgSend)(prefs, setSel, NO, feature);
				return 1;
			}
		}
	}
	return 0;
}

static int wereadUnlockHighRefresh(void *ptr) {
	if (!ptr || ![NSThread isMainThread]) return 0;
	@autoreleasepool {
		NSWindow *w = (__bridge NSWindow *)ptr;
		WKWebView *web = findWindowWebView(w);
		if (!web) return 0;
		return wereadDisable60FPSCapOnPreferences(web.configuration.preferences);
	}
}

static int wereadActivateWindow(void *ptr) {
	if (!ptr || ![NSThread isMainThread]) return 0;
	@autoreleasepool {
		NSWindow *w = (__bridge NSWindow *)ptr;
		[NSApp activateIgnoringOtherApps:YES];
		[w makeKeyAndOrderFront:nil];
		return 1;
	}
}

static int wereadActivateWindowIfVisible(void *ptr) {
	if (!ptr || ![NSThread isMainThread]) return 0;
	@autoreleasepool {
		NSWindow *w = (__bridge NSWindow *)ptr;
		if (![w isVisible]) return 0;
		[NSApp activateIgnoringOtherApps:YES];
		[w makeKeyAndOrderFront:nil];
		return 1;
	}
}

static int wereadRead60FPSCapOnPreferences(WKPreferences *prefs) {
	if (!prefs) return -1;
	NSString *targetKey = @"PreferPageRenderingUpdatesNear60FPSEnabled";
	SEL keySel = NSSelectorFromString(@"key");
	struct {
		NSString *listSelName;
		NSString *isSelName;
	} variants[2] = {
		{ @"_features", @"_isEnabledForFeature:" },
		{ @"_experimentalFeatures", @"_isEnabledForExperimentalFeature:" },
	};
	Class prefsClass = [WKPreferences class];
	for (int i = 0; i < 2; i++) {
		SEL listSel = NSSelectorFromString(variants[i].listSelName);
		SEL isSel = NSSelectorFromString(variants[i].isSelName);
		if (![prefsClass respondsToSelector:listSel] || ![prefs respondsToSelector:isSel]) {
			continue;
		}
		NSArray *features = ((id (*)(id, SEL))objc_msgSend)(prefsClass, listSel);
		if (![features isKindOfClass:[NSArray class]]) {
			continue;
		}
		for (id feature in features) {
			if (![feature respondsToSelector:keySel]) {
				continue;
			}
			id key = ((id (*)(id, SEL))objc_msgSend)(feature, keySel);
			if ([key isKindOfClass:[NSString class]] && [(NSString *)key isEqualToString:targetKey]) {
				return ((BOOL (*)(id, SEL, id))objc_msgSend)(prefs, isSel, feature) ? 1 : 0;
			}
		}
	}
	return -1;
}

static void wereadProbe60FPSCapToggle(int *beforeOut, int *afterOut, int *okOut) {
	@autoreleasepool {
		WKPreferences *prefs = [[WKPreferences alloc] init];
		*beforeOut = wereadRead60FPSCapOnPreferences(prefs);
		*okOut = wereadDisable60FPSCapOnPreferences(prefs);
		*afterOut = wereadRead60FPSCapOnPreferences(prefs);
		[prefs release];
	}
}

static void wereadProbeActivationSelectors(int *appRespondsOut, int *winRespondsOut) {
	*appRespondsOut = [[NSApplication class] instancesRespondToSelector:@selector(activateIgnoringOtherApps:)] ? 1 : 0;
	*winRespondsOut = [[NSWindow class] instancesRespondToSelector:@selector(makeKeyAndOrderFront:)] ? 1 : 0;
}

// 伪装模式下窗口完全透明，背景由页面 CSS 的半透明色决定。
static void setWindowStealth(void *ptr, bool on) {
	NSWindow *w = (__bridge NSWindow *)ptr;
	if (on) {
		[w setOpaque:NO];
		[w setBackgroundColor:[NSColor clearColor]];
	} else {
		[w setOpaque:YES];
		[w setBackgroundColor:[NSColor windowBackgroundColor]];
	}
	// WKWebView 自身也会画一层不透明底色，需一并关掉，页面 CSS 的半透明才能透出去。
	WKWebView *web = findWebView(w.contentView);
	if (web) {
		[web setValue:@(!on) forKey:@"drawsBackground"];
		if (@available(macOS 12.0, *)) {
			web.underPageBackgroundColor = on ? [NSColor clearColor] : nil;
		}
	}
	[w invalidateShadow];
}

// 官方网页在系统深色下只改了文字颜色、背景仍是白色，所以窗口外观固定为浅色，
// 夜间模式由注入的 CSS 实现。mode: 0 跟随系统，1 浅色，2 深色。
static void setWindowAppearance(void *ptr, int mode) {
	NSWindow *w = (__bridge NSWindow *)ptr;
	if (mode == 1) {
		[w setAppearance:[NSAppearance appearanceNamed:NSAppearanceNameAqua]];
	} else if (mode == 2) {
		[w setAppearance:[NSAppearance appearanceNamed:NSAppearanceNameDarkAqua]];
	} else {
		[w setAppearance:nil];
	}
}
// 部分官方按钮不响应脚本合成的点击，这里向窗口投递一次真实的鼠标点击。
// x、y 是内容区坐标（左上角为原点，单位为点）。
static void windowTap(void *ptr, double x, double y) {
	NSWindow *w = (__bridge NSWindow *)ptr;
	NSPoint p = NSMakePoint(x, w.contentView.bounds.size.height - y);
	NSTimeInterval t = [[NSProcessInfo processInfo] systemUptime];
	for (int i = 0; i < 2; i++) {
		NSEvent *e = [NSEvent mouseEventWithType:(i == 0 ? NSEventTypeLeftMouseDown : NSEventTypeLeftMouseUp)
		                                location:p
		                           modifierFlags:0
		                               timestamp:t
		                            windowNumber:w.windowNumber
		                                 context:nil
		                             eventNumber:0
		                              clickCount:1
		                                pressure:(i == 0 ? 1.0 : 0.0)];
		[w sendEvent:e];
	}
}
// 窗口拉伸时，新露出的区域先画窗口和 WebView 的底色，再等页面重绘。
// 底色与页面不一致就会闪一下，所以跟页面底色保持同步。
static void setWindowBase(void *ptr, int r, int g, int b) {
	NSWindow *w = (__bridge NSWindow *)ptr;
	if (!w.opaque) return; // 伪装模式保持透明
	NSColor *c = [NSColor colorWithSRGBRed:r / 255.0 green:g / 255.0 blue:b / 255.0 alpha:1];
	[w setBackgroundColor:c];
	WKWebView *web = findWebView(w.contentView);
	if (web) {
		if (@available(macOS 12.0, *)) web.underPageBackgroundColor = c;
	}
}
// 以 document-start 注入增强脚本：页面首帧之前样式就已生效，不会先露出官方界面。
// Wails 只提供导航完成后才执行的 options.JS，这里直接用 WKUserScript。
static bool setUserScript(void *ptr, const char *src) {
	NSWindow *w = (__bridge NSWindow *)ptr;
	WKWebView *web = findWebView(w.contentView);
	if (!web) return false;
	WKUserContentController *uc = web.configuration.userContentController;
	[uc removeAllUserScripts];
	WKUserScript *s = [[WKUserScript alloc] initWithSource:[NSString stringWithUTF8String:src]
	                                         injectionTime:WKUserScriptInjectionTimeAtDocumentStart
	                                      forMainFrameOnly:YES];
	[uc addUserScript:s];
	[s release];
	return true;
}
static bool systemIsDark(void) {
	NSAppearanceName n = [NSApp.effectiveAppearance bestMatchFromAppearancesWithNames:@[NSAppearanceNameAqua, NSAppearanceNameDarkAqua]];
	return [n isEqualToString:NSAppearanceNameDarkAqua];
}
*/
import "C"

import (
	"time"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// applyWindowLook 同步原生窗口的透明度与外观；伪装模式用深色，其余固定浅色。
func applyWindowLook(w *application.WebviewWindow, p Prefs) {
	mode := 1
	if p.Stealth {
		mode = 2
	}
	application.InvokeSync(func() {
		if ptr := w.NativeWindow(); ptr != nil {
			C.setWindowStealth(ptr, C.bool(p.Stealth))
			C.setWindowAppearance(ptr, C.int(mode))
		}
	})
}

func windowTap(w *application.WebviewWindow, x, y float64) {
	application.InvokeAsync(func() {
		if ptr := w.NativeWindow(); ptr != nil {
			C.windowTap(ptr, C.double(x), C.double(y))
		}
	})
}

func setWindowBase(w *application.WebviewWindow, r, g, b uint8) {
	application.InvokeAsync(func() {
		if ptr := w.NativeWindow(); ptr != nil {
			C.setWindowBase(ptr, C.int(r), C.int(g), C.int(b))
		}
	})
}

// setUserScript 替换页面的 document-start 脚本，下一次导航起生效。
func setUserScript(w *application.WebviewWindow, src string) bool {
	cs := C.CString(src)
	defer C.free(unsafe.Pointer(cs))
	var ok bool
	application.InvokeSync(func() {
		if ptr := w.NativeWindow(); ptr != nil {
			ok = bool(C.setUserScript(ptr, cs))
		}
	})
	return ok
}

// systemDark 返回系统是否处于深色外观，供“跟随系统”的夜间模式使用。
func systemDark() bool {
	var dark bool
	application.InvokeSync(func() { dark = bool(C.systemIsDark()) })
	return dark
}

func unlockWebViewHighRefresh(w *application.WebviewWindow) bool {
	if w == nil {
		return false
	}
	var unlocked bool
	application.InvokeSync(func() {
		if ptr := w.NativeWindow(); ptr != nil {
			unlocked = C.wereadUnlockHighRefresh(ptr) != 0
		}
	})
	return unlocked
}

func activateNativeWindow(ptr unsafe.Pointer) bool {
	if ptr == nil {
		return false
	}
	return C.wereadActivateWindow(ptr) != 0
}

func activateNativeWindowIfVisible(ptr unsafe.Pointer) bool {
	if ptr == nil {
		return false
	}
	return C.wereadActivateWindowIfVisible(ptr) != 0
}

func showAndActivateWindow(w *application.WebviewWindow, followUpDelay time.Duration) {
	if w == nil {
		return
	}
	application.InvokeAsync(func() {
		w.UnMinimise()
		w.Show()
		activateNativeWindow(w.NativeWindow())
		w.Focus()
	})
	if followUpDelay > 0 {
		time.AfterFunc(followUpDelay, func() {
			application.InvokeAsync(func() {
				activateNativeWindowIfVisible(w.NativeWindow())
			})
		})
	}
}

func probeHighRefreshRateToggle() (before, after int, ok bool) {
	var b, a, o C.int
	C.wereadProbe60FPSCapToggle(&b, &a, &o)
	return int(b), int(a), o != 0
}

func probeActivationSelectors() (appResponds, winResponds bool) {
	var appOK, winOK C.int
	C.wereadProbeActivationSelectors(&appOK, &winOK)
	return appOK != 0, winOK != 0
}
