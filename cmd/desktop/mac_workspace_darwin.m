#import <Cocoa/Cocoa.h>
#import <CoreServices/CoreServices.h>
#import <ApplicationServices/ApplicationServices.h>
#import <Carbon/Carbon.h>
#include <math.h>
#include <string.h>

extern void xfolderDesktopDirectory(char *path);
extern void xfolderDesktopWorkspace(char *name);
extern void xfolderDesktopCommand(char *id, char *folder);
extern void xfolderGlobalCommand(int command);

static NSSize lastWindowResize;

static NSRect desktopStartupFrame(NSRect available, NSSize saved) {
    const BOOL restore = saved.width > 0 && saved.height > 0;
    const CGFloat margin = restore ? 0 : 24;
    const CGFloat width = MIN(restore ? saved.width : 1680, MAX(1, floor(NSWidth(available) - margin)));
    const CGFloat height = MIN(restore ? saved.height : 1050, MAX(1, floor(NSHeight(available) - margin)));
    return NSMakeRect(NSMidX(available) - width / 2, NSMidY(available) - height / 2, width, height);
}

void xfolderPrepareDesktopStartup(const char *title, int *width, int *height) {
    @autoreleasepool {
        const NSSize saved = NSMakeSize(*width, *height);
        NSScreen *initialScreen = NSScreen.screens.firstObject;
        NSRect available = initialScreen ? initialScreen.visibleFrame : NSZeroRect;
        if (!NSIsEmptyRect(available)) {
            NSRect frame = desktopStartupFrame(available, saved);
            *width = (int)NSWidth(frame);
            *height = (int)NSHeight(frame);
        }

        // Use the window's screen after Wails applies its initial placement.
        NSString *mainTitle = [NSString stringWithUTF8String:title];
        NSNotificationCenter *center = NSNotificationCenter.defaultCenter;
        __block id observer = nil;
        observer = [center addObserverForName:NSWindowDidBecomeKeyNotification object:nil queue:nil
            usingBlock:^(NSNotification *notification) {
                NSWindow *window = notification.object;
                if (![window.title isEqualToString:mainTitle] || !(window.styleMask & NSWindowStyleMaskResizable)) return;
                [center removeObserver:observer];
                NSScreen *screen = window.screen ?: NSScreen.mainScreen;
                NSRect visible = screen ? screen.visibleFrame : NSZeroRect;
                if (!NSIsEmptyRect(visible)) [window setFrame:desktopStartupFrame(visible, saved) display:YES];

                // Only a completed drag should replace the user's preferred size.
                // Screen changes, startup clamping and temporary fills must not.
                [center addObserverForName:NSWindowDidEndLiveResizeNotification object:window queue:nil
                    usingBlock:^(NSNotification *event) {
                        NSWindow *resized = event.object;
                        if (!resized.miniaturized && !(resized.styleMask & NSWindowStyleMaskFullScreen)) {
                            lastWindowResize = resized.frame.size;
                        }
                    }];
            }];
    }
}

static void toMain(void (^task)(void)) {
    if ([NSThread isMainThread]) task();
    else dispatch_sync(dispatch_get_main_queue(), task);
}

void xfolderLastWindowResize(int *width, int *height) {
    toMain(^{
        *width = (int)lastWindowResize.width;
        *height = (int)lastWindowResize.height;
    });
}

static id panelAttribute(AXUIElementRef element, CFStringRef attribute) {
    CFTypeRef result = NULL;
    if (!element || AXUIElementCopyAttributeValue(element, attribute, &result) != kAXErrorSuccess) return nil;
    return [(id)result autorelease];
}

static AXUIElementRef panelElement(id value) {
    return value && CFGetTypeID((CFTypeRef)value) == AXUIElementGetTypeID() ? (AXUIElementRef)value : NULL;
}

static AXUIElementRef panelAncestor(AXUIElementRef element, NSArray<NSString *> *identifiers) {
    for (int i = 0; i < 12 && element; i++) {
        NSString *identifier = panelAttribute(element, kAXIdentifierAttribute);
        if (identifier && [identifiers containsObject:identifier]) return element;
        element = panelElement(panelAttribute(element, kAXParentAttribute));
    }
    return NULL;
}

