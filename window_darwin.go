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

static char wereadLastWebViewReloadKey;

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

static int wereadConfigureWebView(void *ptr, int *refreshUnlockedOut) {
	if (refreshUnlockedOut) *refreshUnlockedOut = 0;
	if (!ptr || ![NSThread isMainThread]) return 0;
	@autoreleasepool {
		NSWindow *w = (__bridge NSWindow *)ptr;
		WKWebView *web = findWindowWebView(w);
		if (!web) return 0;
		// Prevent accidental two-finger swipe navigation from bouncing back to shelf while reading.
		web.allowsBackForwardNavigationGestures = NO;
		int unlocked = wereadDisable60FPSCapOnPreferences(web.configuration.preferences);
		if (refreshUnlockedOut) *refreshUnlockedOut = unlocked;
		return 1;
	}
}

static int wereadUnlockHighRefresh(void *ptr) {
	int unlocked = 0;
	if (!wereadConfigureWebView(ptr, &unlocked)) return 0;
	return unlocked;
}

static void wereadActivateApp(void) {
	if ([NSApp isHidden]) {
		[NSApp unhide:nil];
	}
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
	[[NSRunningApplication currentApplication] activateWithOptions:NSApplicationActivateIgnoringOtherApps];
	[NSApp activateIgnoringOtherApps:YES];
#pragma clang diagnostic pop
}

static NSScreen *wereadPreferredScreen(void) {
	NSArray<NSScreen *> *screens = [NSScreen screens];
	if (screens.count == 0) {
		return [NSScreen mainScreen];
	}
	NSPoint mouse = [NSEvent mouseLocation];
	for (NSScreen *screen in screens) {
		if (NSPointInRect(mouse, screen.frame)) {
			return screen;
		}
	}
	NSScreen *main = [NSScreen mainScreen];
	return main ? main : screens.firstObject;
}

static BOOL wereadWindowHasVisibleIntersection(NSWindow *window) {
	NSRect frame = [window frame];
	if (frame.size.width < 100.0 || frame.size.height < 80.0) {
		return NO;
	}
	for (NSScreen *screen in [NSScreen screens]) {
		NSRect inter = NSIntersectionRect(frame, screen.visibleFrame);
		if (inter.size.width >= 80.0 && inter.size.height >= 40.0) {
			return YES;
		}
	}
	return NO;
}

// Self-heals windows whose coordinates drifted off-screen after display sleep/disconnect
// or whose alpha was left dimmed by an interrupted hide/show transition.
static int wereadEnsureWindowOnScreen(NSWindow *window) {
	if (!window) return 0;
	int healed = 0;
	if ([window alphaValue] < 0.99) {
		[window setAlphaValue:1.0];
		healed = 1;
	}
	if (([window styleMask] & NSWindowStyleMaskFullScreen) != 0) {
		return healed;
	}
	if (wereadWindowHasVisibleIntersection(window)) {
		return healed;
	}
	NSScreen *target = wereadPreferredScreen();
	if (!target) {
		return healed;
	}
	NSRect vis = target.visibleFrame;
	NSRect frame = [window frame];
	if (frame.size.width < 420.0) {
		frame.size.width = 1100.0;
	}
	if (frame.size.height < 360.0) {
		frame.size.height = 800.0;
	}
	if (frame.size.width > vis.size.width) {
		frame.size.width = vis.size.width;
	}
	if (frame.size.height > vis.size.height) {
		frame.size.height = vis.size.height;
	}
	frame.origin.x = floor(vis.origin.x + (vis.size.width - frame.size.width) / 2.0);
	frame.origin.y = floor(vis.origin.y + (vis.size.height - frame.size.height) / 2.0);
	[window setFrame:frame display:YES animate:NO];
	return 1;
}

// Forces SkyLight to detach a CGWindowID pinned to a stale Space after long uptime,
// sleep/wake, or Mission Control churn by briefly cycling CanJoinAllSpaces.
static int wereadRebindWindowToActiveSpaceIfNeeded(NSWindow *window) {
	if (!window || ([window styleMask] & NSWindowStyleMaskFullScreen) != 0) {
		return 0;
	}
	if ([window isOnActiveSpace]) {
		return 0;
	}
	NSWindowCollectionBehavior orig = [window collectionBehavior];
	NSWindowCollectionBehavior join = (orig & ~NSWindowCollectionBehaviorMoveToActiveSpace) | NSWindowCollectionBehaviorCanJoinAllSpaces;
	[window setCollectionBehavior:join];
	[window orderOut:nil];
	[window makeKeyAndOrderFront:nil];
	[window orderFrontRegardless];
	[window setCollectionBehavior:orig];
	return 1;
}

