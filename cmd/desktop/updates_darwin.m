#import <CoreServices/CoreServices.h>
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

// Called only by the command-line updater, after the previous GUI has exited.
char *xfolderRelaunchUpdatedApp(const char *bundle, const char *statePath) {
    @autoreleasepool {
        NSFileManager *fm = NSFileManager.defaultManager;
        NSString *path = [fm stringWithFileSystemRepresentation:bundle length:strlen(bundle)];
        NSURL *url = [NSURL fileURLWithPath:path isDirectory:YES];
        NSWorkspaceOpenConfiguration *configuration = [NSWorkspaceOpenConfiguration configuration];
        configuration.addsToRecentItems = NO;
        configuration.createsNewApplicationInstance = NO;
        configuration.allowsRunningApplicationSubstitution = NO;
        if (statePath[0]) {
            NSString *state = [fm stringWithFileSystemRepresentation:statePath length:strlen(statePath)];
            configuration.arguments = @[@"--state", state];
        }

        // The outer directory and its Dock bookmark intentionally survive the
        // swap. Refresh the registration for that exact path, also on rollback.
        LSRegisterURL((CFURLRef)url, true);
        dispatch_semaphore_t done = dispatch_semaphore_create(0);
        __block char *failure = NULL;
        [NSWorkspace.sharedWorkspace openApplicationAtURL:url configuration:configuration
            completionHandler:^(NSRunningApplication *app, NSError *error) {
                if (!app || error) {
                    failure = strdup((error.localizedDescription ?: @"无法启动 XFolder。").UTF8String);
                }
                dispatch_semaphore_signal(done);
            }];
        // NSWorkspace calls the completion on a concurrent queue. Wait for its
        // decision before allowing rollback or deleting the previous version.
        dispatch_semaphore_wait(done, DISPATCH_TIME_FOREVER);
        dispatch_release(done);
        return failure;
    }
}
