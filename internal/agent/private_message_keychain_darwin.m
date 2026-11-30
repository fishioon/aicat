//go:build darwin && cgo

#import <Foundation/Foundation.h>
#import <LocalAuthentication/LocalAuthentication.h>
#import <Security/Security.h>

#pragma clang diagnostic ignored "-Wdeprecated-declarations"

static OSStatus validate_host(const char *policy) {
    SecCodeRef self = NULL;
    SecRequirementRef requirement = NULL;
    CFDictionaryRef info = NULL;
    OSStatus status = SecCodeCopySelf(kSecCSDefaultFlags, &self);
    if (!status) status = SecRequirementCreateWithString((CFStringRef)@(policy), kSecCSDefaultFlags, &requirement);
    if (!status) status = SecCodeCheckValidity(self, kSecCSDefaultFlags, requirement);
    if (!status) status = SecCodeCopySigningInformation(self, kSecCSSigningInformation, &info);
    if (!status) {
        NSDictionary *signing = (NSDictionary *)info;
        unsigned flags = [signing[(id)kSecCodeInfoFlags] unsignedIntValue];
        NSDictionary *entitlements = signing[(id)kSecCodeInfoEntitlementsDict];
        if (!(flags & kSecCodeSignatureRuntime) || entitlements.count != 0) status = errSecAuthFailed;
    }
    if (info) CFRelease(info);
    if (requirement) CFRelease(requirement);
    if (self) CFRelease(self);
    return status;
}

int read_private_message_key(const char *path, const char *account, const char *policy, unsigned char *bytes, int *length) {
    @autoreleasepool {
        OSStatus status = validate_host(policy);
        if (status) return status;
        SecKeychainRef chain = NULL;
        status = SecKeychainOpen(path, &chain);
        if (status) return status;
        LAContext *context = [[[LAContext alloc] init] autorelease];
        context.interactionNotAllowed = YES;
        NSMutableDictionary *query = [@{
            (id)kSecClass: (id)kSecClassGenericPassword,
            (id)kSecAttrService: @"ai.netcat.aicat.message-origin.v2",
            (id)kSecAttrAccount: @(account),
            (id)kSecUseAuthenticationContext: context
        } mutableCopy];
            query[(id)kSecMatchSearchList] = @[(id)chain];
            query[(id)kSecReturnData] = @YES;
            CFTypeRef value = NULL;
            status = SecItemCopyMatching((CFDictionaryRef)query, &value);
            if (!status) {
                NSData *data = (NSData *)value;
                if (![data isKindOfClass:NSData.class] || data.length < 32 || data.length > *length) status = errSecDecode;
                else { *length = (int)data.length; [data getBytes:bytes length:data.length]; }
            }
            if (value) CFRelease(value);
        [query release];
        CFRelease(chain);
        return status;
    }
}