static AXUIElementRef nativeFilePanel(AXUIElementRef focus) {
    AXUIElementRef panel = panelAncestor(focus, @[@"open-panel", @"save-panel", @"NSOpenPanel", @"NSSavePanel"]);
    NSString *role = panelAttribute(panel, kAXRoleAttribute);
    return [role isEqualToString:(NSString *)kAXWindowRole] || [role isEqualToString:(NSString *)kAXSheetRole] ? panel : NULL;
}

static AXUIElementRef goToSheet(AXUIElementRef focus) {
    return panelAncestor(focus, @[@"GoToWindow"]);
}

static AXUIElementRef panelDescendant(AXUIElementRef element, CFStringRef attribute, NSString *value, int depth) {
    if (!element) return NULL;
    if ([panelAttribute(element, attribute) isEqual:value]) return element;
    if (depth == 0) return NULL;
    for (id child in panelAttribute(element, kAXChildrenAttribute)) {
        AXUIElementRef found = panelDescendant(panelElement(child), attribute, value, depth - 1);
        if (found) return found;
    }
    return NULL;
}

static BOOL panelBelongsTo(AXUIElementRef element, pid_t host, pid_t service) {
    pid_t pid = 0;
    return element && AXUIElementGetPid(element, &pid) == kAXErrorSuccess && (pid == host || pid == service);
}

static BOOL waitForPanelModifiers(pid_t owner) {
    const CGEventFlags modifiers = kCGEventFlagMaskCommand | kCGEventFlagMaskShift |
        kCGEventFlagMaskControl | kCGEventFlagMaskAlternate | kCGEventFlagMaskSecondaryFn;
    for (int attempt = 0; attempt < 50; attempt++) {
        if (owner != NSWorkspace.sharedWorkspace.frontmostApplication.processIdentifier) return NO;
        if (!(CGEventSourceFlagsState(kCGEventSourceStateCombinedSessionState) & modifiers)) return YES;
        [NSThread sleepForTimeInterval:0.025];
    }
    return NO;
}

static void sendPanelKey(pid_t owner, CGKeyCode key, CGEventFlags flags) {
    if (owner != NSWorkspace.sharedWorkspace.frontmostApplication.processIdentifier) return;
    CGEventRef down = CGEventCreateKeyboardEvent(NULL, key, true);
    CGEventRef up = CGEventCreateKeyboardEvent(NULL, key, false);
    if (down && up) {
        CGEventSetFlags(down, flags);
        CGEventSetFlags(up, flags);
        // AppKit routes hardware keyboard events to its remote file panel.
        CGEventPost(kCGHIDEventTap, down);
        CGEventPost(kCGHIDEventTap, up);
    }
    if (down) CFRelease(down);
    if (up) CFRelease(up);
}

static BOOL enterPanelPath(AXUIElementRef field, NSString *location) {
    id before = panelAttribute(field, kAXValueAttribute);
    if ([before isKindOfClass:NSString.class]) {
        CFRange range = CFRangeMake(0, [before length]);
        AXValueRef selection = AXValueCreate(kAXValueCFRangeType, &range);
        if (selection) {
            AXError selected = AXUIElementSetAttributeValue(field, kAXSelectedTextRangeAttribute, selection);
            CFRelease(selection);
            if (selected == kAXErrorSuccess &&
                AXUIElementSetAttributeValue(field, kAXSelectedTextAttribute, (CFStringRef)location) == kAXErrorSuccess &&
                [panelAttribute(field, kAXValueAttribute) isEqual:location]) return YES;
        }
    }
    return AXUIElementSetAttributeValue(field, kAXValueAttribute, (CFStringRef)location) == kAXErrorSuccess &&
        [panelAttribute(field, kAXValueAttribute) isEqual:location];
}

static NSString *panelPathKey(NSString *path) {
    return path.stringByStandardizingPath.stringByResolvingSymlinksInPath.precomposedStringWithCanonicalMapping;
}

static BOOL panelRowMatches(AXUIElementRef row, NSString *location, int depth) {
    if (!row) return NO;
    id identifier = panelAttribute(row, kAXIdentifierAttribute);
    id url = panelAttribute(row, kAXURLAttribute);
    NSString *path = [url isKindOfClass:NSURL.class] && [url isFileURL] ? [url path] : identifier;
    if ([path isKindOfClass:NSString.class] && path.isAbsolutePath && [panelPathKey(path) isEqualToString:location]) return YES;
    if (depth == 0) return NO;
    for (id child in panelAttribute(row, kAXChildrenAttribute)) {
        if (panelRowMatches(panelElement(child), location, depth - 1)) return YES;
    }
    return NO;
}

