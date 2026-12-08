#import <Cocoa/Cocoa.h>

int xfolderPerformFileService(const char *name, const char *pathsJSON) {
    __block int result = -1;
    void (^perform)(void) = ^{
        @autoreleasepool {
            NSString *title = [NSString stringWithUTF8String:name];
            NSData *data = [[NSString stringWithUTF8String:pathsJSON] dataUsingEncoding:NSUTF8StringEncoding];
            NSArray<NSString *> *paths = data ? [NSJSONSerialization JSONObjectWithData:data options:0 error:NULL] : nil;
            if (title.length == 0 || ![paths isKindOfClass:NSArray.class] || paths.count == 0) return;

            NSMutableArray<NSURL *> *items = [NSMutableArray arrayWithCapacity:paths.count];
            for (NSString *path in paths) {
                if (![path isKindOfClass:NSString.class] || !path.isAbsolutePath) return;
                [items addObject:[NSURL fileURLWithPath:path]];
            }

            // AppKit writes both modern file URLs and the legacy filename-list representation.
            NSPasteboard *pasteboard = [NSPasteboard pasteboardWithUniqueName];
            if (!pasteboard) return;
            [pasteboard clearContents];
            if ([pasteboard writeObjects:items]) result = NSPerformService(title, pasteboard) ? 1 : 0;
            [pasteboard releaseGlobally];
        }
    };
    if (NSThread.isMainThread) perform();
    else dispatch_sync(dispatch_get_main_queue(), perform);
    return result;
}
