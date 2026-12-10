#import <Cocoa/Cocoa.h>
#import <AVFoundation/AVFoundation.h>
#import <ImageIO/ImageIO.h>
#import <PDFKit/PDFKit.h>
#import <QuickLookThumbnailing/QuickLookThumbnailing.h>
#import <QuickLookUI/QuickLookUI.h>
#import <Vision/Vision.h>
#include <string.h>

@interface XFolderThumbnailResult : NSObject {
    dispatch_semaphore_t _ready;
}
@property (nonatomic, readonly) dispatch_semaphore_t ready;
@property (nonatomic, retain) NSBitmapImageRep *bitmap;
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
    [_bitmap release];
    [super dealloc];
}
@end

static NSBitmapImageRep *previewThumbnail(NSURL *url, int pixels) {
    QLThumbnailGenerator *generator = QLThumbnailGenerator.sharedGenerator;
    QLThumbnailGenerationRequest *request = [[[QLThumbnailGenerationRequest alloc]
        initWithFileAtURL:url size:CGSizeMake(pixels, pixels) scale:1
        representationTypes:QLThumbnailGenerationRequestRepresentationTypeThumbnail] autorelease];
    XFolderThumbnailResult *result = [[[XFolderThumbnailResult alloc] init] autorelease];
    [generator generateBestRepresentationForRequest:request
        completionHandler:^(QLThumbnailRepresentation *representation, NSError *error) {
            @autoreleasepool {
                CGImageRef image = representation.CGImage;
                if (image) {
                    result.bitmap = [[[NSBitmapImageRep alloc] initWithCGImage:image] autorelease];
                }
                dispatch_semaphore_signal(result.ready);
            }
        }];
    if (dispatch_semaphore_wait(result.ready, dispatch_time(DISPATCH_TIME_NOW, 4 * NSEC_PER_SEC))) {
        [generator cancelRequest:request];
        return nil;
    }
    return result.bitmap;
}