// Forces a repaint/relayout of the WKWebView and its host content view to recover
// from purged CALayer/IOSurface backing stores after sleep or display reconfiguration.
static int wereadRefreshWebViewBacking(NSWindow *window) {
	if (!window) return 0;
	WKWebView *webView = findWindowWebView(window);
	if (!webView) return 0;
	[webView setNeedsLayout:YES];
	[webView setNeedsDisplay:YES];
	[[window contentView] setNeedsDisplay:YES];
	return 1;
}

static BOOL wereadCanAutoReloadWebView(WKWebView *webView) {
	if (!webView) return NO;
	NSTimeInterval now = [[NSDate date] timeIntervalSinceReferenceDate];
	NSNumber *last = objc_getAssociatedObject(webView, &wereadLastWebViewReloadKey);
	if (last && (now - [last doubleValue]) < 5.0) {
		return NO;
	}
	objc_setAssociatedObject(webView, &wereadLastWebViewReloadKey, @(now), OBJC_ASSOCIATION_RETAIN_NONATOMIC);
	return YES;
}

// Probes whether a visible WKWebView has lost its WebContent process or rendered DOM
// (e.g. blank white window after long idle/sleep) and reloads it at most once per 5s.
static int wereadHealBlankWebView(void *ptr) {
	if (!ptr || ![NSThread isMainThread]) return 0;
	@autoreleasepool {
		NSWindow *window = (__bridge NSWindow *)ptr;
		wereadRefreshWebViewBacking(window);
		WKWebView *webView = findWindowWebView(window);
		if (!webView || [webView isLoading]) {
			return 0;
		}
		NSURL *url = [webView URL];
		if (!url || [url.absoluteString length] == 0 || [url.absoluteString isEqualToString:@"about:blank"]) {
			if (wereadCanAutoReloadWebView(webView)) {
				[webView reload];
				return 1;
			}
			return 0;
		}
		WKWebView *retainedWebView = [webView retain];
		[retainedWebView evaluateJavaScript:@"(function(){return Boolean(document.body && document.body.childElementCount > 0);})()"
			completionHandler:^(id result, NSError *error) {
				BOOL mounted = (!error && [result isKindOfClass:[NSNumber class]] && [(NSNumber *)result boolValue]);
				if (!mounted && ![retainedWebView isLoading] && wereadCanAutoReloadWebView(retainedWebView)) {
					[retainedWebView reload];
				}
				[retainedWebView release];
			}];
		return 0;
	}
}

static int wereadActivateWindow(void *ptr) {
	if (!ptr || ![NSThread isMainThread]) return 0;
	@autoreleasepool {
		NSWindow *w = (__bridge NSWindow *)ptr;
		if ([w isMiniaturized]) {
			[w deminiaturize:nil];
		}
		int healed = wereadEnsureWindowOnScreen(w);
		wereadRefreshWebViewBacking(w);
		if (!healed && [w isVisible] && [NSApp isActive] && [w isKeyWindow] && [w isOnActiveSpace]) {
			return 0;
		}
		wereadActivateApp();
		[w orderFrontRegardless];
		[w makeKeyAndOrderFront:nil];
		wereadRebindWindowToActiveSpaceIfNeeded(w);
		wereadRefreshWebViewBacking(w);
		return 1;
	}
}

