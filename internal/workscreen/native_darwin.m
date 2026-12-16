//go:build darwin && cgo && !nogui

#import "VDVirtualDisplay.h"
#import "YMDisplayTopology.h"
#import <AppKit/AppKit.h>
#import <ApplicationServices/ApplicationServices.h>
#import <math.h>
#import <unistd.h>

@interface ACWorkWindow : NSObject
@property(nonatomic, strong) id element;
@property(nonatomic, strong) NSRunningApplication *app;
@property(nonatomic) CGWindowID windowID;
@property(nonatomic) CGRect original;
@property(nonatomic) CGRect destination;
@property(nonatomic) BOOL restored;
@end
@implementation ACWorkWindow
@end

@interface ACWorkScreen : NSObject
@property(nonatomic, strong) NSRunningApplication *app;
@property(nonatomic, strong) VDVirtualDisplay *display;
@property(nonatomic, strong) YMDisplayTopology *topology;
@property(nonatomic, strong) YMDisplayTopologySnapshot *baseline;
@property(nonatomic, strong) NSMutableArray<ACWorkWindow *> *windows;
@property(nonatomic) CGDirectDisplayID removedID;
@property(nonatomic) BOOL ready;
@end
@implementation ACWorkScreen
@end
static ACWorkScreen *session;

static BOOL PersonalClient(NSRunningApplication *app) {
    NSString *bundle = app.bundleIdentifier.lowercaseString;
    return [bundle hasPrefix:@"com.tencent.xin"] || [bundle hasPrefix:@"com.tencent.wechat"] ||
           [@[ @"微信", @"WeChat", @"Weixin" ] containsObject:app.localizedName ?: @""];
}
static BOOL Eligible(NSRunningApplication *app) {
    if (!app.bundleIdentifier.length || app.processIdentifier == getpid() || app.terminated || PersonalClient(app))
        return NO;
#ifdef AICAT_WORKSCREEN_CHECK
    return [app.bundleIdentifier isEqual:@"ai.netcat.aicat.workscreen-fixture"];
#else
    return app.activationPolicy == NSApplicationActivationPolicyRegular &&
           ![app.bundleIdentifier isEqual:NSBundle.mainBundle.bundleIdentifier];
#endif
}
static NSDictionary *Describe(NSRunningApplication *app) {
    return @{@"bundleID" : app.bundleIdentifier ?: @"", @"name" : app.localizedName ?: app.bundleIdentifier ?: @""};
}
static BOOL Ready(void) {
    CGDirectDisplayID display = session.display.displayID;
    return session.ready && session.display.isCreated && !CGDisplayIsMain(display) &&
           [session.topology isExtendedTarget:display width:1920 height:1080 hiDPI:NO];
}
static NSArray *CGWindows(void) {
    return CFBridgingRelease(CGWindowListCopyWindowInfo(
               kCGWindowListOptionAll | kCGWindowListExcludeDesktopElements, kCGNullWindowID))
               ?: @[];
}
static BOOL SameRect(CGRect a, CGRect b) {
    return fabs(a.origin.x - b.origin.x) < 1.1 && fabs(a.origin.y - b.origin.y) < 1.1 &&
           fabs(a.size.width - b.size.width) < 1.1 && fabs(a.size.height - b.size.height) < 1.1;
}
static BOOL Frame(id element, CGRect *frame) {
    AXUIElementRef ref = (__bridge AXUIElementRef)element;
    CFTypeRef p = NULL, s = NULL;
    AXError pe = AXUIElementCopyAttributeValue(ref, kAXPositionAttribute, &p);
    AXError se = AXUIElementCopyAttributeValue(ref, kAXSizeAttribute, &s);
    CGPoint point = CGPointZero;
    CGSize size = CGSizeZero;
    BOOL ok = pe == kAXErrorSuccess && se == kAXErrorSuccess && p && s && CFGetTypeID(p) == AXValueGetTypeID() &&
              CFGetTypeID(s) == AXValueGetTypeID() && AXValueGetValue(p, kAXValueCGPointType, &point) &&
              AXValueGetValue(s, kAXValueCGSizeType, &size) && isfinite(point.x) && isfinite(point.y) &&
              isfinite(size.width) && isfinite(size.height) && size.width > 0 && size.height > 0;
    if (p)
        CFRelease(p);
    if (s)
        CFRelease(s);
    if (ok)
        *frame = (CGRect){point, size};
    return ok;
}
static BOOL SameSize(CGSize a, CGSize b) {
    return fabs(a.width - b.width) < 1.1 && fabs(a.height - b.height) < 1.1;
}

