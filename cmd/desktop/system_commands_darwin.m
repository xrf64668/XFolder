#import <Cocoa/Cocoa.h>
#import <Carbon/Carbon.h>

extern void xfolderGlobalCommand(int index);
extern void xfolderDisplayAccessibilityChanged(int motion, int transparency);

static EventHotKeyRef hotKeys[32];
static BOOL backgroundKeys[32];
static EventHandlerRef hotKeyHandler;
static NSStatusItem *menuBarItem;

static void bringXFolderForward(void) {
    [NSApp activateIgnoringOtherApps:YES];
    for (NSWindow *window in NSApp.windows) {
        if ([window.title isEqualToString:@"XFolder"]) {
            [window makeKeyAndOrderFront:nil];
            return;
        }
    }
}

static OSStatus onHotKey(EventHandlerCallRef next, EventRef event, void *context) {
    EventHotKeyID key;
    if (GetEventParameter(event, kEventParamDirectObject, typeEventHotKeyID, NULL, sizeof(key), NULL, &key) != noErr ||
        key.signature != 'XFld') {
        return eventNotHandledErr;
    }
    if (key.id >= 32 || !backgroundKeys[key.id]) bringXFolderForward();
    xfolderGlobalCommand((int)key.id);
    return noErr;
}

static void onMainThread(void (^task)(void)) {
    if ([NSThread isMainThread]) {
        task();
    } else {
        dispatch_sync(dispatch_get_main_queue(), task);
    }
}

void xfolderRequestAccessibility(void) {
    onMainThread(^{
        NSDictionary *options = @{(NSString *)kAXTrustedCheckOptionPrompt: @YES};
        AXIsProcessTrustedWithOptions((CFDictionaryRef)options);
    });
}

@interface XFolderAccessibilityObserver : NSObject
- (void)displayOptionsChanged:(NSNotification *)notification;
@end

@implementation XFolderAccessibilityObserver
- (void)displayOptionsChanged:(NSNotification *)notification {
    NSWorkspace *workspace = NSWorkspace.sharedWorkspace;
    xfolderDisplayAccessibilityChanged(workspace.accessibilityDisplayShouldReduceMotion,
                                      workspace.accessibilityDisplayShouldReduceTransparency);
}
@end

void xfolderWatchDisplayAccessibility(int *motion, int *transparency) {
    onMainThread(^{
        static XFolderAccessibilityObserver *observer;
        NSWorkspace *workspace = NSWorkspace.sharedWorkspace;
        if (!observer) {
            observer = [[XFolderAccessibilityObserver alloc] init];
            [workspace.notificationCenter addObserver:observer selector:@selector(displayOptionsChanged:)
                name:NSWorkspaceAccessibilityDisplayOptionsDidChangeNotification object:nil];
        }
        *motion = workspace.accessibilityDisplayShouldReduceMotion;
        *transparency = workspace.accessibilityDisplayShouldReduceTransparency;
    });
}

int xfolderRegisterKeys(const UInt32 *codes, const UInt32 *modifiers, const UInt32 *background, int count) {
    __block OSStatus result = noErr;
    onMainThread(^{
        if (!hotKeyHandler && count > 0) {
            EventTypeSpec spec = {kEventClassKeyboard, kEventHotKeyPressed};
            result = InstallApplicationEventHandler(onHotKey, 1, &spec, NULL, &hotKeyHandler);
            if (result != noErr) {
                return;
            }
        }
        for (int index = 0; index < 32; index++) {
            if (hotKeys[index]) {
                UnregisterEventHotKey(hotKeys[index]);
                hotKeys[index] = NULL;
            }
        }
        for (int index = 0; index < count && index < 32; index++) {
            EventHotKeyID key = {'XFld', (UInt32)index};
            backgroundKeys[index] = background[index] != 0;
            result = RegisterEventHotKey(codes[index], modifiers[index], key, GetApplicationEventTarget(), 0, &hotKeys[index]);
            if (result != noErr) {
                break;
            }
        }
    });
    return (int)result;
}

@interface XFolderMenuBarTarget : NSObject
- (void)showWorkspaces:(id)sender;
@end

@implementation XFolderMenuBarTarget
- (void)showWorkspaces:(id)sender {
    bringXFolderForward();
    xfolderGlobalCommand(-1);
}
@end

void xfolderMenuBar(int enabled, const char *title) {
    @autoreleasepool {
        NSString *text = [NSString stringWithUTF8String:title];
        onMainThread(^{
            if (!enabled) {
                if (menuBarItem) {
                    [[NSStatusBar systemStatusBar] removeStatusItem:menuBarItem];
                    [menuBarItem release];
                    menuBarItem = nil;
                }
                return;
            }
            if (!menuBarItem) {
                menuBarItem = [[[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength] retain];
                static XFolderMenuBarTarget *target;
                if (!target) {
                    target = [[XFolderMenuBarTarget alloc] init];
                }
                NSMenu *menu = [[[NSMenu alloc] initWithTitle:@"XFolder"] autorelease];
                NSMenuItem *show = [[[NSMenuItem alloc] initWithTitle:@"显示工作区" action:@selector(showWorkspaces:) keyEquivalent:@""] autorelease];
                show.target = target;
                [menu addItem:show];
                menuBarItem.menu = menu;
            }
            menuBarItem.button.title = text.length ? text : @"XFolder";
        });
    }
}
