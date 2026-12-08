// Draws the LaSync icon (1024x1024 PNG): a rounded blue-teal square with the LA mark.
// Usage: swift assets/make-icon.swift assets/icon-1024.png (assets/make-icons.sh makes .icns/.ico)
import AppKit

let out = CommandLine.arguments.count > 1 ? CommandLine.arguments[1] : "icon-1024.png"
// "small": the frame used at 16-24 px, where the arrow turns into a smudge: bold letters only.
let small = CommandLine.arguments.count > 2 && CommandLine.arguments[2] == "small"
let S: CGFloat = 1024
let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(S), pixelsHigh: Int(S), bitsPerSample: 8,
                           samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB,
                           bytesPerRow: 0, bitsPerPixel: 0)!
NSGraphicsContext.saveGraphicsState()
NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
let ctx = NSGraphicsContext.current!.cgContext

// macOS icon grid: an 824x824 body centred on the 1024 canvas, radius ~185.
let body = CGRect(x: 100, y: 100, width: 824, height: 824)
let shape = NSBezierPath(roundedRect: body, xRadius: 185, yRadius: 185)

ctx.saveGState()
let shadow = NSShadow()
shadow.shadowColor = NSColor.black.withAlphaComponent(0.28)
shadow.shadowOffset = NSSize(width: 0, height: -10)
shadow.shadowBlurRadius = 24
shadow.set()
NSColor.white.setFill()
shape.fill()
ctx.restoreGState()

shape.addClip()
let grad = NSGradient(colors: [
    NSColor(srgbRed: 0.10, green: 0.42, blue: 0.95, alpha: 1),  // blue
    NSColor(srgbRed: 0.05, green: 0.72, blue: 0.78, alpha: 1),  // teal
])!
grad.draw(in: body, angle: -60)

// soft gloss on the top half
let gloss = NSGradient(colors: [NSColor.white.withAlphaComponent(0.18), NSColor.white.withAlphaComponent(0)])!
gloss.draw(in: CGRect(x: body.minX, y: body.midY, width: body.width, height: body.height / 2), angle: -90)

// The mark: an L that runs into an A (one stroke), and the A's crossbar is an arrow
// leaving to the right: "LA" for LaSync, the arrow for sending.
func pen(_ w: CGFloat) -> NSBezierPath {
    let p = NSBezierPath()
    p.lineWidth = w
    p.lineCapStyle = .round
    p.lineJoinStyle = .round
    return p
}

ctx.saveGState()
let s2 = NSShadow()
s2.shadowColor = NSColor.black.withAlphaComponent(0.18)
s2.shadowOffset = NSSize(width: 0, height: -6)
s2.shadowBlurRadius = 10
s2.set()
if small {
    let la = pen(120)
    la.move(to: CGPoint(x: 230, y: 740))
    la.line(to: CGPoint(x: 230, y: 290))
    la.line(to: CGPoint(x: 470, y: 290))
    la.line(to: CGPoint(x: 625, y: 740))
    la.line(to: CGPoint(x: 790, y: 290))
    NSColor.white.setStroke()
    la.stroke()
} else {
    let la = pen(74)
    la.move(to: CGPoint(x: 250, y: 720))
    la.line(to: CGPoint(x: 250, y: 320))
    la.line(to: CGPoint(x: 470, y: 320))
    la.line(to: CGPoint(x: 600, y: 720))
    la.line(to: CGPoint(x: 730, y: 320))
    NSColor.white.setStroke()
    la.stroke()
    let bar = pen(74)
    bar.move(to: CGPoint(x: 530, y: 470))
    bar.line(to: CGPoint(x: 800, y: 470))
    bar.move(to: CGPoint(x: 800 - 57, y: 470 + 57))
    bar.line(to: CGPoint(x: 800, y: 470))
    bar.line(to: CGPoint(x: 800 - 57, y: 470 - 57))
    NSColor(srgbRed: 0.75, green: 1.0, blue: 0.95, alpha: 1).setStroke()
    bar.stroke()
}
ctx.restoreGState()

NSGraphicsContext.restoreGraphicsState()
try! rep.representation(using: .png, properties: [:])!.write(to: URL(fileURLWithPath: out))
print("ok", out)
