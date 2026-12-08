import AppKit

/// The LA mark for the menu bar: a template image, so macOS tints it for light/dark menu bars.
/// While busy the letters dim and the arrow stays bright, so a running transfer is visible.
enum MenuBarIcon {
    static let idle = make(busy: false)
    static let busy = make(busy: true)

    private static func make(busy: Bool) -> NSImage {
        let img = NSImage(size: NSSize(width: 22, height: 16), flipped: false) { _ in
            let line: CGFloat = 2.2
            let letters = NSBezierPath()
            letters.move(to: NSPoint(x: 1.6, y: 14))
            letters.line(to: NSPoint(x: 1.6, y: 2))
            letters.line(to: NSPoint(x: 7.6, y: 2))
            letters.line(to: NSPoint(x: 11.2, y: 14))
            letters.line(to: NSPoint(x: 14.8, y: 2))
            stroke(letters, width: line, alpha: busy ? 0.45 : 1)

            let arrow = NSBezierPath()
            arrow.move(to: NSPoint(x: 9.4, y: 6.5))
            arrow.line(to: NSPoint(x: 20.4, y: 6.5))
            arrow.move(to: NSPoint(x: 17.6, y: 9.3))
            arrow.line(to: NSPoint(x: 20.4, y: 6.5))
            arrow.line(to: NSPoint(x: 17.6, y: 3.7))
            stroke(arrow, width: line, alpha: 1)
            return true
        }
        img.isTemplate = true
        return img
    }

    private static func stroke(_ p: NSBezierPath, width: CGFloat, alpha: CGFloat) {
        p.lineWidth = width
        p.lineCapStyle = .round
        p.lineJoinStyle = .round
        NSColor.black.withAlphaComponent(alpha).setStroke()
        p.stroke()
    }
}
