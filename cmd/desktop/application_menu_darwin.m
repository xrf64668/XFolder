#import <Cocoa/Cocoa.h>
#import <objc/runtime.h>

extern void xfolderApplicationMenuCommand(char *command);

void xfolderToggleWindowFill(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        static char restoreFrameKey;
        NSWindow *window = NSApp.keyWindow;
        NSScreen *screen = window.screen;
        if (!screen || !(window.styleMask & NSWindowStyleMaskResizable) ||
            (window.styleMask & NSWindowStyleMaskFullScreen)) return;

        NSRect frame = window.frame;
        NSRect available = screen.visibleFrame;
        if (NSEqualRects(NSIntegralRect(frame), NSIntegralRect(available))) {
            NSValue *restoreFrame = objc_getAssociatedObject(window, &restoreFrameKey);
            if (!restoreFrame) return;
            NSRect restored = [window constrainFrameRect:restoreFrame.rectValue toScreen:screen];
            objc_setAssociatedObject(window, &restoreFrameKey, nil, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
            [window setFrame:restored display:YES];
        } else {
            objc_setAssociatedObject(window, &restoreFrameKey, [NSValue valueWithRect:frame], OBJC_ASSOCIATION_RETAIN_NONATOMIC);
            [window setFrame:available display:YES];
        }
    });
}

@interface XFolderApplicationMenu : NSObject <NSMenuDelegate, NSMenuItemValidation>
@property(nonatomic, retain) NSArray<NSDictionary *> *pendingGroups;
@property(nonatomic) NSInteger openMenus;
- (void)applyGroups:(NSArray<NSDictionary *> *)groups;
@end

static void setShortcut(NSMenuItem *item, NSString *shortcut) {
    NSArray<NSString *> *parts = [shortcut componentsSeparatedByString:@"+"];
    if (parts.count < 2) return;
    NSString *code = parts.lastObject;
    NSDictionary<NSString *, NSString *> *symbols = @{
        @"Space": @" ", @"Period": @".", @"Comma": @",", @"BracketLeft": @"[", @"BracketRight": @"]",
        @"Backspace": [NSString stringWithFormat:@"%C", (unichar)NSBackspaceCharacter],
        @"ArrowUp": [NSString stringWithFormat:@"%C", (unichar)NSUpArrowFunctionKey],
        @"ArrowDown": [NSString stringWithFormat:@"%C", (unichar)NSDownArrowFunctionKey],
        @"ArrowLeft": [NSString stringWithFormat:@"%C", (unichar)NSLeftArrowFunctionKey],
        @"ArrowRight": [NSString stringWithFormat:@"%C", (unichar)NSRightArrowFunctionKey],
    };
    NSString *key = symbols[code];
    if (!key && ([code hasPrefix:@"Key"] || [code hasPrefix:@"Digit"])) {
        key = [[code substringFromIndex:code.length - 1] lowercaseString];
    } else if (!key && [code hasPrefix:@"F"]) {
        NSInteger number = [[code substringFromIndex:1] integerValue];
        if (number >= 1 && number <= 20) key = [NSString stringWithFormat:@"%C", (unichar)(NSF1FunctionKey + number - 1)];
    }
    if (!key) return;
    NSEventModifierFlags modifiers = 0;
    for (NSString *part in parts) {
        if ([part isEqualToString:@"Meta"]) modifiers |= NSEventModifierFlagCommand;
        if ([part isEqualToString:@"Ctrl"]) modifiers |= NSEventModifierFlagControl;
        if ([part isEqualToString:@"Alt"]) modifiers |= NSEventModifierFlagOption;
        if ([part isEqualToString:@"Shift"]) modifiers |= NSEventModifierFlagShift;
    }
    item.keyEquivalent = key;
    item.keyEquivalentModifierMask = modifiers;
}

@implementation XFolderApplicationMenu
- (void)runCommand:(NSMenuItem *)item {
    NSEvent *event = NSApp.currentEvent;
    if (event.type == NSEventTypeKeyDown && event.isARepeat) return;
    NSString *command = item.representedObject[@"id"];
    xfolderApplicationMenuCommand((char *)command.UTF8String);
}

- (void)openGuide:(id)sender {
    NSURL *guide = [NSBundle.mainBundle URLForResource:@"README" withExtension:@"md"];
    if (guide && ![NSWorkspace.sharedWorkspace openURL:guide]) {
        NSURL *textEdit = [NSWorkspace.sharedWorkspace URLForApplicationWithBundleIdentifier:@"com.apple.TextEdit"];
        if (textEdit) {
            [NSWorkspace.sharedWorkspace openURLs:@[guide] withApplicationAtURL:textEdit
                configuration:[NSWorkspaceOpenConfiguration configuration] completionHandler:nil];
        }
    }
}

- (void)toggleFullscreen:(id)sender {
    [NSApp.keyWindow toggleFullScreen:sender];
}

- (BOOL)validateMenuItem:(NSMenuItem *)item {
    if (item.action == @selector(runCommand:)) return ![item.representedObject[@"disabled"] boolValue];
    if (item.action == @selector(openGuide:)) return [NSBundle.mainBundle URLForResource:@"README" withExtension:@"md"] != nil;
    if (item.action == @selector(toggleFullscreen:)) {
        NSWindow *window = NSApp.keyWindow;
        item.title = (window.styleMask & NSWindowStyleMaskFullScreen) ? @"退出全屏幕" : @"进入全屏幕";
        return window != nil && (window.styleMask & NSWindowStyleMaskResizable) != 0;
    }
    return YES;
}