// AX can acknowledge a request before the animation ends. Do not overwrite
// an in-flight resize with a position request (or vice versa).
static BOOL Resize(id element, CGSize size) {
    AXValueRef value = AXValueCreate(kAXValueCGSizeType, &size);
    AXError error = AXUIElementSetAttributeValue((__bridge AXUIElementRef)element, kAXSizeAttribute, value);
    CFRelease(value);
    return error == kAXErrorSuccess;
}
static BOOL Position(id element, CGPoint origin) {
    AXValueRef value = AXValueCreate(kAXValueCGPointType, &origin);
    AXError error = AXUIElementSetAttributeValue((__bridge AXUIElementRef)element, kAXPositionAttribute, value);
    CFRelease(value);
    return error == kAXErrorSuccess;
}
static BOOL SetFrame(ACWorkWindow *window, CGRect frame) {
    CGRect current;
    if (!Frame(window.element, &current))
        return NO;
    if (SameRect(current, frame))
        return YES;
    if (SameSize(current.size, frame.size))
        return Position(window.element, frame.origin);
    CGSize compact = CGSizeMake(MIN(current.size.width, frame.size.width),
                                MIN(current.size.height, frame.size.height));
    if (!SameSize(current.size, compact)) {
        if (!Resize(window.element, compact))
            return NO;
        for (int i = 0; i < 25 && Frame(window.element, &current) && !SameSize(current.size, compact); i++)
            usleep(20000);
    }
    if (!Position(window.element, frame.origin))
        return NO;
    if (SameSize(compact, frame.size))
        return YES;
    // Grow only after the move reaches its destination display. A constrained
    // window can settle somewhere other than the requested origin.
    for (int i = 0; i < 25 && Frame(window.element, &current); i++) {
        if (fabs(current.origin.x - frame.origin.x) < 1.1 && fabs(current.origin.y - frame.origin.y) < 1.1)
            break;
        usleep(20000);
    }
    return Resize(window.element, frame.size);
}
static BOOL Flag(id element, CFStringRef attribute) {
    CFTypeRef value = NULL;
    AXUIElementCopyAttributeValue((__bridge AXUIElementRef)element, attribute, &value);
    BOOL yes = value && CFGetTypeID(value) == CFBooleanGetTypeID() && CFBooleanGetValue(value);
    if (value)
        CFRelease(value);
    return yes;
}
static BOOL CGFrame(ACWorkWindow *window, CGRect *frame) {
    if (window.app.terminated)
        return NO;
    for (NSDictionary *entry in CGWindows()) {
        if ([entry[(__bridge NSString *)kCGWindowOwnerPID] intValue] != window.app.processIdentifier ||
            [entry[(__bridge NSString *)kCGWindowNumber] unsignedIntValue] != window.windowID)
            continue;
        return CGRectMakeWithDictionaryRepresentation(
            (__bridge CFDictionaryRef)entry[(__bridge NSString *)kCGWindowBounds], frame);
    }
    return NO;
}
// The app may snap or resize its window. Require both APIs to agree on the
// actual frame and keep the whole window on the selected extended display.
static BOOL OnWorkScreen(ACWorkWindow *window, CGRect cg) {
    CGRect ax, display = CGDisplayBounds(session.display.displayID);
    return CGRectContainsRect(display, cg) && Frame(window.element, &ax) &&
           CGRectContainsRect(display, ax) && SameRect(ax, cg);
}
// WindowServer includes invisible per-display menu-bar backing windows at
// layer zero. Only visible windows or matching ordinary AX windows represent
// another application's workspace content; menu backing objects do not.
static BOOL OrdinaryWindow(pid_t pid, CGRect frame, NSMutableDictionary *cache) {
    if (PersonalClient([NSRunningApplication runningApplicationWithProcessIdentifier:pid]))
        return YES;
    NSArray *windows = cache[@(pid)];
    if (!windows) {
        AXUIElementRef app = AXUIElementCreateApplication(pid);
        AXUIElementSetMessagingTimeout(app, 1.0);
        CFTypeRef raw = NULL;
        AXUIElementCopyAttributeValue(app, kAXWindowsAttribute, &raw);
        CFRelease(app);
        id value = CFBridgingRelease(raw);
        windows = [value isKindOfClass:NSArray.class] ? value : @[];
        cache[@(pid)] = windows;
    }
    for (id window in windows) {
        CFTypeRef subrole = NULL;
        AXUIElementRef ref = (__bridge AXUIElementRef)window;
        AXUIElementSetMessagingTimeout(ref, 1.0);
        AXUIElementCopyAttributeValue(ref, kAXSubroleAttribute, &subrole);
        BOOL ordinary = subrole && CFEqual(subrole, kAXStandardWindowSubrole);
        if (subrole)
            CFRelease(subrole);
        CGRect ax;
        if (ordinary && Frame(window, &ax) && SameRect(ax, frame))
            return YES;
    }
    return NO;
}
static BOOL BelongsToDisplay(CGRect frame, CGDirectDisplayID displayID) {
    CGRect overlap = CGRectIntersection(frame, CGDisplayBounds(displayID));
    if (CGRectIsNull(overlap) || CGRectIsEmpty(overlap))
        return NO;
    CGFloat area = overlap.size.width * overlap.size.height;
    CGDirectDisplayID displays[64];
    uint32_t count = 0;
    // An unreadable inventory remains conservative: do not destroy a screen
    // while the presence of another window is uncertain.
    if (CGGetActiveDisplayList(64, displays, &count) != kCGErrorSuccess || count == 64)
        return YES;
    for (uint32_t i = 0; i < count; i++) {
        if (displays[i] == displayID || CGDisplayMirrorsDisplay(displays[i]))
            continue;
        CGRect other = CGRectIntersection(frame, CGDisplayBounds(displays[i]));
        if (!CGRectIsNull(other) && other.size.width * other.size.height > area + 1)
            return NO;
    }
    // Equal ownership is ambiguous and still prevents removal.
    return YES;
}
static NSDictionary *Status(NSString *error, NSString *operation) {
    if (![operation isEqual:@"status"])
        return @{@"error" : error ?: @""};
    NSMutableArray *apps = [NSMutableArray array];
    if (!session) {
        for (NSRunningApplication *app in NSWorkspace.sharedWorkspace.runningApplications)
            if (Eligible(app) &&
                [NSRunningApplication runningApplicationsWithBundleIdentifier:app.bundleIdentifier].count == 1)
                [apps addObject:Describe(app)];
        [apps sortUsingDescriptors:@[ [NSSortDescriptor
                                       sortDescriptorWithKey:@"name"
                                                   ascending:YES
                                                    selector:@selector(localizedStandardCompare:)] ]];
    }
    NSUInteger windows = 0;
    BOOL ready = Ready();
    if (ready) {
        for (ACWorkWindow *window in session.windows) {
            CGRect frame;
            if (!window.restored && CGFrame(window, &frame) && OnWorkScreen(window, frame))
                windows++;
        }
    }
    return @{
        @"supported" : VDVirtualDisplay.isAPIAvailable ? @YES : @NO,
        @"accessibility" : AXIsProcessTrusted() ? @YES : @NO,
        @"session" : session ? @YES : @NO,
        @"ready" : ready ? @YES : @NO,
        @"selected" : Describe(session.app),
        @"apps" : apps,
        @"windows" : @(windows),
        @"error" : error ?: @""
    };
}
static NSString *Move(void) {
    if (!Ready())
        return @"工作屏尚未通过显示布局验证，不能搬入窗口";
    CGRect bounds = CGDisplayBounds(session.display.displayID);
    NSArray *inventory = CGWindows();
    NSRunningApplication *app = session.app;
    if (!Eligible(app))
        return @"原应用已退出，请关闭工作屏后重新选择";
    BOOL moved = NO;
    AXUIElementRef application = AXUIElementCreateApplication(app.processIdentifier);
    AXUIElementSetMessagingTimeout(application, 1.0);
    CFTypeRef raw = NULL;
    AXError error = AXUIElementCopyAttributeValue(application, kAXWindowsAttribute, &raw);
    CFRelease(application);
    NSArray *windows = CFBridgingRelease(raw);
    if (error != kAXErrorSuccess || ![windows isKindOfClass:NSArray.class])
        return @"窗口读取失败，请确认辅助功能权限";
    for (id element in windows) {
        AXUIElementRef ref = (__bridge AXUIElementRef)element;
        AXUIElementSetMessagingTimeout(ref, 1.0);
        CFTypeRef subrole = NULL;
        AXUIElementCopyAttributeValue(ref, kAXSubroleAttribute, &subrole);
        BOOL standard = subrole && CFEqual(subrole, kAXStandardWindowSubrole);
        if (subrole)
            CFRelease(subrole);
        if (!standard || Flag(element, kAXMinimizedAttribute) || Flag(element, CFSTR("AXFullScreen")) ||
            Flag(element, kAXModalAttribute))
            continue;
        CGRect original;
        if (!Frame(element, &original))
            return @"无法读取窗口位置，未继续搬移";
        moved = YES;
        CGWindowID windowID = 0;
        NSUInteger matches = 0;
        for (NSDictionary *entry in inventory) {
            if ([entry[(__bridge NSString *)kCGWindowOwnerPID] intValue] != app.processIdentifier ||
                [entry[(__bridge NSString *)kCGWindowLayer] intValue] != 0)
                continue;
            CGRect frame;
            if (CGRectMakeWithDictionaryRepresentation(
                    (__bridge CFDictionaryRef)entry[(__bridge NSString *)kCGWindowBounds], &frame) &&
                SameRect(frame, original)) {
                windowID = [entry[(__bridge NSString *)kCGWindowNumber] unsignedIntValue];
                matches++;
            }
        }
        if (matches != 1)
            return @"窗口身份不唯一，未继续搬移";
        ACWorkWindow *checkpoint = nil;
        for (ACWorkWindow *saved in session.windows)
            if (saved.app.processIdentifier == app.processIdentifier && saved.windowID == windowID &&
                !saved.app.terminated)
                checkpoint = saved;
        if (checkpoint) {
            if (!CFEqual((__bridge CFTypeRef)checkpoint.element, (__bridge CFTypeRef)element))
                return @"窗口已经替换，未继续搬移";
            // Repeated move/start never overwrites the original placement.
            if (!SetFrame(checkpoint, checkpoint.destination))
                return @"应用拒绝窗口搬移，工作屏已保留，可关闭以恢复";
            checkpoint.restored = NO;
            continue;
        }
        Boolean movable = false;
        if (AXUIElementIsAttributeSettable(ref, kAXPositionAttribute, &movable) != kAXErrorSuccess || !movable)
            return @"应用不允许搬移此窗口";
        checkpoint = [ACWorkWindow new];
        checkpoint.element = element;
        checkpoint.app = app;
        checkpoint.windowID = windowID;
        checkpoint.original = original;
        CGFloat offset = 40 + (session.windows.count % 4) * 24;
        CGSize size = CGSizeMake(MIN(original.size.width, bounds.size.width),
                                 MIN(original.size.height, bounds.size.height));
        checkpoint.destination =
            CGRectMake(bounds.origin.x + MIN(offset, bounds.size.width - size.width),
                       bounds.origin.y + MIN(offset, bounds.size.height - size.height), size.width, size.height);
        // Record before the first mutation: even partially applied geometry
        // must be restored if the target refuses the second AX attribute.
        [session.windows addObject:checkpoint];
        if (!SetFrame(checkpoint, checkpoint.destination))
            return @"应用拒绝窗口搬移，工作屏已保留，可关闭以恢复";
    }
    return moved ? nil : @"请先打开普通窗口，退出全屏或取消最小化后重试";
}
static NSString *Restore(void) {
    for (ACWorkWindow *window in session.windows) {
        CGRect frame;
        if (!CGFrame(window, &frame)) {
            if (!window.app.terminated && Frame(window.element, &frame))
                return @"无法确认原窗口状态，请重试关闭";
            window.restored = YES;
            continue;
        }
        if (SameRect(frame, window.original))
            continue;
        if (!SetFrame(window, window.original))
            return @"窗口恢复失败，工作屏仍保留；请退出全屏或还原窗口后重试关闭";
    }
    return nil;
}
static NSString *Observe(BOOL restoring) {
    for (ACWorkWindow *window in session.windows) {
        CGRect cg, ax;
        if (!CGFrame(window, &cg)) {
            if (!window.app.terminated && Frame(window.element, &ax))
                return @"无法确认窗口位置";
            window.restored = YES;
            continue;
        }
        if (restoring) {
            if (!Frame(window.element, &ax) || !SameRect(ax, window.original) || !SameRect(ax, cg))
                return @"窗口尚未恢复，工作屏仍保留，请重试关闭";
        } else if (!OnWorkScreen(window, cg)) {
            return @"窗口尚未移入工作屏，可重试搬入或关闭恢复";
        }
        window.restored = restoring;
    }
    return nil;
}
static NSString *Step(NSString *operation, NSString *bundle) {
    if ([operation isEqual:@"status"])
        return nil;
    if ([operation isEqual:@"prepare"]) {
        if (session)
            return @"工作屏会话已存在";
        NSArray *apps = [NSRunningApplication runningApplicationsWithBundleIdentifier:bundle];
        if (apps.count != 1 || !Eligible(apps.firstObject))
            return @"应用已退出或存在多个实例，请重新选择";
        if (!VDVirtualDisplay.isAPIAvailable)
            return @"当前 macOS 不支持虚拟工作屏";
        if (!AXIsProcessTrusted())
            return @"请先在系统设置中为 aicat 开启辅助功能权限";
        if (!CGMainDisplayID() || [VDVirtualDisplay isVirtualDisplay:CGMainDisplayID()])
            return @"请保持实体显示器为主屏";
        ACWorkScreen *candidate = [ACWorkScreen new];
        candidate.app = apps.firstObject;
        candidate.topology = [YMDisplayTopology new];
        candidate.windows = [NSMutableArray array];
        NSError *error = nil;
        candidate.baseline = [candidate.topology captureSnapshotWithError:&error];
        if (!candidate.baseline)
            return error.localizedDescription ?: @"无法记录原显示布局";
        session = candidate;
        return nil;
    }
    if (!session)
        return [operation isEqual:@"move"] ? @"请先开启工作屏" : nil;
    if ([operation isEqual:@"create"]) {
#ifdef AICAT_WORKSCREEN_CHECK
        session.display = [[VDVirtualDisplay alloc] initWithSerialNumber:0xACCB0001];
#else
        session.display = [[VDVirtualDisplay alloc] initWithSerialNumber:0xACCA0001];
#endif
        NSError *error = nil;
        if (![session.display createWithWidth:1920 height:1080 hiDPI:NO name:@"aicat 工作屏" error:&error])
            return error.localizedDescription;
        return nil;
    }
    if ([operation isEqual:@"configure"]) {
        NSError *error = nil;
        session.ready = [session.topology configureAndVerifyNewDisplay:session.display.displayID
                                                                 width:1920
                                                                height:1080
                                                                 hiDPI:NO
                                                              baseline:session.baseline
                                                                 error:&error];
        return session.ready ? nil : error.localizedDescription ?: @"工作屏布局验证失败";
    }
    if ([operation isEqual:@"move"])
        return Move();
    if ([operation isEqual:@"restore"])
        return Restore();
    if ([operation isEqual:@"observe-moved"])
        return Observe(NO);
    if ([operation isEqual:@"observe-restored"])
        return Observe(YES);
    if ([operation isEqual:@"check-empty"]) {
        for (ACWorkWindow *window in session.windows)
            if (!window.restored && !window.app.terminated)
                return @"尚有窗口未确认恢复，不能关闭工作屏";
        if (session.display.isCreated) {
            CGDirectDisplayID displayID = session.display.displayID;
            if (CGDisplayIsMain(displayID))
                return @"工作屏已成为主屏，请先在系统设置中恢复实体主屏";
            NSMutableDictionary *ordinaryWindows = [NSMutableDictionary dictionary];
            NSArray *inventory = CGWindows();
            if (!inventory.count)
                return @"无法检查工作屏上的其他窗口，请重试关闭";
            for (NSDictionary *entry in inventory) {
                if ([entry[(__bridge NSString *)kCGWindowLayer] intValue] != 0 ||
                    [entry[(__bridge NSString *)kCGWindowOwnerPID] intValue] == getpid())
                    continue;
                CGRect frame;
                if (CGRectMakeWithDictionaryRepresentation(
                        (__bridge CFDictionaryRef)entry[(__bridge NSString *)kCGWindowBounds], &frame) &&
                    BelongsToDisplay(frame, displayID)) {
                    CGRect display = CGDisplayBounds(displayID);
                    BOOL visible = [entry[(__bridge NSString *)kCGWindowIsOnscreen] boolValue];
                    if (!visible && CGPointEqualToPoint(frame.origin, display.origin) &&
                        frame.size.width == display.size.width && frame.size.height <= 48)
                        continue;
                    if (visible || OrdinaryWindow([entry[(__bridge NSString *)kCGWindowOwnerPID] intValue], frame,
                                                  ordinaryWindows))
                        return @"工作屏仍有其他窗口，请将它们移回实体屏后重试关闭";
                }
            }
        }
        return nil;
    }
    if ([operation isEqual:@"destroy"]) {
        if (session.display.isCreated) {
            session.removedID = session.display.displayID;
            [session.display destroy];
            session.ready = NO;
        }
        return nil;
    }
    if ([operation isEqual:@"recover"]) {
        NSError *error = nil;
        if (![session.topology restoreAndVerifySnapshot:session.baseline
                                     excludingDisplayID:session.removedID
                                                  error:&error])
            return error.localizedDescription ?: @"显示布局恢复未完成";
        session = nil;
        return nil;
    }
    return @"未知工作屏操作";
}
char *aicat_work_screen_step(const char *rawOperation, const char *rawBundle) {
    @autoreleasepool {
        NSString *operation = [NSString stringWithUTF8String:rawOperation];
        NSString *bundle = [NSString stringWithUTF8String:rawBundle];
        __block NSString *error = nil;
        void (^work)(void) = ^{
            @try {
                error = Step(operation, bundle);
            } @catch (NSException *exception) {
                error = exception.reason ?: exception.name;
            }
        };
        BOOL main = [operation isEqual:@"create"] || [operation isEqual:@"destroy"];
        if (main && !NSThread.isMainThread)
            dispatch_sync(dispatch_get_main_queue(), work);
        else
            work();
        NSData *data = [NSJSONSerialization dataWithJSONObject:Status(error, operation) options:NSJSONWritingSortedKeys error:nil];
        return strdup(data ? [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding].UTF8String
                           : "{\"error\":\"工作屏状态编码失败\"}");
    }
}
