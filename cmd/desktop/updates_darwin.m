#import <AppKit/AppKit.h>
#include <string.h>
#include <unistd.h>

int xfolderOtherUpdateInstance(const char *bundle) {
    @autoreleasepool {
        NSString *path = [[NSFileManager defaultManager] stringWithFileSystemRepresentation:bundle length:strlen(bundle)];
        for (NSRunningApplication *app in [NSRunningApplication runningApplicationsWithBundleIdentifier:@"local.xfolder.app"]) {
            if (app.processIdentifier != getpid() && !app.terminated &&
                [app.bundleURL.URLByResolvingSymlinksInPath.path isEqualToString:path]) {
                return 1;
            }
        }
        return 0;
    }
}

void xfolderShowUpdateError(const char *message) {
    CFStringRef detail = CFStringCreateWithCString(NULL, message, kCFStringEncodingUTF8);
    if (!detail) return;
    CFUserNotificationDisplayAlert(0, kCFUserNotificationCautionAlertLevel, NULL, NULL, NULL,
                                   CFSTR("XFolder 更新失败"), detail, NULL, NULL, NULL, NULL);
    CFRelease(detail);
}
