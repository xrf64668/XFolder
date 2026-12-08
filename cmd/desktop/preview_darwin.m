#import <Cocoa/Cocoa.h>
#import <QuickLookUI/QuickLookUI.h>

@interface XFolderPreviewItem : NSObject <QLPreviewItem>
@property (nonatomic, retain) NSURL *previewItemURL;
@end

@implementation XFolderPreviewItem
- (void)dealloc {
    [_previewItemURL release];
    [super dealloc];
}
@end

@interface XFolderPreviewPanel : NSPanel
@end

@implementation XFolderPreviewPanel
- (BOOL)performKeyEquivalent:(NSEvent *)event {
    if (event.type == NSEventTypeKeyDown && (event.keyCode == 49 || event.keyCode == 53)) {
        [self orderOut:nil];
        return YES;
    }
    return [super performKeyEquivalent:event];
}
@end

void xfolderQuickLook(const char *path) {
    NSURL *url = [[NSURL alloc] initFileURLWithFileSystemRepresentation:path isDirectory:NO relativeToURL:nil];
    if (!url) return;
    dispatch_async(dispatch_get_main_queue(), ^{
        static XFolderPreviewPanel *panel;
        static QLPreviewView *preview;
        static NSURL *currentURL;
        if (panel.isVisible && [currentURL isEqual:url]) {
            [panel orderOut:nil];
            return;
        }
        if (!panel) {
            NSRect frame = NSMakeRect(0, 0, 660, 480);
            panel = [[XFolderPreviewPanel alloc] initWithContentRect:frame
                styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskResizable
                backing:NSBackingStoreBuffered defer:NO];
            panel.releasedWhenClosed = NO;
            panel.minSize = NSMakeSize(320, 240);
            preview = [[QLPreviewView alloc] initWithFrame:frame style:QLPreviewViewStyleNormal];
            preview.shouldCloseWithWindow = NO;
            panel.contentView = preview;
            [panel center];
        }
        [currentURL release];
        currentURL = [url retain];
        XFolderPreviewItem *item = [[XFolderPreviewItem alloc] init];
        item.previewItemURL = url;
        preview.previewItem = item;
        [item release];
        panel.title = url.lastPathComponent;
        [panel makeKeyAndOrderFront:nil];
    });
    [url release];
}
