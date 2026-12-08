#import <Cocoa/Cocoa.h>

void xfolderSharePaths(const char *json) {
    @autoreleasepool {
        NSData *data = [[NSString stringWithUTF8String:json] dataUsingEncoding:NSUTF8StringEncoding];
        NSArray<NSString *> *paths = [NSJSONSerialization JSONObjectWithData:data options:0 error:NULL];
        if (![paths isKindOfClass:NSArray.class]) return;
        dispatch_async(dispatch_get_main_queue(), ^{
            static NSSharingServicePicker *picker;
            NSWindow *window = NSApp.keyWindow;
            if (!window.contentView) return;
            NSMutableArray<NSURL *> *items = [NSMutableArray array];
            for (NSString *path in paths) {
                [items addObject:[NSURL fileURLWithPath:path]];
            }
            [picker release];
            picker = [[NSSharingServicePicker alloc] initWithItems:items];
            NSRect frame = window.contentView.bounds;
            NSRect anchor = NSMakeRect(NSMidX(frame), NSMaxY(frame) - 48, 1, 1);
            [picker showRelativeToRect:anchor ofView:window.contentView preferredEdge:NSMinYEdge];
        });
    }
}
