#import <AppKit/AppKit.h>
#import <CFNetwork/CFNetwork.h>
#include <string.h>
#include <unistd.h>

char *xfolderCopyUpdateProxy(const char *origin) {
    @autoreleasepool {
        NSURL *url = [NSURL URLWithString:[NSString stringWithUTF8String:origin]];
        NSDictionary *settings = [(NSDictionary *)CFNetworkCopySystemProxySettings() autorelease];
        if (!url || !settings) return NULL;
        NSArray<NSDictionary *> *proxies = [(NSArray *)CFNetworkCopyProxiesForURL((CFURLRef)url, (CFDictionaryRef)settings) autorelease];
        NSDictionary *proxy = proxies.firstObject;
        NSString *type = proxy[(NSString *)kCFProxyTypeKey];
        NSString *scheme;
        if ([type isEqualToString:(NSString *)kCFProxyTypeHTTP] || [type isEqualToString:(NSString *)kCFProxyTypeHTTPS]) {
            scheme = @"http"; // HTTPS destinations use CONNECT through the system web proxy.
        } else if ([type isEqualToString:(NSString *)kCFProxyTypeSOCKS]) {
            scheme = @"socks5h";
        } else {
            return NULL;
        }
        NSString *host = proxy[(NSString *)kCFProxyHostNameKey];
        NSNumber *port = proxy[(NSString *)kCFProxyPortNumberKey];
        if (!host.length || port.integerValue < 1 || port.integerValue > 65535) return NULL;
        if ([host containsString:@":"] && ![host hasPrefix:@"["]) host = [NSString stringWithFormat:@"[%@]", host];
        return strdup([NSString stringWithFormat:@"%@://%@:%@", scheme, host, port].UTF8String);
    }
}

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
