ObjC.import("AppKit");
ObjC.import("ApplicationServices");
function run(argv) {
  const pid = Number(argv[0]);
  const wins = ObjC.deepUnwrap(
    ObjC.castRefToObject($.CGWindowListCopyWindowInfo(17, 0)),
  ).filter((w) => w.kCGWindowOwnerPID === pid && w.kCGWindowLayer === 0);
  const display = $.NSScreen.screens;
  const screens = [];
  for (let i = 0; i < display.count; i++) {
    const id = ObjC.unwrap(
      display.objectAtIndex(i).deviceDescription.objectForKey("NSScreenNumber"),
    );
    screens.push({ id, bounds: $.CGDisplayBounds(id) });
  }
  return JSON.stringify({
    bounds: wins[0].kCGWindowBounds,
    win: wins[0].kCGWindowNumber,
    front: $.NSWorkspace.sharedWorkspace.frontmostApplication.processIdentifier,
    clip: $.NSPasteboard.generalPasteboard.changeCount,
    screens,
  });
}
