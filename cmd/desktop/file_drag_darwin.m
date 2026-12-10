#import <Cocoa/Cocoa.h>
#include <string.h>

extern void xfolderFileDragEnded(int sequence);

static NSEvent *lastMouseDrag;

@interface XFolderFileDragSource : NSObject <NSDraggingSource>
@property(nonatomic) int sequence;
@end

@implementation XFolderFileDragSource
- (NSDragOperation)draggingSession:(NSDraggingSession *)session sourceOperationMaskForDraggingContext:(NSDraggingContext)context {
    return context == NSDraggingContextWithinApplication ? NSDragOperationCopy | NSDragOperationMove : NSDragOperationCopy;
}

- (void)draggingSession:(NSDraggingSession *)session endedAtPoint:(NSPoint)point operation:(NSDragOperation)operation {
    int sequence = self.sequence;
    self.sequence = 0;
    xfolderFileDragEnded(sequence);
}
@end

void xfolderInstallFileDrag(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        static id monitor;
        if (monitor) return;
        monitor = [NSEvent addLocalMonitorForEventsMatchingMask:
            NSEventMaskLeftMouseDown | NSEventMaskLeftMouseDragged | NSEventMaskLeftMouseUp handler:^NSEvent *(NSEvent *event) {
                [lastMouseDrag release];
                lastMouseDrag = event.type == NSEventTypeLeftMouseDragged ? [event retain] : nil;
                return event;
            }];
    });
}

int xfolderStartFileDrag(const char *json, int sequence) {
    __block int started = 0;
    void (^start)(void) = ^{
        @autoreleasepool {
            NSEvent *event = [[lastMouseDrag retain] autorelease];
            NSWindow *window = event.window;
            if (!window.isKeyWindow || !([NSEvent pressedMouseButtons] & 1) ||
                NSProcessInfo.processInfo.systemUptime - event.timestamp > 1.5) return;
            static XFolderFileDragSource *source;
            if (!source) source = [[XFolderFileDragSource alloc] init];
            if (source.sequence) return;

            NSData *data = [NSData dataWithBytes:json length:strlen(json)];
            NSArray<NSString *> *paths = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
            if (![paths isKindOfClass:NSArray.class] || !paths.count) return;
            NSView *view = window.contentView;
            NSPoint point = [view convertPoint:event.locationInWindow fromView:nil];
            NSRect imageFrame = NSMakeRect(point.x - 18, point.y - 18, 36, 36);
            NSMutableArray<NSDraggingItem *> *items = [NSMutableArray arrayWithCapacity:paths.count];
            for (NSString *path in paths) {
                NSURL *url = [NSURL fileURLWithPath:path];
                NSDraggingItem *item = [[[NSDraggingItem alloc] initWithPasteboardWriter:url] autorelease];
                NSImage *icon = [NSWorkspace.sharedWorkspace iconForFile:path];
                [item setDraggingFrame:imageFrame contents:icon];
                [items addObject:item];
            }
            source.sequence = sequence;
            NSDraggingSession *session = [view beginDraggingSessionWithItems:items event:event source:source];
            if (!session) {
                source.sequence = 0;
                return;
            }
            session.draggingFormation = NSDraggingFormationList;
            started = 1;
        }
    };
    if (NSThread.isMainThread) start();
    else dispatch_sync(dispatch_get_main_queue(), start);
    return started;
}