static BOOL selectPanelSuggestion(AXUIElementRef sheet, NSString *location) {
    AXUIElementRef table = panelDescendant(sheet, kAXRoleAttribute, (NSString *)kAXTableRole, 4);
    if (!table) return NO;
    for (id row in panelAttribute(table, kAXSelectedRowsAttribute)) {
        if (panelRowMatches(panelElement(row), location, 4)) return YES;
    }
    for (id row in panelAttribute(table, kAXRowsAttribute)) {
        if (!panelRowMatches(panelElement(row), location, 4)) continue;
        if (AXUIElementSetAttributeValue(table, kAXSelectedRowsAttribute, (CFArrayRef)@[row]) != kAXErrorSuccess) return NO;
        return [panelAttribute(table, kAXSelectedRowsAttribute) containsObject:row];
    }
    return NO;
}

int xfolderNavigateFilePanel(const char *folder) {
    @autoreleasepool {
        if (!AXIsProcessTrusted() || !CGPreflightPostEventAccess()) return 1;
        pid_t owner = NSWorkspace.sharedWorkspace.frontmostApplication.processIdentifier;
        if (owner <= 0 || owner == NSProcessInfo.processInfo.processIdentifier) return 2;
        // Carbon dispatches the shortcut while the initiating modifiers are still held.
        if (!waitForPanelModifiers(owner)) return 2;
        AXUIElementRef system = AXUIElementCreateSystemWide();
        AXUIElementRef app = AXUIElementCreateApplication(owner);
        AXUIElementSetMessagingTimeout(system, 0.15);
        AXUIElementSetMessagingTimeout(app, 0.15);
        int result = 2;
        AXUIElementRef appFocus = panelElement(panelAttribute(app, kAXFocusedUIElementAttribute));
        AXUIElementRef panel = nativeFilePanel(appFocus);
        if (!panel) panel = nativeFilePanel(panelElement(panelAttribute(app, kAXFocusedWindowAttribute)));
        if (!panel) goto done;
        NSString *panelIdentifier = panelAttribute(panel, kAXIdentifierAttribute);
        pid_t service = owner;
        AXUIElementGetPid(appFocus ?: panel, &service);

        // A collapsed save sheet may send Command-Shift-G to the host document instead.
        if ([panelIdentifier isEqualToString:@"save-panel"] || [panelIdentifier isEqualToString:@"NSSavePanel"]) {
            AXUIElementRef disclosure = panelDescendant(panel, kAXIdentifierAttribute, @"NS_OPEN_SAVE_DISCLOSURE_TRIANGLE", 3);
            id expanded = panelAttribute(disclosure, kAXValueAttribute);
            if ([expanded isKindOfClass:NSNumber.class] && ![expanded boolValue]) {
                if (AXUIElementPerformAction(disclosure, kAXPressAction) != kAXErrorSuccess) goto done;
                [NSThread sleepForTimeInterval:0.20];
            }
        }

        sendPanelKey(owner, kVK_ANSI_G, kCGEventFlagMaskCommand | kCGEventFlagMaskShift);
        NSString *location = [NSString stringWithUTF8String:folder];
        NSString *expected = panelPathKey(location);
        for (int i = 0; i < 40; i++) {
            [NSThread sleepForTimeInterval:0.04];
            if (owner != NSWorkspace.sharedWorkspace.frontmostApplication.processIdentifier) break;
            AXUIElementRef field = panelElement(panelAttribute(system, kAXFocusedUIElementAttribute));
            if (!panelBelongsTo(field, owner, service) ||
                ![panelAttribute(field, kAXIdentifierAttribute) isEqualToString:@"PathTextField"]) continue;
            AXUIElementRef sheet = goToSheet(field);
            if (!sheet) continue;
            if (!enterPanelPath(field, location)) continue;
            result = 3;
            for (int attempt = 0; attempt < 30; attempt++) {
                [NSThread sleepForTimeInterval:0.05];
                if (owner != NSWorkspace.sharedWorkspace.frontmostApplication.processIdentifier) goto done;
                AXUIElementRef focus = panelElement(panelAttribute(system, kAXFocusedUIElementAttribute));
                if (!panelBelongsTo(focus, owner, service)) continue;
                AXUIElementRef currentSheet = goToSheet(focus);
                if (!currentSheet || !CFEqual(currentSheet, sheet)) continue;
                if (!selectPanelSuggestion(sheet, expected)) continue;

                // AXConfirm can move focus within the search sheet without opening a directory.
                sendPanelKey(owner, kVK_Return, 0);
                for (int settling = 0; settling < 20; settling++) {
                    [NSThread sleepForTimeInterval:0.05];
                    if (owner != NSWorkspace.sharedWorkspace.frontmostApplication.processIdentifier) goto done;
                    AXUIElementRef current = panelElement(panelAttribute(system, kAXFocusedUIElementAttribute));
                    if (!panelBelongsTo(current, owner, service) || goToSheet(current)) continue;
                    if ([panelAttribute(nativeFilePanel(current), kAXIdentifierAttribute) isEqualToString:panelIdentifier]) {
                        result = 0;
                        goto done;
                    }
                }
                goto done;
            }
            break;
        }
    done:
        CFRelease(app);
        CFRelease(system);
        return result;
    }
}

