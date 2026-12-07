// Gambar ikon Oper (1024x1024 PNG): kotak membulat biru-teal, dua panah bolak-balik.
// Pakai: swift assets/make-icon.swift assets/icon-1024.png
import AppKit

let out = CommandLine.arguments.count > 1 ? CommandLine.arguments[1] : "icon-1024.png"
let S: CGFloat = 1024
let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(S), pixelsHigh: Int(S), bitsPerSample: 8,
                           samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB,
                           bytesPerRow: 0, bitsPerPixel: 0)!
NSGraphicsContext.saveGraphicsState()
NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
let ctx = NSGraphicsContext.current!.cgContext

// Grid ikon macOS: badan 824x824 di tengah kanvas 1024, radius ~185.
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
    NSColor(srgbRed: 0.10, green: 0.42, blue: 0.95, alpha: 1),  // biru
    NSColor(srgbRed: 0.05, green: 0.72, blue: 0.78, alpha: 1),  // teal
])!
grad.draw(in: body, angle: -60)

// kilau halus di atas
let gloss = NSGradient(colors: [NSColor.white.withAlphaComponent(0.18), NSColor.white.withAlphaComponent(0)])!
gloss.draw(in: CGRect(x: body.minX, y: body.midY, width: body.width, height: body.height / 2), angle: -90)

// Dua panah: atas ke kanan, bawah ke kiri.
func arrow(y: CGFloat, right: Bool) {
    let x0: CGFloat = 284, x1: CGFloat = 740, head: CGFloat = 100, w: CGFloat = 62
    let p = NSBezierPath()
    p.lineWidth = w
    p.lineCapStyle = .round
    p.lineJoinStyle = .round
    let (from, to) = right ? (x0, x1) : (x1, x0)
    let dir: CGFloat = right ? 1 : -1
    p.move(to: CGPoint(x: from, y: y))
    p.line(to: CGPoint(x: to, y: y))
    p.move(to: CGPoint(x: to - dir * head, y: y + head))
    p.line(to: CGPoint(x: to, y: y))
    p.line(to: CGPoint(x: to - dir * head, y: y - head))
    NSColor.white.setStroke()
    p.stroke()
}
ctx.saveGState()
let s2 = NSShadow()
s2.shadowColor = NSColor.black.withAlphaComponent(0.18)
s2.shadowOffset = NSSize(width: 0, height: -6)
s2.shadowBlurRadius = 10
s2.set()
arrow(y: 640, right: true)
arrow(y: 384, right: false)
ctx.restoreGState()

NSGraphicsContext.restoreGraphicsState()
try! rep.representation(using: .png, properties: [:])!.write(to: URL(fileURLWithPath: out))
print("ok", out)
