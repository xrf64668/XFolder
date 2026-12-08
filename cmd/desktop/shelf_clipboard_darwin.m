#import <Cocoa/Cocoa.h>

static NSData *filePathsJSON(NSPasteboard *pasteboard) {
    NSArray<NSURL *> *urls = [pasteboard readObjectsForClasses:@[[NSURL class]]
        options:@{NSPasteboardURLReadingFileURLsOnlyKey: @YES}];
    if (!urls.count || urls.count > 1024) return nil;
    NSMutableArray<NSString *> *paths = [NSMutableArray arrayWithCapacity:urls.count];
    for (NSURL *url in urls) {
        if (!url.isFileURL || (url.host.length && ![url.host isEqualToString:@"localhost"]) || !url.path.isAbsolutePath) return nil;
        [paths addObject:url.path];
    }
    NSData *data = [NSJSONSerialization dataWithJSONObject:paths options:0 error:NULL];
    return data.length <= 1024 * 1024 ? data : nil;
}

static void *copyPasteboardData(NSData *data, int *size) {
    if (!data.length) return NULL;
    void *bytes = malloc(data.length);
    if (bytes) {
        memcpy(bytes, data.bytes, data.length);
        *size = (int)data.length;
    }
    return bytes;
}

void *xfolderClipboardFiles(int fromDrag, int *size) {
    __block void *bytes = NULL;
    void (^readFiles)(void) = ^{
        @autoreleasepool {
            NSPasteboard *pasteboard = fromDrag ? [NSPasteboard pasteboardWithName:NSPasteboardNameDrag]
                                              : NSPasteboard.generalPasteboard;
            bytes = copyPasteboardData(filePathsJSON(pasteboard), size);
        }
    };
    if ([NSThread isMainThread]) readFiles();
    else dispatch_sync(dispatch_get_main_queue(), readFiles);
    return bytes;
}

void *xfolderClipboardPNG(int *size) {
    __block void *bytes = NULL;
    void (^readImage)(void) = ^{
        @autoreleasepool {
            NSPasteboard *pasteboard = NSPasteboard.generalPasteboard;
            NSData *data = [pasteboard dataForType:NSPasteboardTypePNG];
            if (!data) {
                NSData *tiff = [pasteboard dataForType:NSPasteboardTypeTIFF];
                if (tiff.length && tiff.length <= 64 * 1024 * 1024) {
                    NSBitmapImageRep *image = [NSBitmapImageRep imageRepWithData:tiff];
                    if (image.pixelsWide <= 8192 && image.pixelsHigh <= 8192) {
                        data = [image representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
                    }
                }
            }
            if (data.length && data.length <= 64 * 1024 * 1024) {
                bytes = copyPasteboardData(data, size);
            }
        }
    };
    if ([NSThread isMainThread]) readImage();
    else dispatch_sync(dispatch_get_main_queue(), readImage);
    return bytes;
}