static NSArray <NSString *> *xfolderWorkspaceNames;
static NSArray <NSDictionary *> *xfolderDesktopItems;

void xfolderDesktopMenu(const char *items) {
    @autoreleasepool {
        NSData *data = [NSData dataWithBytes:items length:strlen(items)];
        id values = [NSJSONSerialization JSONObjectWithData:data options:0 error:NULL];
        toMain(^{
            [xfolderDesktopItems release];
            xfolderDesktopItems = [values isKindOfClass:NSArray.class] ? [values copy] : nil;
        });
    }
}

void xfolderDesktopWorkspaces(const char *names) {
    @autoreleasepool {
        NSData *data = [NSData dataWithBytes:names length:strlen(names)];
        id values = [NSJSONSerialization JSONObjectWithData:data options:0 error:NULL];
        toMain(^{
            [xfolderWorkspaceNames release];
            xfolderWorkspaceNames = [values isKindOfClass:NSArray.class] ? [values copy] : nil;
        });
    }
}

char *xfolderFinderFavorites(void) {
    @autoreleasepool {
        NSMutableArray *items = [NSMutableArray array];
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
        LSSharedFileListRef list = LSSharedFileListCreate(NULL, kLSSharedFileListFavoriteItems, NULL);
        if (!list) return NULL;
        CFArrayRef snapshot = LSSharedFileListCopySnapshot(list, NULL);
        CFRelease(list);
        if (!snapshot) return NULL;
        for (id item in (NSArray *)snapshot) {
            NSURL *url = (NSURL *)LSSharedFileListItemCopyResolvedURL((LSSharedFileListItemRef)item,
                kLSSharedFileListDoNotMountVolumes | kLSSharedFileListNoUserInteraction, NULL);
            if (url.isFileURL && url.path != nil) {
                NSString *title = (NSString *)LSSharedFileListItemCopyDisplayName((LSSharedFileListItemRef)item);
                [items addObject:@{@"path": url.path, @"name": title.length ? title : url.lastPathComponent}];
                [title release];
            }
            [url release];
            if (items.count >= 100) break;
        }
        CFRelease(snapshot);
#pragma clang diagnostic pop
        NSData *json = [NSJSONSerialization dataWithJSONObject:items options:0 error:NULL];
        NSString *text = [[[NSString alloc] initWithData:json encoding:NSUTF8StringEncoding] autorelease];
        return text ? strdup(text.UTF8String) : NULL;
    }
}

char *xfolderFinderTags(void) {
    @autoreleasepool {
        CFStringRef attribute = CFSTR("kMDItemUserTags");
        MDQueryRef query = MDQueryCreate(kCFAllocatorDefault, CFSTR("kMDItemUserTags == '*'"),
            (CFArrayRef)@[@"kMDItemUserTags"], NULL);
        if (!query) return NULL;
        if (!MDQueryExecute(query, kMDQuerySynchronous)) {
            CFRelease(query);
            return NULL;
        }
        CFArrayRef values = MDQueryCopyValuesOfAttribute(query, attribute);
        NSMutableSet<NSString *> *names = [NSMutableSet set];
        for (id value in (NSArray *)values) {
            if (![value isKindOfClass:NSString.class]) continue;
            NSString *name = [[value componentsSeparatedByString:@"\n"] firstObject];
            if (name.length > 0 && name.length < 240) [names addObject:name];
            if (names.count >= 100) break;
        }
        if (values) CFRelease(values);
        CFRelease(query);
        NSArray *sorted = [names.allObjects sortedArrayUsingSelector:@selector(localizedStandardCompare:)];
        NSData *json = [NSJSONSerialization dataWithJSONObject:sorted options:0 error:NULL];
        NSString *text = [[[NSString alloc] initWithData:json encoding:NSUTF8StringEncoding] autorelease];
        return text ? strdup(text.UTF8String) : NULL;
    }
}

