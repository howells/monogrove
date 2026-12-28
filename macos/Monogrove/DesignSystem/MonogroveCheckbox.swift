import AppKit
import SwiftUI

/// The one checkbox, shared by SwiftUI rows and AppKit cells. Points are in an
/// 16-point box with the origin at the top left.
private enum CheckboxArt {
    static let size = MonogroveMetrics.Control.checkboxSize
    static let radius: CGFloat = 4
    static let strokeWidth: CGFloat = 1.5
    static let tick = [CGPoint(x: 4.9, y: 8.3), CGPoint(x: 7.1, y: 10.5), CGPoint(x: 11.1, y: 5.8)]
    static let dash = [CGPoint(x: 5.1, y: 8), CGPoint(x: 10.9, y: 8)]
}

struct MonogroveCheckbox: View {
    @Environment(MonogroveTheme.self) private var theme

    let isOn: Bool

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: CheckboxArt.radius)
        ZStack {
            if isOn {
                shape.fill(theme.accent)
                Path { $0.addLines(CheckboxArt.tick) }
                    .stroke(
                        theme.onAccent,
                        style: StrokeStyle(lineWidth: CheckboxArt.strokeWidth, lineCap: .round, lineJoin: .round)
                    )
            } else {
                shape.fill(theme.surface)
                shape.strokeBorder(theme.controlOutline, lineWidth: 1)
            }
        }
        .frame(width: CheckboxArt.size, height: CheckboxArt.size)
        .accessibilityHidden(true)
    }
}

/// The same checkbox as a real button, so AppKit keeps its role, state and
/// actions. Draws itself centred in whatever hit area it is given.
final class CheckboxButton: NSButton {
    init() {
        super.init(frame: .zero)
        setButtonType(.switch)
        title = ""
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override var isFlipped: Bool { true }

    override func draw(_ dirtyRect: NSRect) {
        let origin = NSPoint(
            x: bounds.midX - CheckboxArt.size / 2,
            y: bounds.midY - CheckboxArt.size / 2
        )
        let isFilled = state != .off
        let inset: CGFloat = isFilled ? 0 : 0.5
        let box = NSBezierPath(
            roundedRect: NSRect(origin: origin, size: NSSize(width: CheckboxArt.size, height: CheckboxArt.size))
                .insetBy(dx: inset, dy: inset),
            xRadius: CheckboxArt.radius - inset,
            yRadius: CheckboxArt.radius - inset
        )
        guard isFilled else {
            MonogroveColors.surface.setFill()
            box.fill()
            MonogroveColors.controlOutline.setStroke()
            box.stroke()
            return
        }
        MonogroveColors.accent.setFill()
        box.fill()

        let mark = NSBezierPath()
        for (index, point) in (state == .mixed ? CheckboxArt.dash : CheckboxArt.tick).enumerated() {
            let position = NSPoint(x: origin.x + point.x, y: origin.y + point.y)
            if index == 0 { mark.move(to: position) } else { mark.line(to: position) }
        }
        mark.lineWidth = CheckboxArt.strokeWidth
        mark.lineCapStyle = .round
        mark.lineJoinStyle = .round
        MonogroveColors.onAccent.setStroke()
        mark.stroke()
    }
}
