import AppKit

// The menu bar's picture of the bridge: the app icon's microphone and its dorsal plates, redrawn with heavier
// strokes so it stays legible at menu bar size. It is a template image, so the menu bar tints it for light, dark
// and highlighted states.
enum MenuBarIcon {
    case idle
    case recording
    case off

    var image: NSImage {
        switch self {
        case .idle:
            Self.idleImage
        case .recording:
            Self.recordingImage
        case .off:
            Self.offImage
        }
    }

    private static let idleImage = draw(.idle)
    private static let recordingImage = draw(.recording)
    private static let offImage = draw(.off)

    // The drawing uses make-icon.swift's 1024-point canvas, y going down; this is the part of it the image shows.
    private static let canvas = CGRect(x: 290, y: 90, width: 480, height: 730)
    private static let height: CGFloat = 18
    private static let line: CGFloat = 50
    private static let gap: CGFloat = 24

    private static func draw(_ icon: MenuBarIcon) -> NSImage {
        let size = NSSize(width: (canvas.width * height / canvas.height).rounded(.up), height: height)
        let image = NSImage(size: size, flipped: true) { rect in
            guard let ctx = NSGraphicsContext.current?.cgContext else {
                return false
            }
            ctx.scaleBy(x: rect.height / canvas.height, y: rect.height / canvas.height)
            ctx.translateBy(x: -canvas.minX, y: -canvas.minY)
            drawMicrophone(in: ctx, filled: icon == .recording)
            if icon == .off {
                drawSlash(in: ctx)
            }
            return true
        }
        image.isTemplate = true
        return image
    }

    private static func drawMicrophone(in ctx: CGContext, filled: Bool) {
        ctx.setFillColor(.black)
        ctx.setStrokeColor(.black)
        ctx.setLineJoin(.round)
        ctx.setLineCap(.round)

        let cx: CGFloat = 512, top: CGFloat = 236, radius: CGFloat = 120
        let domeCenter = top + radius
        let capsule = CGPath(roundedRect: CGRect(x: cx - radius, y: top, width: 2 * radius, height: 354),
                             cornerWidth: radius, cornerHeight: radius, transform: nil)

        // Fewer and sparser plates than the app icon's five, so their points stay apart at 18 points high.
        var anchors: [(CGPoint, CGVector)] = [-80, -45, -10].map { degrees in
            let t = CGFloat(degrees) * .pi / 180
            return (CGPoint(x: cx + radius * cos(t), y: domeCenter + radius * sin(t)), CGVector(dx: cos(t), dy: sin(t)))
        }
        anchors.append((CGPoint(x: cx + radius, y: domeCenter + 60), CGVector(dx: 1, dy: 0)))
        ctx.setLineWidth(12)
        for (i, (base, normal)) in anchors.enumerated() {
            let tangent = CGVector(dx: -normal.dy, dy: normal.dx)
            let half = CGFloat(48 - i * 4), length = CGFloat(150 - i * 14)
            let plate = CGMutablePath()
            plate.move(to: CGPoint(x: base.x + tangent.dx * half, y: base.y + tangent.dy * half))
            plate.addLine(to: CGPoint(x: base.x + normal.dx * length + tangent.dx * 24, y: base.y + normal.dy * length + tangent.dy * 24))
            plate.addLine(to: CGPoint(x: base.x - tangent.dx * half, y: base.y - tangent.dy * half))
            plate.closeSubpath()
            ctx.addPath(plate)
            ctx.drawPath(using: .fillStroke)
        }

        // A transparent band around the capsule keeps the plates from merging into it, which the app icon gets
        // from its two colors.
        ctx.saveGState()
        ctx.setBlendMode(.clear)
        ctx.addPath(capsule)
        ctx.setLineWidth(2 * gap)
        ctx.strokePath()
        ctx.addPath(capsule)
        ctx.fillPath()
        ctx.restoreGState()

        if filled {
            ctx.addPath(capsule)
            ctx.fillPath()
        } else {
            // Stroked inside the capsule's edge, so the outline keeps the filled capsule's outer size.
            ctx.saveGState()
            ctx.addPath(capsule)
            ctx.clip()
            ctx.addPath(capsule)
            ctx.setLineWidth(2 * line)
            ctx.strokePath()
            ctx.restoreGState()
        }

        ctx.setLineWidth(line)
        ctx.addArc(center: CGPoint(x: cx, y: 500), radius: 190, startAngle: .pi, endAngle: 0, clockwise: true)
        ctx.strokePath()
        ctx.move(to: CGPoint(x: cx, y: 690))
        ctx.addLine(to: CGPoint(x: cx, y: 790))
        ctx.move(to: CGPoint(x: cx - 110, y: 790))
        ctx.addLine(to: CGPoint(x: cx + 110, y: 790))
        ctx.strokePath()
    }

    // Like SF Symbols' slashed variants: a diagonal bar with a transparent gap cut along it.
    private static func drawSlash(in ctx: CGContext) {
        let from = CGPoint(x: 340, y: 170), to = CGPoint(x: 700, y: 790)
        ctx.saveGState()
        ctx.setBlendMode(.clear)
        ctx.setLineWidth(line * 2.4)
        ctx.move(to: from)
        ctx.addLine(to: to)
        ctx.strokePath()
        ctx.restoreGState()
        ctx.setLineWidth(line)
        ctx.move(to: from)
        ctx.addLine(to: to)
        ctx.strokePath()
    }
}