@interface XFolderDesktopView : NSView
@property(nonatomic, retain) NSURL *folder;
@property(nonatomic, retain) NSArray<NSURL *> *contents;
@property(nonatomic) BOOL showIcons;
@property(nonatomic) BOOL clickToShow;
@property(nonatomic, retain) NSArray<NSRunningApplication *> *hiddenApps;
- (void)restoreDesktopApps;
@end

@implementation XFolderDesktopView
- (BOOL)isFlipped { return YES; }
- (void)dealloc {
    [_folder release];
    [_contents release];
    [_hiddenApps release];
    [super dealloc];
}
- (void)refreshContents {
    NSArray *items = [[NSFileManager defaultManager] contentsOfDirectoryAtURL:self.folder
        includingPropertiesForKeys:@[NSURLIsDirectoryKey]
        options:NSDirectoryEnumerationSkipsHiddenFiles error:NULL];
    self.contents = [items sortedArrayUsingComparator:^NSComparisonResult(NSURL *first, NSURL *second) {
        return [first.lastPathComponent localizedStandardCompare:second.lastPathComponent];
    }];
    [self setNeedsDisplay:YES];
}
- (NSInteger)columnCount { return MAX(1, (NSInteger)(self.bounds.size.width / 106)); }
- (void)drawRect:(NSRect)dirtyRect {
    if (!self.showIcons) return;
    NSFont *font = [NSFont systemFontOfSize:12 weight:NSFontWeightMedium];
    NSMutableParagraphStyle *paragraph = [[[NSMutableParagraphStyle alloc] init] autorelease];
    paragraph.alignment = NSTextAlignmentCenter;
    paragraph.lineBreakMode = NSLineBreakByTruncatingTail;
    NSDictionary *attributes = @{NSFontAttributeName:font, NSForegroundColorAttributeName:NSColor.whiteColor,
        NSParagraphStyleAttributeName:paragraph};
    NSInteger columns = self.columnCount;
    NSInteger visible = columns * MAX(1, (NSInteger)(self.bounds.size.height / 86));
    for (NSInteger index = 0; index < MIN((NSInteger)self.contents.count, visible); index++) {
        NSURL *item = self.contents[index];
        CGFloat x = 12 + (index % columns) * 106;
        CGFloat y = 12 + (index / columns) * 86;
        NSImage *icon = [[NSWorkspace sharedWorkspace] iconForFile:item.path];
        [icon drawInRect:NSMakeRect(x + 24, y, 48, 48) fromRect:NSZeroRect
            operation:NSCompositingOperationSourceOver fraction:1 respectFlipped:YES hints:nil];
        [[NSColor colorWithWhite:0.12 alpha:0.72] setFill];
        [[NSBezierPath bezierPathWithRoundedRect:NSMakeRect(x, y + 50, 96, 20) xRadius:5 yRadius:5] fill];
        [item.lastPathComponent drawInRect:NSMakeRect(x + 4, y + 52, 88, 16) withAttributes:attributes];
    }
}
- (void)activateXFolder {
    [NSApp activateIgnoringOtherApps:YES];
    for (NSWindow *window in NSApp.windows) {
        if ([window.title isEqualToString:@"XFolder"]) {
            [window makeKeyAndOrderFront:nil];
            break;
        }
    }
}
- (void)openFolder:(NSURL *)folder {
    [self activateXFolder];
    xfolderDesktopDirectory((char *)folder.path.fileSystemRepresentation);
}
- (void)restoreDesktopApps {
    for (NSRunningApplication *app in self.hiddenApps) {
        if (!app.terminated) [app unhide];
    }
    self.hiddenApps = nil;
}
- (void)toggleDesktopApps {
    if (self.hiddenApps.count) {
        [self restoreDesktopApps];
        return;
    }
    NSMutableArray *hidden = [NSMutableArray array];
    for (NSRunningApplication *app in NSWorkspace.sharedWorkspace.runningApplications) {
        if (app.activationPolicy == NSApplicationActivationPolicyRegular && !app.hidden &&
            ![app.bundleIdentifier isEqualToString:@"com.apple.finder"]) {
            // AppKit can report failure before the application's hidden state changes.
            [hidden addObject:app];
            [app hide];
        }
    }
    self.hiddenApps = hidden;
}
- (void)mouseDown:(NSEvent *)event {
    NSPoint point = [self convertPoint:event.locationInWindow fromView:nil];
    NSInteger column = (NSInteger)((point.x - 12) / 106);
    NSInteger row = (NSInteger)((point.y - 12) / 86);
    NSInteger itemIndex = row * self.columnCount + column;
    if (!self.showIcons || point.x < 12 || point.y < 12 || column >= self.columnCount || itemIndex < 0 ||
        itemIndex >= (NSInteger)self.contents.count || fmod(point.x - 12, 106) > 96 || fmod(point.y - 12, 86) > 70) {
        if (self.clickToShow && event.clickCount == 1) [self toggleDesktopApps];
        else if (!self.clickToShow && event.clickCount == 2) [self openFolder:self.folder];
        return;
    }
    if (event.clickCount != 2) return;
    NSURL *item = self.contents[itemIndex];
    NSNumber *directory = nil;
    [item getResourceValue:&directory forKey:NSURLIsDirectoryKey error:NULL];
    if (directory.boolValue) [self openFolder:item];
    else [[NSWorkspace sharedWorkspace] openURL:item];
}
- (NSMenu *)menuForEvent:(NSEvent *)event {
    NSMenu *menu = [[[NSMenu alloc] initWithTitle:@"XFolder"] autorelease];
    NSMenuItem *refresh = [[[NSMenuItem alloc] initWithTitle:@"刷新桌面" action:@selector(refreshFromMenu:) keyEquivalent:@""] autorelease];
    refresh.target = self;
    [menu addItem:refresh];
    NSMenuItem *show = [[[NSMenuItem alloc] initWithTitle:@"在 XFolder 中打开" action:@selector(openFromMenu:) keyEquivalent:@""] autorelease];
    show.target = self;
    [menu addItem:show];
    if (xfolderWorkspaceNames.count > 0) {
        NSMenuItem *workspaces = [[[NSMenuItem alloc] initWithTitle:@"打开工作区" action:NULL keyEquivalent:@""] autorelease];
        NSMenu *list = [[[NSMenu alloc] init] autorelease];
        for (NSString *name in xfolderWorkspaceNames) {
            NSMenuItem *item = [[[NSMenuItem alloc] initWithTitle:name action:@selector(openWorkspaceFromMenu:) keyEquivalent:@""] autorelease];
            item.target = self;
            item.representedObject = name;
            [list addItem:item];
        }
        workspaces.submenu = list;
        [menu addItem:workspaces];
    }
    if (xfolderDesktopItems.count) {
        [menu addItem:NSMenuItem.separatorItem];
        for (NSDictionary *descriptor in xfolderDesktopItems) {
            NSString *label = descriptor[@"label"];
            if (!label.length) continue;
            NSMenuItem *item = [[[NSMenuItem alloc] initWithTitle:label action:@selector(runDesktopCommand:) keyEquivalent:@""] autorelease];
            item.target = self;
            item.representedObject = descriptor[@"id"];
            [menu addItem:item];
        }
    }
    return menu;
}
- (void)runDesktopCommand:(NSMenuItem *)sender {
    [self activateXFolder];
    NSString *command = sender.representedObject;
    xfolderDesktopCommand((char *)command.UTF8String, (char *)self.folder.path.fileSystemRepresentation);
}
- (void)refreshFromMenu:(id)sender { [self refreshContents]; }
- (void)openFromMenu:(id)sender { [self openFolder:self.folder]; }
- (void)openWorkspaceFromMenu:(NSMenuItem *)sender {
    [self activateXFolder];
    NSString *name = sender.representedObject;
    xfolderDesktopWorkspace((char *)name.UTF8String);
}
@end

