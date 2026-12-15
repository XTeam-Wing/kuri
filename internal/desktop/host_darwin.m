#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>

// The file APIs can be called by Go's HTTP workers, which have no autorelease pool.
char *kuriReveal(const char *path) {
    @autoreleasepool {
        NSString *file = [NSString stringWithUTF8String:path];
        BOOL ok = [[NSWorkspace sharedWorkspace] selectFile:file inFileViewerRootedAtPath:@""];
        return ok ? NULL : strdup("无法在访达中显示该项目");
    }
}

char *kuriTrash(const char *path, char **destination) {
    @autoreleasepool {
        NSURL *item = [NSURL fileURLWithPath:[NSString stringWithUTF8String:path]];
        NSURL *moved = nil;
        NSError *error = nil;
        if (![[NSFileManager defaultManager] trashItemAtURL:item resultingItemURL:&moved error:&error]) {
            return strdup(error.localizedDescription.UTF8String ?: "无法将项目移到废纸篓");
        }
        if (!moved.isFileURL || !moved.path.length) {
            return strdup("项目已移到废纸篓，系统未返回位置。请在访达中确认，勿重复操作。");
        }
        *destination = strdup(moved.path.UTF8String);
        return NULL;
    }
}

static NSMenu *submenu(NSMenu *bar, NSString *title) {
    NSMenuItem *item = [bar addItemWithTitle:title action:NULL keyEquivalent:@""];
    item.submenu = [[NSMenu alloc] initWithTitle:title];
    return item.submenu;
}

static void installMenu(void) {
    NSMenu *bar = [NSMenu new];
    NSMenu *app = submenu(bar, @"栗子 Kuri");
    [app addItemWithTitle:@"关于栗子 Kuri" action:@selector(orderFrontStandardAboutPanel:) keyEquivalent:@""];
    [app addItem:[NSMenuItem separatorItem]];
    [app addItemWithTitle:@"隐藏栗子 Kuri" action:@selector(hide:) keyEquivalent:@"h"];
    [app addItemWithTitle:@"退出栗子 Kuri" action:@selector(terminate:) keyEquivalent:@"q"];
    NSMenu *edit = submenu(bar, @"编辑");
    [edit addItemWithTitle:@"撤销" action:@selector(undo:) keyEquivalent:@"z"];
    [edit addItemWithTitle:@"重做" action:@selector(redo:) keyEquivalent:@"Z"];
    [edit addItem:[NSMenuItem separatorItem]];
    [edit addItemWithTitle:@"剪切" action:@selector(cut:) keyEquivalent:@"x"];
    [edit addItemWithTitle:@"复制" action:@selector(copy:) keyEquivalent:@"c"];
    [edit addItemWithTitle:@"粘贴" action:@selector(paste:) keyEquivalent:@"v"];
    [edit addItemWithTitle:@"全选" action:@selector(selectAll:) keyEquivalent:@"a"];
    NSMenu *window = submenu(bar, @"窗口");
    [window addItemWithTitle:@"最小化" action:@selector(performMiniaturize:) keyEquivalent:@"m"];
    [window addItemWithTitle:@"缩放" action:@selector(performZoom:) keyEquivalent:@""];
    [window addItemWithTitle:@"关闭" action:@selector(performClose:) keyEquivalent:@"w"];
    NSApp.windowsMenu = window;
    NSApp.mainMenu = bar;
}

// WebKit sends the drag message asynchronously. AppKit needs the original down event.
@interface KuriWindow : NSWindow
@property(nonatomic, strong) NSEvent *headerDown;
@end

@implementation KuriWindow
- (void)sendEvent:(NSEvent *)event {
    if (event.type == NSEventTypeLeftMouseDown) {
        NSPoint point = event.locationInWindow;
        self.headerDown = point.y >= self.contentView.bounds.size.height - 68 ? event : nil;
    }
    [super sendEvent:event];
}
@end

@interface KuriHost : NSObject <NSApplicationDelegate, NSWindowDelegate,
                               WKNavigationDelegate, WKScriptMessageHandler>
@property(nonatomic, strong) NSURL *start;
@property(nonatomic, strong) KuriWindow *window;
@property(nonatomic, strong) WKWebView *web;
@end

@implementation KuriHost

- (BOOL)allows:(NSURL *)url {
    return url && !url.user && !url.password &&
        [url.scheme.lowercaseString isEqualToString:self.start.scheme.lowercaseString] &&
        [url.host.lowercaseString isEqualToString:self.start.host.lowercaseString] &&
        [(url.port ?: @80) isEqual:(self.start.port ?: @80)];
}

- (void)webView:(WKWebView *)web decidePolicyForNavigationAction:(WKNavigationAction *)action
       decisionHandler:(void (^)(WKNavigationActionPolicy))reply {
    BOOL ok = action.targetFrame.isMainFrame && [self allows:action.request.URL];
    reply(ok ? WKNavigationActionPolicyAllow : WKNavigationActionPolicyCancel);
}

- (void)webView:(WKWebView *)web decidePolicyForNavigationResponse:(WKNavigationResponse *)response
       decisionHandler:(void (^)(WKNavigationResponsePolicy))reply {
    BOOL ok = response.isForMainFrame && response.canShowMIMEType && [self allows:response.response.URL];
    reply(ok ? WKNavigationResponsePolicyAllow : WKNavigationResponsePolicyCancel);
}

- (void)userContentController:(WKUserContentController *)controller
      didReceiveScriptMessage:(WKScriptMessage *)message {
    if (!message.frameInfo.isMainFrame || ![self allows:message.webView.URL]) return;
    NSEvent *event = self.window.headerDown;
    self.window.headerDown = nil;
    if (!event || NSProcessInfo.processInfo.systemUptime - event.timestamp > 1.0) return;
    if (event.clickCount == 2) {
        [self.window performZoom:nil];
    } else if (NSEvent.pressedMouseButtons & 1) {
        [self.window performWindowDragWithEvent:event];
    }
}

