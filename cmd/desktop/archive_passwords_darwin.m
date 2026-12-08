#import <Foundation/Foundation.h>
#import <Security/Security.h>

static NSMutableDictionary *archivePasswordQuery(const char *service, const char *name, BOOL adding, OSStatus *status) {
    NSString *account = name ? [NSString stringWithUTF8String:name] : nil;
    if (name && !account.length) {
        *status = errSecParam;
        return nil;
    }
    SecKeychainRef keychain = NULL;
    *status = SecKeychainCopyDefault(&keychain);
    if (*status != errSecSuccess) return nil;
    NSMutableDictionary *query = [NSMutableDictionary dictionaryWithDictionary:@{
        (__bridge id)kSecClass: (__bridge id)kSecClassGenericPassword,
        (__bridge id)kSecAttrService: [NSString stringWithUTF8String:service]
    }];
    if (adding) query[(__bridge id)kSecUseKeychain] = (__bridge id)keychain;
    else query[(__bridge id)kSecMatchSearchList] = @[(__bridge id)keychain];
    CFRelease(keychain);
    if (account) query[(__bridge id)kSecAttrAccount] = account;
    return query;
}

static OSStatus copyArchivePasswordData(NSData *value, void **data, int *length) {
    if (!value.length || value.length > INT_MAX) return errSecDecode;
    *data = malloc(value.length);
    if (!*data) return errSecAllocate;
    memcpy(*data, value.bytes, value.length);
    *length = (int)value.length;
    return errSecSuccess;
}

OSStatus xfolderArchivePasswordNames(void **data, int *length) {
    @autoreleasepool {
        OSStatus status;
        NSMutableDictionary *query = archivePasswordQuery("local.xfolder.app.archive-passwords", NULL, NO, &status);
        if (!query) return status;
        query[(__bridge id)kSecReturnAttributes] = @YES;
        query[(__bridge id)kSecMatchLimit] = (__bridge id)kSecMatchLimitAll;
        CFTypeRef matches = NULL;
        status = SecItemCopyMatching((__bridge CFDictionaryRef)query, &matches);
        if (status != errSecSuccess) return status;
        NSMutableArray *names = [NSMutableArray array];
        for (NSDictionary *attributes in (__bridge NSArray *)matches) {
            NSString *account = attributes[(__bridge id)kSecAttrAccount];
            if (account.length) [names addObject:account];
        }
        NSData *value = [NSJSONSerialization dataWithJSONObject:names options:0 error:NULL];
        CFRelease(matches);
        return copyArchivePasswordData(value, data, length);
    }
}

OSStatus xfolderArchivePasswordRead(const char *service, const char *name, void **data, int *length) {
    @autoreleasepool {
        OSStatus status;
        NSMutableDictionary *query = archivePasswordQuery(service, name, NO, &status);
        if (!query) return status;
        query[(__bridge id)kSecReturnData] = @YES;
        CFTypeRef secret = NULL;
        status = SecItemCopyMatching((__bridge CFDictionaryRef)query, &secret);
        if (status != errSecSuccess) return status;
        status = copyArchivePasswordData((__bridge NSData *)secret, data, length);
        CFRelease(secret);
        return status;
    }
}

OSStatus xfolderArchivePasswordAdd(const char *service, const char *name, const char *password) {
    @autoreleasepool {
        OSStatus status;
        NSMutableDictionary *query = archivePasswordQuery(service, name, YES, &status);
        if (!query) return status;
        query[(__bridge id)kSecValueData] = [NSData dataWithBytes:password length:strlen(password)];
        return SecItemAdd((__bridge CFDictionaryRef)query, NULL);
    }
}

OSStatus xfolderArchivePasswordDelete(const char *service, const char *name) {
    @autoreleasepool {
        OSStatus status;
        NSMutableDictionary *query = archivePasswordQuery(service, name, NO, &status);
        return query ? SecItemDelete((__bridge CFDictionaryRef)query) : status;
    }
}
