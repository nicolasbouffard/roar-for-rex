// Draws the app icon into an .iconset directory, for iconutil: swift make-icon.swift OUT.iconset
//
// The design: a studio microphone with a row of dorsal plates along its back, on a blue to orange sweep. All
// coordinates are on a 1024-point canvas with y going down, as in a vector editor.
import AppKit

let out = URL(fileURLWithPath: CommandLine.arguments[1])
try FileManager.default.createDirectory(at: out, withIntermediateDirectories: true)

func color(_ hex: UInt32, _ alpha: CGFloat = 1) -> CGColor {
    CGColor(srgbRed: CGFloat(hex >> 16 & 0xFF) / 255, green: CGFloat(hex >> 8 & 0xFF) / 255,
            blue: CGFloat(hex & 0xFF) / 255, alpha: alpha)
}

func drawIcon(in ctx: CGContext, scale: CGFloat) {
    // Flip to y-down 1024-point coordinates.
    ctx.translateBy(x: 0, y: 1024 * scale)
    ctx.scaleBy(x: scale, y: -scale)

    // Tile: the macOS icon grid's rounded square, with the gradient from its bottom left to its top right.
    let tile = CGPath(roundedRect: CGRect(x: 100, y: 100, width: 824, height: 824), cornerWidth: 185, cornerHeight: 185, transform: nil)
    ctx.saveGState()
    ctx.addPath(tile)
    ctx.clip()
    let gradient = CGGradient(colorsSpace: CGColorSpace(name: CGColorSpace.sRGB),
                              colors: [color(0x4FB3FF), color(0xB45CFF), color(0xFF5C9A), color(0xFFB23F)] as CFArray,
                              locations: [0, 0.35, 0.65, 1])!
    ctx.drawLinearGradient(gradient, start: CGPoint(x: 100, y: 924), end: CGPoint(x: 924, y: 100), options: [])
    ctx.restoreGState()

    // Everything on the tile casts one soft shadow. Shadow offsets ignore the flip, so "down" is negative.
    ctx.saveGState()
    ctx.setShadow(offset: CGSize(width: 0, height: -12 * scale), blur: 28 * scale, color: color(0x000000, 0.28))
    ctx.beginTransparencyLayer(auxiliaryInfo: nil)

    let cx: CGFloat = 512, top: CGFloat = 236, radius: CGFloat = 128
    let domeCenter = top + radius

    // Plates along the back: the upper right of the dome, then down the right side, each leaning toward the tail.
    var anchors: [(CGPoint, CGVector)] = [-78, -48, -18].map { degrees in
        let t = CGFloat(degrees) * .pi / 180
        return (CGPoint(x: cx + radius * cos(t), y: domeCenter + radius * sin(t)), CGVector(dx: cos(t), dy: sin(t)))
    }
    anchors += [70, 150].map { (CGPoint(x: cx + radius, y: domeCenter + CGFloat($0)), CGVector(dx: 1, dy: 0)) }
    ctx.setFillColor(color(0x7A3BE0))
    ctx.setStrokeColor(color(0x7A3BE0))
    ctx.setLineWidth(14)
    ctx.setLineJoin(.round)
    for (i, (base, normal)) in anchors.enumerated() {
        let tangent = CGVector(dx: -normal.dy, dy: normal.dx)
        let half = CGFloat(36 - i * 3), length = CGFloat(96 - i * 10)
        let plate = CGMutablePath()
        plate.move(to: CGPoint(x: base.x + tangent.dx * half - normal.dx * 8, y: base.y + tangent.dy * half - normal.dy * 8))
        plate.addLine(to: CGPoint(x: base.x + normal.dx * length + tangent.dx * 22, y: base.y + normal.dy * length + tangent.dy * 22))
        plate.addLine(to: CGPoint(x: base.x - tangent.dx * half - normal.dx * 8, y: base.y - tangent.dy * half - normal.dy * 8))
        plate.closeSubpath()
        ctx.addPath(plate)
        ctx.drawPath(using: .fillStroke)
    }

    // Capsule and its grille.
    ctx.setFillColor(color(0xFFFFFF))
    ctx.addPath(CGPath(roundedRect: CGRect(x: cx - radius, y: top, width: 2 * radius, height: 364), cornerWidth: radius, cornerHeight: radius, transform: nil))
    ctx.fillPath()
    ctx.setStrokeColor(color(0xE7DDF7))
    ctx.setLineWidth(16)
    ctx.setLineCap(.round)
    for i in 0..<5 {
        let y = top + 92 + CGFloat(i * 48)
        ctx.move(to: CGPoint(x: cx - 80, y: y))
        ctx.addLine(to: CGPoint(x: cx + 80, y: y))
    }
    ctx.strokePath()

    // Yoke, stem and base.
    ctx.setStrokeColor(color(0xFFFFFF))
    ctx.setLineWidth(34)
    ctx.addArc(center: CGPoint(x: cx, y: 520), radius: 178, startAngle: .pi, endAngle: 0, clockwise: true)
    ctx.strokePath()
    ctx.move(to: CGPoint(x: cx, y: 698))
    ctx.addLine(to: CGPoint(x: cx, y: 790))
    ctx.move(to: CGPoint(x: cx - 110, y: 800))
    ctx.addLine(to: CGPoint(x: cx + 110, y: 800))
    ctx.strokePath()

    ctx.endTransparencyLayer()
    ctx.restoreGState()
}

func render(pixels: Int) -> Data {
    let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: pixels, pixelsHigh: pixels, bitsPerSample: 8,
                               samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB,
                               bytesPerRow: 0, bitsPerPixel: 0)!
    let ctx = NSGraphicsContext(bitmapImageRep: rep)!.cgContext
    drawIcon(in: ctx, scale: CGFloat(pixels) / 1024)
    return rep.representation(using: .png, properties: [:])!
}

for points in [16, 32, 128, 256, 512] {
    try render(pixels: points).write(to: out.appending(path: "icon_\(points)x\(points).png"))
    try render(pixels: points * 2).write(to: out.appending(path: "icon_\(points)x\(points)@2x.png"))
}