- (void)webView:(WKWebView *)web didFinishNavigation:(WKNavigation *)navigation {
    web.hidden = NO;
    [self.window makeFirstResponder:web];
}

- (void)webView:(WKWebView *)web didFailProvisionalNavigation:(WKNavigation *)navigation
      withError:(NSError *)error {
    if (!web.hidden || error.code == NSURLErrorCancelled || self.window.attachedSheet) return;
    NSAlert *alert = [NSAlert new];
    alert.messageText = @"无法加载栗子";
    alert.informativeText = @"本机服务暂时没有响应。请重试或退出。";
    [alert addButtonWithTitle:@"重试"];
    [alert addButtonWithTitle:@"退出"];
    [alert beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response) {
        if (response == NSAlertFirstButtonReturn) {
            [web loadRequest:[NSURLRequest requestWithURL:self.start]];
        } else {
            [self.window close];
        }
    }];
}

- (void)webViewWebContentProcessDidTerminate:(WKWebView *)web {
    [web loadRequest:[NSURLRequest requestWithURL:self.start]];
}

// Use AppKit's own buttons in the custom header, leaving the rest of the header
// available for WebKit controls. No private title bar view hierarchy is required.
- (void)addControls {
    KuriWindow *window = self.window;
    NSWindowButton types[] = {NSWindowCloseButton, NSWindowMiniaturizeButton, NSWindowZoomButton};
    SEL actions[] = {@selector(performClose:), @selector(performMiniaturize:), @selector(toggleFullScreen:)};
    for (int i = 0; i < 3; i++) {
        [window standardWindowButton:types[i]].hidden = YES;
        NSButton *button = [NSWindow standardWindowButton:types[i] forStyleMask:window.styleMask];
        button.target = window;
        button.action = actions[i];
        button.autoresizingMask = NSViewMinYMargin | NSViewMaxXMargin;
        NSRect frame = button.frame;
        frame.origin = NSMakePoint(20 + 20 * i, NSHeight(window.contentView.bounds) - 33 - NSHeight(frame)/2);
        button.frame = NSIntegralRect(frame);
        [window.contentView addSubview:button];
    }
}

- (void)applicationDidFinishLaunching:(NSNotification *)note {
    installMenu();
    NSScreen *screen = NSScreen.mainScreen;
    NSRect visible = screen.visibleFrame;
    NSSize size = NSMakeSize(MIN(1190, NSWidth(visible)), MIN(808, NSHeight(visible)));
    NSRect bounds = NSMakeRect(0, 0, size.width, size.height);
    NSWindowStyleMask style = NSWindowStyleMaskTitled | NSWindowStyleMaskClosable |
        NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable | NSWindowStyleMaskFullSizeContentView;
    KuriWindow *window = [[KuriWindow alloc] initWithContentRect:bounds styleMask:style
        backing:NSBackingStoreBuffered defer:NO screen:screen];
    self.window = window;
    window.releasedWhenClosed = NO;
    window.delegate = self;
    window.title = @"栗子 Kuri";
    window.titleVisibility = NSWindowTitleHidden;
    window.titlebarAppearsTransparent = YES;
    if (@available(macOS 11, *)) window.titlebarSeparatorStyle = NSTitlebarSeparatorStyleNone;
    window.appearance = [NSAppearance appearanceNamed:NSAppearanceNameDarkAqua];
    window.backgroundColor = [NSColor colorWithSRGBRed:23./255 green:24./255 blue:31./255 alpha:1];
    window.minSize = NSMakeSize(MIN(910, size.width), MIN(650, size.height));
    window.collectionBehavior = NSWindowCollectionBehaviorFullScreenPrimary;
    [window setFrame:NSMakeRect(round(NSMidX(visible)-size.width/2), round(NSMidY(visible)-size.height/2),
                  size.width, size.height) display:NO];

    WKWebViewConfiguration *configuration = [WKWebViewConfiguration new];
    configuration.websiteDataStore = [WKWebsiteDataStore nonPersistentDataStore];
    [configuration.userContentController addScriptMessageHandler:self name:@"drag"];
    WKWebView *web = [[WKWebView alloc] initWithFrame:window.contentView.bounds configuration:configuration];
    self.web = web;
    web.navigationDelegate = self;
    web.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    if (@available(macOS 12, *)) web.underPageBackgroundColor = window.backgroundColor;
    web.hidden = YES;
    [window.contentView addSubview:web];
    [self addControls];
    [window makeKeyAndOrderFront:nil];
    [web loadRequest:[NSURLRequest requestWithURL:self.start]];
    [NSApp activateIgnoringOtherApps:YES];
}

// Return to Go so the HTTP listener and any pending state can close normally.
- (void)windowWillClose:(NSNotification *)note {
    [NSApp stop:nil];
}

- (NSApplicationTerminateReply)applicationShouldTerminate:(NSApplication *)sender {
    [self.window close];
    return NSTerminateCancel;
}
@end

void kuriRun(const char *url) {
    @autoreleasepool {
        NSApplication *app = [NSApplication sharedApplication];
        [app setActivationPolicy:NSApplicationActivationPolicyRegular];
        KuriHost *host = [KuriHost new];
        host.start = [NSURL URLWithString:[NSString stringWithUTF8String:url]];
        app.delegate = host;
        [app run];
        [host.web.configuration.userContentController removeScriptMessageHandlerForName:@"drag"];
        app.delegate = nil;
    }
}