static NSWindow *xfolderLayer;
static XFolderDesktopView *xfolderDesktopView;

void xfolderToggleDesktop(void) {
    toMain(^{
        if (xfolderLayer.visible) [xfolderDesktopView toggleDesktopApps];
    });
}

void xfolderDesktopLayer(int enabled, const char *folder, int icons, int clickToShow) {
    @autoreleasepool {
        NSURL *url = enabled ? [NSURL fileURLWithPath:[NSString stringWithUTF8String:folder] isDirectory:YES] : nil;
        toMain(^{
            if (!enabled) {
                [xfolderDesktopView restoreDesktopApps];
                [xfolderLayer orderOut:nil];
                return;
            }
            if (!xfolderLayer) {
                NSScreen *screen = NSScreen.mainScreen;
                if (!screen) return;
                xfolderLayer = [[NSWindow alloc] initWithContentRect:screen.frame styleMask:NSWindowStyleMaskBorderless
                    backing:NSBackingStoreBuffered defer:NO screen:screen];
                xfolderLayer.opaque = NO;
                xfolderLayer.backgroundColor = [NSColor colorWithWhite:0 alpha:0.01];
                xfolderLayer.hasShadow = NO;
                xfolderLayer.level = CGWindowLevelForKey(kCGDesktopIconWindowLevelKey) + 1;
                xfolderLayer.collectionBehavior = NSWindowCollectionBehaviorStationary |
                    NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorIgnoresCycle;
                xfolderDesktopView = [[[XFolderDesktopView alloc] initWithFrame:NSMakeRect(0, 0, screen.frame.size.width, screen.frame.size.height)] autorelease];
                xfolderDesktopView.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
                xfolderLayer.contentView = xfolderDesktopView;
                [NSNotificationCenter.defaultCenter addObserverForName:NSApplicationWillTerminateNotification object:NSApp
                    queue:nil usingBlock:^(NSNotification *note) { [xfolderDesktopView restoreDesktopApps]; }];
            }
            xfolderDesktopView.folder = url;
            xfolderDesktopView.showIcons = icons != 0;
            if (xfolderDesktopView.clickToShow && !clickToShow) [xfolderDesktopView restoreDesktopApps];
            xfolderDesktopView.clickToShow = clickToShow != 0;
            [xfolderDesktopView refreshContents];
            [xfolderLayer orderFront:nil];
        });
    }
}

