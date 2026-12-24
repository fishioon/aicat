import AppKit

func rgb(_ code: Int) -> NSColor {
  NSColor(
    srgbRed: CGFloat(code >> 16) / 255, green: CGFloat((code >> 8) & 255) / 255,
    blue: CGFloat(code & 255) / 255, alpha: 1)
}
let size = NSSize(width: 600, height: 340)
for scale in [1, 2] {
  let bitmap = NSBitmapImageRep(
    bitmapDataPlanes: nil, pixelsWide: 600 * scale, pixelsHigh: 340 * scale, bitsPerSample: 8,
    samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0,
    bitsPerPixel: 0)!
  bitmap.size = size
  NSGraphicsContext.saveGraphicsState()
  NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: bitmap)
  NSGradient(starting: rgb(0xeaf7f7), ending: rgb(0xfafcfe))!.draw(
    in: NSRect(origin: .zero, size: size), angle: 90)
  func label(_ s: String, y: Int, pt: CGFloat, weight: NSFont.Weight, color: Int) {
    let text = NSAttributedString(
      string: s,
      attributes: [
        .font: NSFont.systemFont(ofSize: pt, weight: weight), .foregroundColor: rgb(color),
      ])
    text.draw(at: NSPoint(x: ((size.width - text.size().width) / 2).rounded(), y: CGFloat(y)))
  }
  let line = NSBezierPath()
  line.move(to: NSPoint(x: 265, y: 212))
  line.line(to: NSPoint(x: 335, y: 212))
  line.move(to: NSPoint(x: 319, y: 228))
  line.line(to: NSPoint(x: 335, y: 212))
  line.line(to: NSPoint(x: 319, y: 196))
  line.lineJoinStyle = .round
  line.lineCapStyle = .round
  line.lineWidth = 5
  rgb(0x009f91).setStroke()
  line.stroke()
  label("将 aicat 拖到「应用程序」文件夹", y: 63, pt: 17, weight: .medium, color: 0x16325c)
  label("Drag aicat to Applications", y: 40, pt: 14, weight: .regular, color: 0x47627c)
  NSGraphicsContext.restoreGraphicsState()
  let url = URL(fileURLWithPath: scale == 1 ? "drag.png" : "drag@2x.png")
  try bitmap.representation(using: .png, properties: [:])!.write(to: url)
}
