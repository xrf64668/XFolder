#import <Cocoa/Cocoa.h>

int xfolderSetItemIcon(const char *name, const char *image) {
    @autoreleasepool {
        NSString *path = [NSString stringWithUTF8String:name];
        NSString *imagePath = [NSString stringWithUTF8String:image];
        if (path == nil || imagePath == nil) {
            return 0;
        }
        NSImage *icon = imagePath.length ? [[[NSImage alloc] initWithContentsOfFile:imagePath] autorelease] : nil;
        if (imagePath.length && icon == nil) {
            return 0;
        }
        __block BOOL saved = NO;
        void (^setIcon)(void) = ^{
            saved = [[NSWorkspace sharedWorkspace] setIcon:icon forFile:path options:0];
        };
        if ([NSThread isMainThread]) {
            setIcon();
        } else {
            dispatch_sync(dispatch_get_main_queue(), setIcon);
        }
        return saved ? 1 : 0;
    }
}

void *xfolderCopyIcon(const char *name, int *size) {
    __block void *bytes = NULL;
    void (^readIcon)(void) = ^{
        @autoreleasepool {
            NSString *path = [NSString stringWithUTF8String:name];
            NSImage *icon = [[NSWorkspace sharedWorkspace] iconForFile:path];
            NSBitmapImageRep *bitmap = [[[NSBitmapImageRep alloc] initWithBitmapDataPlanes:NULL pixelsWide:54 pixelsHigh:54
                bitsPerSample:8 samplesPerPixel:4 hasAlpha:YES isPlanar:NO colorSpaceName:NSDeviceRGBColorSpace bytesPerRow:0 bitsPerPixel:0] autorelease];
            NSGraphicsContext *context = [NSGraphicsContext graphicsContextWithBitmapImageRep:bitmap];
            [NSGraphicsContext saveGraphicsState];
            [NSGraphicsContext setCurrentContext:context];
            [icon drawInRect:NSMakeRect(0,0,54,54) fromRect:NSZeroRect operation:NSCompositingOperationCopy fraction:1];
            [NSGraphicsContext restoreGraphicsState];
            NSData *png = [bitmap representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
            if (png.length && png.length <= 262144) {
                bytes = malloc(png.length);
                if (bytes) {
                    memcpy(bytes, png.bytes, png.length);
                    *size = (int)png.length;
                }
            }
        }
    };
    if ([NSThread isMainThread]) readIcon();
    else dispatch_sync(dispatch_get_main_queue(), readIcon);
    return bytes;
}