@interface XFolderTouchBarTarget : NSObject <NSTouchBarDelegate>
- (void)runTouchItem:(NSButton *)button;
@end

@implementation XFolderTouchBarTarget
- (NSTouchBarItem *)touchBar:(NSTouchBar *)bar makeItemForIdentifier:(NSTouchBarItemIdentifier)identifier {
    NSCustomTouchBarItem *item = [[[NSCustomTouchBarItem alloc] initWithIdentifier:identifier] autorelease];
    NSDictionary *names = @{@"workspaces":@"工作区", @"search":@"搜索", @"shelf":@"暂存架"};
    NSDictionary *codes = @{@"workspaces":@(-1), @"search":@(-2), @"shelf":@(-3)};
    NSButton *button = [NSButton buttonWithTitle:names[identifier] target:self action:@selector(runTouchItem:)];
    button.tag = [codes[identifier] integerValue];
    item.view = button;
    item.customizationLabel = names[identifier];
    return item;
}
- (void)runTouchItem:(NSButton *)button { xfolderGlobalCommand((int)button.tag); }
@end

void xfolderTouchBar(int enabled, int customize) {
    toMain(^{
        static NSTouchBar *bar;
        static XFolderTouchBarTarget *target;
        if (enabled && !bar) {
            bar = [[NSTouchBar alloc] init];
            target = [[XFolderTouchBarTarget alloc] init];
            bar.delegate = target;
            bar.customizationIdentifier = @"dev.xfolder.touchbar";
            bar.defaultItemIdentifiers = @[@"workspaces", @"search", @"shelf"];
            bar.customizationAllowedItemIdentifiers = @[@"workspaces", @"search", @"shelf",
                NSTouchBarItemIdentifierFlexibleSpace, NSTouchBarItemIdentifierFixedSpaceSmall];
        }
        for (NSWindow *window in NSApp.windows) {
            if ([window.title isEqualToString:@"XFolder"]) window.touchBar = enabled ? bar : nil;
        }
        if (customize && enabled) [NSApp toggleTouchBarCustomizationPalette:nil];
    });
}
