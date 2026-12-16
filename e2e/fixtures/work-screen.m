#import <AppKit/AppKit.h>

@interface TestEditor : NSTextView
@property(nonatomic, strong) NSString *receipt;
@property(nonatomic, strong) NSTextField *search;
@property(nonatomic, strong) NSTextField *label;
@end
@implementation TestEditor
- (void)keyDown:(NSEvent *)event {
    if (event.keyCode == 36) {
        NSString *previous = [NSString stringWithContentsOfFile:self.receipt
                                                       encoding:NSUTF8StringEncoding
                                                          error:nil];
        NSString *record = previous ? [previous stringByAppendingString:@"duplicate"] : self.string;
        [record writeToFile:self.receipt atomically:YES encoding:NSUTF8StringEncoding error:nil];
        self.string = @"";
    } else {
        [super keyDown:event];
    }
}
- (void)find:(id)sender {
    [self.window makeFirstResponder:self.search];
}
- (void)openResult:(id)sender {
    if (![self.search.stringValue isEqual:@"peer@example.test"])
        return;
    self.label.stringValue = @"Fixture Document";
    self.search.stringValue = @"";
    [self.window makeFirstResponder:self];
}
- (void)mark:(id)sender {
    self.string = @"pressed";
}
@end

int main(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
        NSWindow *window = [[NSWindow alloc]
            initWithContentRect:NSMakeRect(150, 150, 360, 230)
                      styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskResizable
                        backing:NSBackingStoreBuffered
                          defer:NO];
        window.title = @"Work screen fixture";
        TestEditor *editor = [[TestEditor alloc] initWithFrame:NSMakeRect(12, 15, 300, 110)];
        editor.receipt =
            [NSProcessInfo.processInfo.environment[@"FIXTURE_PID"] stringByAppendingString:@".receipt"];
        editor.string = @"draft";
        NSTextField *label = [NSTextField labelWithString:@"Document"];
        label.frame = NSMakeRect(15, 148, 130, 30);
        NSButton *button = [NSButton buttonWithTitle:@"Mark" target:editor action:@selector(mark:)];
        button.frame = NSMakeRect(166, 138, 90, 35);
        editor.label = label;
        editor.search = [NSTextField textFieldWithString:@""];
        editor.search.frame = NSMakeRect(15, 190, 225, 28);
        editor.search.target = editor;
        editor.search.action = @selector(openResult:);
        NSMenu *menu = [[NSMenu alloc] initWithTitle:@"Main"];
        NSMenuItem *item = [menu addItemWithTitle:@"Edit" action:nil keyEquivalent:@""];
        item.submenu = [[NSMenu alloc] initWithTitle:@"Edit"];
        NSMenuItem *find = [item.submenu addItemWithTitle:@"Find" action:@selector(find:) keyEquivalent:@"f"];
        find.target = editor;
        NSApp.mainMenu = menu;
        [window.contentView addSubview:editor.search];
        [window.contentView addSubview:label];
        [window.contentView addSubview:button];
        [window.contentView addSubview:editor];
        [window makeFirstResponder:editor];
        [window orderBack:nil];
        // Some clients snap the requested 40-point top inset to the menu bar.
        [NSNotificationCenter.defaultCenter addObserverForName:NSWindowDidMoveNotification
                                                        object:window
                                                         queue:nil
                                                    usingBlock:^(NSNotification *note) {
            NSWindow *moved = note.object;
            NSRect frame = moved.frame;
            for (NSScreen *screen in NSScreen.screens) {
                if (!NSContainsRect(screen.frame, frame) || NSMaxY(screen.frame) - NSMaxY(frame) != 40)
                    continue;
                frame.origin.y += 10;
                [moved setFrameOrigin:frame.origin];
                break;
            }
        }];
        NSString *path = NSProcessInfo.processInfo.environment[@"FIXTURE_PID"];
        [@(NSProcessInfo.processInfo.processIdentifier).stringValue writeToFile:path
                                                                     atomically:YES
                                                                       encoding:NSUTF8StringEncoding
                                                                          error:nil];
        [NSApp run];
    }
}