static char *previewDataURL(NSBitmapImageRep *bitmap) {
    if (!bitmap) return NULL;
    NSUInteger limit = 4 * 1024 * 1024;
    NSData *data = [bitmap representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
    NSString *prefix = @"data:image/png;base64,";
    if (data.length > limit) {
        data = [bitmap representationUsingType:NSBitmapImageFileTypeJPEG properties:@{NSImageCompressionFactor: @0.9}];
        prefix = @"data:image/jpeg;base64,";
    }
    if (data.length == 0 || data.length > limit) return NULL;
    return strdup([prefix stringByAppendingString:[data base64EncodedStringWithOptions:0]].UTF8String);
}

char *xfolderPreviewThumbnail(const char *path, int pixels) {
    @autoreleasepool {
        NSURL *url = [NSURL fileURLWithFileSystemRepresentation:path isDirectory:NO relativeToURL:nil];
        return url ? previewDataURL(previewThumbnail(url, pixels)) : NULL;
    }
}

static NSImage *previewPDFPageImage(PDFPage *page) {
    NSSize size = [page boundsForBox:kPDFDisplayBoxCropBox].size;
    if (size.width <= 0 || size.height <= 0) return nil;
    CGFloat scale = 2304.0 / MAX(size.width, size.height);
    return [page thumbnailOfSize:NSMakeSize(MAX(1, size.width * scale), MAX(1, size.height * scale))
        forBox:kPDFDisplayBoxCropBox];
}

char *xfolderPreviewPDFPage(const char *path, int index, int *count) {
    @autoreleasepool {
        NSURL *url = [NSURL fileURLWithFileSystemRepresentation:path isDirectory:NO relativeToURL:nil];
        PDFDocument *document = url ? [[[PDFDocument alloc] initWithURL:url] autorelease] : nil;
        if (!document || document.isLocked) return NULL;
        *count = (int)document.pageCount;
        if (index < 0 || index >= *count) return NULL;
        NSImage *image = previewPDFPageImage([document pageAtIndex:index]);
        CGImageRef pixels = [image CGImageForProposedRect:NULL context:nil hints:nil];
        return pixels ? previewDataURL([[[NSBitmapImageRep alloc] initWithCGImage:pixels] autorelease]) : NULL;
    }
}

static NSString *recognizePreviewImage(CGImageRef image) {
    if (!image) return nil;
    VNRecognizeTextRequest *request = [[[VNRecognizeTextRequest alloc] init] autorelease];
    request.recognitionLevel = VNRequestTextRecognitionLevelAccurate;
    NSArray<NSString *> *available = [request supportedRecognitionLanguagesAndReturnError:nil];
    NSMutableArray<NSString *> *languages = [NSMutableArray array];
    for (NSString *language in @[@"zh-Hans", @"zh-Hant", @"en-US"]) {
        if ([available containsObject:language]) [languages addObject:language];
    }
    if (languages.count) request.recognitionLanguages = languages;
    request.usesLanguageCorrection = YES;
    VNImageRequestHandler *handler = [[[VNImageRequestHandler alloc] initWithCGImage:image options:@{}] autorelease];
    if (![handler performRequests:@[request] error:nil]) return nil;
    NSMutableArray<NSString *> *lines = [NSMutableArray array];
    for (VNRecognizedTextObservation *observation in request.results) {
        NSString *line = [observation topCandidates:1].firstObject.string;
        if (line.length) [lines addObject:line];
    }
    return [lines componentsJoinedByString:@"\n"];
}

static NSString *extractPDFText(NSURL *url, int *truncated) {
    PDFDocument *document = [[[PDFDocument alloc] initWithURL:url] autorelease];
    if (!document || document.isLocked) return nil;
    NSUInteger count = MIN(document.pageCount, 120);
    NSUInteger scanCount = 0;
    NSMutableString *text = [NSMutableString string];
    *truncated = count < document.pageCount;
    for (NSUInteger index = 0; index < count; index++) {
        @autoreleasepool {
            PDFPage *page = [document pageAtIndex:index];
            NSString *part = [page.string stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet];
            if (!part.length) {
                if (scanCount < 12) {
                    scanCount++;
                    NSImage *image = previewPDFPageImage(page);
                    part = recognizePreviewImage([image CGImageForProposedRect:NULL context:nil hints:nil]);
                } else {
                    *truncated = 1;
                }
            }
            if (part.length) {
                if (text.length) [text appendString:@"\n\n"];
                [text appendFormat:@"第 %lu 页\n%@", (unsigned long)index + 1, part];
                if (text.length > 1024 * 1024) {
                    *truncated = 1;
                    break;
                }
            }
        }
    }
    return text;
}

char *xfolderExtractPreviewText(const char *path, const char *mime, double position, int *mode, int *truncated) {
    @autoreleasepool {
        NSURL *url = [NSURL fileURLWithFileSystemRepresentation:path isDirectory:NO relativeToURL:nil];
        if (!url) return NULL;
        NSString *extension = url.pathExtension.lowercaseString;
        NSString *text = nil;
        if (strcmp(mime, "application/pdf") == 0 || [extension isEqualToString:@"pdf"]) {
            *mode = 1;
            text = extractPDFText(url, truncated);
        } else if (position >= 0 && (strncmp(mime, "video/", 6) == 0 || [@[@"mov", @"m4v"] containsObject:extension])) {
            *mode = 3;
            AVURLAsset *asset = [AVURLAsset URLAssetWithURL:url options:nil];
            AVAssetImageGenerator *generator = [[[AVAssetImageGenerator alloc] initWithAsset:asset] autorelease];
            generator.appliesPreferredTrackTransform = YES;
            generator.maximumSize = CGSizeMake(2304, 2304);
            CMTime tolerance = CMTimeMake(1, 4);
            generator.requestedTimeToleranceBefore = tolerance;
            generator.requestedTimeToleranceAfter = tolerance;
            XFolderThumbnailResult *result = [[[XFolderThumbnailResult alloc] init] autorelease];
            [generator generateCGImageAsynchronouslyForTime:CMTimeMakeWithSeconds(position, 600)
                completionHandler:^(CGImageRef image, CMTime actualTime, NSError *error) {
                    @autoreleasepool {
                        if (image) result.bitmap = [[[NSBitmapImageRep alloc] initWithCGImage:image] autorelease];
                        dispatch_semaphore_signal(result.ready);
                    }
                }];
            if (dispatch_semaphore_wait(result.ready, dispatch_time(DISPATCH_TIME_NOW, 5 * NSEC_PER_SEC))) {
                [generator cancelAllCGImageGeneration];
            } else {
                text = recognizePreviewImage(result.bitmap.CGImage);
            }
        } else if (strncmp(mime, "audio/", 6) != 0 && strcmp(mime, "application/ogg") != 0) {
            CGImageSourceRef source = CGImageSourceCreateWithURL((CFURLRef)url, NULL);
            if (source && CGImageSourceGetCount(source)) {
                *mode = 2;
                NSDictionary *options = @{
                    (id)kCGImageSourceCreateThumbnailFromImageAlways: @YES,
                    (id)kCGImageSourceCreateThumbnailWithTransform: @YES,
                    (id)kCGImageSourceThumbnailMaxPixelSize: @4096,
                };
                CGImageRef image = CGImageSourceCreateThumbnailAtIndex(source, 0, (CFDictionaryRef)options);
                text = recognizePreviewImage(image);
                if (image) CGImageRelease(image);
            } else {
                *mode = 4;
                text = recognizePreviewImage(previewThumbnail(url, 2304).CGImage);
                *truncated = text.length > 0;
            }
            if (source) CFRelease(source);
        }
        return text.length ? strdup(text.UTF8String) : NULL;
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