static int wereadActivateWindowIfVisible(void *ptr) {
	if (!ptr || ![NSThread isMainThread]) return 0;
	@autoreleasepool {
		NSWindow *w = (__bridge NSWindow *)ptr;
		if (![w isVisible]) return 0;
		int healed = wereadEnsureWindowOnScreen(w);
		wereadRefreshWebViewBacking(w);
		if (!healed && [NSApp isActive] && [w isKeyWindow] && [w isOnActiveSpace]) {
			return 0;
		}
		wereadActivateApp();
		[w orderFrontRegardless];
		[w makeKeyAndOrderFront:nil];
		wereadRebindWindowToActiveSpaceIfNeeded(w);
		wereadRefreshWebViewBacking(w);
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

static void wereadProbeOffscreenRecovery(int *healedOut, int *onScreenAfterOut, double *alphaAfterOut) {
	@autoreleasepool {
		NSWindow *w = [[NSWindow alloc]
			initWithContentRect:NSMakeRect(-20000, -20000, 1100, 800)
			styleMask:(NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable)
			backing:NSBackingStoreBuffered
			defer:NO];
		[w setAlphaValue:0.0];
		*healedOut = wereadEnsureWindowOnScreen(w);
		*onScreenAfterOut = wereadWindowHasVisibleIntersection(w) ? 1 : 0;
		*alphaAfterOut = (double)[w alphaValue];
		[w release];
	}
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
	WKWebView *web = findWindowWebView(w);
	if (web) {
		[web setValue:@(!on) forKey:@"drawsBackground"];
		if (@available(macOS 12.0, *)) {
			web.underPageBackgroundColor = on ? [NSColor clearColor] : nil;
		}
	}
	[w invalidateShadow];
}

// 同步窗口原生外观（滚动条、右键菜单、阴影等与当前日间/夜间主题保持一致）。
// mode: 0 跟随系统，1 浅色，2 深色。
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
	WKWebView *web = findWindowWebView(w);
	if (web) {
		if (@available(macOS 12.0, *)) web.underPageBackgroundColor = c;
	}
}

// 以 document-start 注入增强脚本：页面首帧之前样式就已生效，不会先露出官方界面。
// Wails 只提供导航完成后才执行的 options.JS，这里直接用 WKUserScript。
static bool setUserScript(void *ptr, const char *src) {
	NSWindow *w = (__bridge NSWindow *)ptr;
	WKWebView *web = findWindowWebView(w);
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
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
)

var (
	windowActivateGen atomic.Uint64
	processStartedAt  = time.Now()
)

func wantDarkMode(p Prefs, sysDark bool) bool {
	if p.Stealth {
		return true
	}
	return p.Theme == "dark" || (p.Theme == "auto" && sysDark)
}

// applyWindowLook 同步原生窗口的透明度与深浅外观（同步版本，用于首帧显示前）。
func applyWindowLook(w *application.WebviewWindow, p Prefs, sysDark bool) {
	mode := 1
	if wantDarkMode(p, sysDark) {
		mode = 2
	}
	application.InvokeSync(func() {
		if ptr := w.NativeWindow(); ptr != nil {
			C.setWindowStealth(ptr, C.bool(p.Stealth))
			C.setWindowAppearance(ptr, C.int(mode))
		}
	})
}

// applyWindowLookAsync 异步同步原生窗口外观，避免在点击按钮的消息处理里阻塞主线程。
func applyWindowLookAsync(w *application.WebviewWindow, p Prefs) {
	application.InvokeAsync(func() {
		if ptr := w.NativeWindow(); ptr != nil {
			sysDark := bool(C.systemIsDark())
			mode := 1
			if wantDarkMode(p, sysDark) {
				mode = 2
			}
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

// setUserScriptAsync 异步替换 document-start 脚本，避免偏好改动时同步卡住交互主线程。
func setUserScriptAsync(w *application.WebviewWindow, src string) {
	application.InvokeAsync(func() {
		if ptr := w.NativeWindow(); ptr != nil {
			cs := C.CString(src)
			C.setUserScript(ptr, cs)
			C.free(unsafe.Pointer(cs))
		}
	})
}

// systemDark 返回系统是否处于深色外观，供“跟随系统”的夜间模式使用。
func systemDark() bool {
	var dark bool
	application.InvokeSync(func() { dark = bool(C.systemIsDark()) })
	return dark
}

func configureWebView(w *application.WebviewWindow) (found, refreshUnlocked bool) {
	if w == nil {
		return false, false
	}
	var unlocked C.int
	application.InvokeSync(func() {
		if ptr := w.NativeWindow(); ptr != nil {
			found = C.wereadConfigureWebView(ptr, &unlocked) != 0
		}
	})
	return found, unlocked != 0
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

func healBlankWebView(ptr unsafe.Pointer) bool {
	if ptr == nil {
		return false
	}
	return C.wereadHealBlankWebView(ptr) != 0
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

// cancelWindowActivation 使尚未执行的延迟激活回调失效，避免老板键快速连按把刚隐藏的窗口拉回前台。
func cancelWindowActivation() {
	windowActivateGen.Add(1)
}

func showAndActivateWindow(w *application.WebviewWindow, followUpDelay time.Duration) {
	if w == nil {
		return
	}
	gen := windowActivateGen.Add(1)
	application.InvokeAsync(func() {
		if windowActivateGen.Load() != gen {
			return
		}
		w.UnMinimise()
		w.Show()
		activateNativeWindow(w.NativeWindow())
		w.Focus()
	})
	if followUpDelay > 0 {
		time.AfterFunc(followUpDelay, func() {
			if windowActivateGen.Load() != gen {
				return
			}
			application.InvokeAsync(func() {
				if windowActivateGen.Load() != gen {
					return
				}
				activateNativeWindowIfVisible(w.NativeWindow())
				if time.Since(processStartedAt) > 2*time.Second {
					healBlankWebView(w.NativeWindow())
				}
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

type offscreenRecoveryProbeResult struct {
	healed        bool
	onScreenAfter bool
	alphaAfter    float64
}

func probeOffscreenRecovery() offscreenRecoveryProbeResult {
	var healed, onScreen C.int
	var alpha C.double
	C.wereadProbeOffscreenRecovery(&healed, &onScreen, &alpha)
	return offscreenRecoveryProbeResult{
		healed:        healed != 0,
		onScreenAfter: onScreen != 0,
		alphaAfter:    float64(alpha),
	}
}
