#import <Cocoa/Cocoa.h>
#import <QuickLookThumbnailing/QuickLookThumbnailing.h>
#import <QuickLookUI/QuickLookUI.h>
#include <string.h>

@interface XFolderThumbnailResult : NSObject {
    dispatch_semaphore_t _ready;
}
@property (nonatomic, readonly) dispatch_semaphore_t ready;
@property (nonatomic, retain) NSData *png;
@end

@implementation XFolderThumbnailResult
- (instancetype)init {
    self = [super init];
    if (self) _ready = dispatch_semaphore_create(0);
    return self;
}
- (dispatch_semaphore_t)ready { return _ready; }
- (void)dealloc {
    dispatch_release(_ready);
    [_png release];
    [super dealloc];
}
@end

char *xfolderPreviewThumbnail(const char *path) {
    @autoreleasepool {
        NSURL *url = [NSURL fileURLWithFileSystemRepresentation:path isDirectory:NO relativeToURL:nil];
        if (!url) return NULL;
        QLThumbnailGenerator *generator = QLThumbnailGenerator.sharedGenerator;
        QLThumbnailGenerationRequest *request = [[[QLThumbnailGenerationRequest alloc]
            initWithFileAtURL:url size:CGSizeMake(1024, 768) scale:1
            representationTypes:QLThumbnailGenerationRequestRepresentationTypeThumbnail] autorelease];
        XFolderThumbnailResult *result = [[[XFolderThumbnailResult alloc] init] autorelease];
        [generator generateBestRepresentationForRequest:request
            completionHandler:^(QLThumbnailRepresentation *representation, NSError *error) {
                @autoreleasepool {
                    CGImageRef image = representation.CGImage;
                    if (image) {
                        NSBitmapImageRep *bitmap = [[[NSBitmapImageRep alloc] initWithCGImage:image] autorelease];
                        result.png = [bitmap representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
                    }
                    dispatch_semaphore_signal(result.ready);
                }
            }];
        if (dispatch_semaphore_wait(result.ready, dispatch_time(DISPATCH_TIME_NOW, 4 * NSEC_PER_SEC))) {
            [generator cancelRequest:request];
            return NULL;
        }
        if (result.png.length == 0 || result.png.length > 4 * 1024 * 1024) return NULL;
        NSString *base64 = [result.png base64EncodedStringWithOptions:0];
        return strdup([@"data:image/png;base64," stringByAppendingString:base64].UTF8String);
    }
}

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