- (NSMenuItem *)menuItem:(NSDictionary *)entry {
    if ([entry[@"separator"] boolValue]) return NSMenuItem.separatorItem;
    NSString *title = entry[@"label"];
    NSMenuItem *item = [[[NSMenuItem alloc] initWithTitle:title action:nil keyEquivalent:@""] autorelease];
    if ([entry[@"icon"] length]) {
        item.image = [NSImage imageWithSystemSymbolName:entry[@"icon"] accessibilityDescription:nil];
#if defined(__MAC_27_0) && __MAC_OS_X_VERSION_MAX_ALLOWED >= __MAC_27_0
        if (@available(macOS 27.0, *)) item.preferredImageVisibility = NSMenuItemImageVisibilityVisible;
#endif
    }
    if ([entry[@"checked"] boolValue]) item.state = NSControlStateValueOn;
    NSArray *children = entry[@"children"];
    if (children.count) {
        NSMenu *submenu = [[[NSMenu alloc] initWithTitle:title] autorelease];
        for (NSDictionary *child in children) [submenu addItem:[self menuItem:child]];
        item.submenu = submenu;
        return item;
    }
    NSString *role = entry[@"role"];
    if ([role isEqualToString:@"guide"]) {
        item.target = self;
        item.action = @selector(openGuide:);
    } else if ([role isEqualToString:@"fullscreen"]) {
        item.target = self;
        item.action = @selector(toggleFullscreen:);
    } else if (role.length) {
        item.action = NSSelectorFromString(role);
    } else {
        item.target = self;
        item.action = @selector(runCommand:);
        item.representedObject = entry;
    }
    item.enabled = ![entry[@"disabled"] boolValue];
    setShortcut(item, entry[@"key"]);
    return item;
}

- (void)configureAppMenu:(NSMenu *)appMenu settings:(NSDictionary *)settings {
    static NSMenu *configured;
    if (configured == appMenu) {
        [appMenu itemWithTitle:@"设置…"].representedObject = settings;
        return;
    }
    configured = appMenu;
    for (NSMenuItem *item in appMenu.itemArray) {
        NSString *action = NSStringFromSelector(item.action);
        if ([action isEqualToString:@"Quit"] || [action isEqualToString:@"terminate:"]) item.title = @"退出 XFolder";
        if ([action isEqualToString:@"hide:"]) item.title = @"隐藏 XFolder";
        if ([action isEqualToString:@"hideOtherApplications:"]) item.title = @"隐藏其他应用";
        if ([action isEqualToString:@"unhideAllApplications:"]) item.title = @"显示全部";
    }
    NSMenuItem *about = [self menuItem:@{@"label": @"关于 XFolder", @"role": @"orderFrontStandardAboutPanel:"}];
    NSMenuItem *settingsItem = [self menuItem:settings];
    setShortcut(settingsItem, @"Meta+Comma");
    [appMenu insertItem:NSMenuItem.separatorItem atIndex:0];
    [appMenu insertItem:settingsItem atIndex:0];
    [appMenu insertItem:about atIndex:0];
}

- (void)applyGroups:(NSArray<NSDictionary *> *)groups {
    if (self.openMenus) {
        self.pendingGroups = groups;
        return;
    }
    self.pendingGroups = nil;
    NSMenu *mainMenu = NSApp.mainMenu;
    if (!mainMenu.numberOfItems) return;
    [self configureAppMenu:[mainMenu itemAtIndex:0].submenu settings:groups.firstObject[@"settings"]];
    NSInteger index = 1;
    for (NSDictionary *group in groups) {
        NSString *title = group[@"label"];
        NSMenuItem *item = [mainMenu itemWithTitle:title];
        if (!item) {
            NSString *oldTitle = group[@"role"];
            NSMenuItem *oldItem = oldTitle ? [mainMenu itemWithTitle:oldTitle] : nil;
            if (oldItem) [mainMenu removeItem:oldItem];
            item = [[[NSMenuItem alloc] initWithTitle:title action:nil keyEquivalent:@""] autorelease];
            item.submenu = [[[NSMenu alloc] initWithTitle:title] autorelease];
            item.submenu.delegate = self;
            [mainMenu insertItem:item atIndex:index];
        }
        NSMenu *submenu = item.submenu;
        [submenu removeAllItems];
        for (NSDictionary *entry in group[@"children"]) [submenu addItem:[self menuItem:entry]];
        if ([group[@"role"] isEqualToString:@"Window"]) {
            NSApp.windowsMenu = submenu;
            for (NSWindow *window in NSApp.windows) {
                if (window.title.length && (window.isVisible || window.isMiniaturized)) {
                    [NSApp changeWindowsItem:window title:window.title filename:NO];
                }
            }
        }
        if ([group[@"role"] isEqualToString:@"Help"]) NSApp.helpMenu = submenu;
        index++;
    }
}

- (void)menuWillOpen:(NSMenu *)menu { self.openMenus++; }

- (void)menuDidClose:(NSMenu *)menu {
    self.openMenus = MAX(0, self.openMenus - 1);
    dispatch_async(dispatch_get_main_queue(), ^{
        NSArray *groups = [[self.pendingGroups retain] autorelease];
        if (groups && !self.openMenus) [self applyGroups:groups];
    });
}
@end

void xfolderSetApplicationMenu(const char *json) {
    @autoreleasepool {
        NSData *data = [[NSString stringWithUTF8String:json] dataUsingEncoding:NSUTF8StringEncoding];
        NSArray *groups = [NSJSONSerialization JSONObjectWithData:data options:0 error:NULL];
        if (![groups isKindOfClass:NSArray.class]) return;
        dispatch_async(dispatch_get_main_queue(), ^{
            static XFolderApplicationMenu *menu;
            if (!menu) menu = [XFolderApplicationMenu new];
            [menu applyGroups:groups];
        });
    }
}
