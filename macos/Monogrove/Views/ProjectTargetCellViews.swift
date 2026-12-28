import AppKit

@MainActor
final class UsageProjectPairCell: NSTableCellView {
    struct Item {
        let usage: PackageProjectUsage
        let checked: Bool
        let keyboardFocused: Bool
        let action: () -> Void
    }

    private let first = UsageProjectCell()
    private let second = UsageProjectCell()
    private var pairConstraints: [NSLayoutConstraint] = []
    private var singleConstraints: [NSLayoutConstraint] = []

    init(identifier: NSUserInterfaceItemIdentifier) {
        super.init(frame: .zero)
        self.identifier = identifier
        for cell in [first, second] {
            cell.translatesAutoresizingMaskIntoConstraints = false
            addSubview(cell)
        }
        // Cells reach past the column inset by their own padding, so the
        // checkboxes and glyphs land on the toolbar's edges.
        let outerInset = MonogroveMetrics.Layout.edge - MonogroveMetrics.Layout.outset
        NSLayoutConstraint.activate([
            first.leadingAnchor.constraint(equalTo: leadingAnchor, constant: outerInset),
            first.topAnchor.constraint(equalTo: topAnchor),
            first.bottomAnchor.constraint(equalTo: bottomAnchor),
            second.topAnchor.constraint(equalTo: topAnchor),
            second.bottomAnchor.constraint(equalTo: bottomAnchor)
        ])
        pairConstraints = [
            second.leadingAnchor.constraint(
                equalTo: first.trailingAnchor,
                constant: MonogroveMetrics.Targets.columnGap
            ),
            second.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -outerInset),
            first.widthAnchor.constraint(equalTo: second.widthAnchor)
        ]
        singleConstraints = [
            first.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -outerInset)
        ]
        NSLayoutConstraint.activate(pairConstraints)
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(first firstItem: Item, second secondItem: Item?, columns: Int) {
        let isSingle = columns == 1
        if isSingle != singleConstraints.first?.isActive {
            NSLayoutConstraint.deactivate(isSingle ? pairConstraints : singleConstraints)
            NSLayoutConstraint.activate(isSingle ? singleConstraints : pairConstraints)
        }
        first.configure(item: firstItem)
        second.isHidden = isSingle || secondItem == nil
        if let secondItem {
            second.configure(item: secondItem)
        }
    }
}

@MainActor
private final class UsageProjectCell: NSView {
    private let checkbox = CheckboxButton()
    private let nameLabel = NSTextField(labelWithString: "")
    private let versionLabel = NSTextField(labelWithString: "")
    private let severityGlyph = SeverityGlyphView()

    private var action: (() -> Void)?
    private var enabled = true
    private var isHovered = false
    private var keyboardFocused = false
    private var trackingAreaReference: NSTrackingArea?

    override init(frame frameRect: NSRect) {
        super.init(frame: frameRect)
        configureAppearance()
        installSubviews()
        installConstraints()
        setAccessibilityElement(true)
        setAccessibilityRole(.checkBox)
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func updateTrackingAreas() {
        if let trackingAreaReference {
            removeTrackingArea(trackingAreaReference)
        }
        let area = NSTrackingArea(
            rect: bounds,
            options: [.activeInKeyWindow, .mouseEnteredAndExited, .inVisibleRect],
            owner: self,
            userInfo: nil
        )
        addTrackingArea(area)
        trackingAreaReference = area
        super.updateTrackingAreas()
    }

    override func mouseEntered(with event: NSEvent) {
        isHovered = true
        needsDisplay = true
    }

    override func mouseExited(with event: NSEvent) {
        isHovered = false
        needsDisplay = true
    }

    /// The whole cell is one control, so clicks on the checkbox reach it too.
    override func hitTest(_ point: NSPoint) -> NSView? {
        super.hitTest(point) == nil ? nil : self
    }

    override func mouseDown(with event: NSEvent) {
        guard enabled else { return }
        window?.makeFirstResponder(enclosingTableView)
        action?()
    }

    override func draw(_ dirtyRect: NSRect) {
        drawHover()
        drawKeyboardFocus()
        super.draw(dirtyRect)
    }

    override func accessibilityPerformPress() -> Bool {
        guard enabled else { return false }
        action?()
        return true
    }

    func configure(item: UsageProjectPairCell.Item) {
        let usage = item.usage
        nameLabel.stringValue = usage.projectName
        versionLabel.stringValue = usage.version
        severityGlyph.level = usage.severity.glyphLevel
        severityGlyph.tone = usage.advisoryTone
        checkbox.state = item.checked ? .on : .off
        checkbox.isEnabled = usage.isEligible
        enabled = usage.isEligible
        keyboardFocused = item.keyboardFocused
        alphaValue = usage.isEligible ? 1 : 0.55
        configureAccessibility(for: usage, checked: item.checked)
        action = item.action
        needsDisplay = true
    }

    private var enclosingTableView: NSTableView? {
        var candidate = superview
        while let view = candidate {
            if let table = view as? NSTableView {
                return table
            }
            candidate = view.superview
        }
        return nil
    }

    private func configureAppearance() {
        checkbox.refusesFirstResponder = true
        nameLabel.font = MonogroveAppKitTypography.targetName
        nameLabel.textColor = MonogroveColors.ink
        // Paths share prefixes, so keep both ends readable.
        nameLabel.lineBreakMode = .byTruncatingMiddle
        versionLabel.font = MonogroveAppKitTypography.targetVersion
        versionLabel.textColor = MonogroveColors.muted
        versionLabel.alignment = .right
        versionLabel.setContentCompressionResistancePriority(.required, for: .horizontal)
        versionLabel.setContentHuggingPriority(.required, for: .horizontal)
        nameLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
    }

    private func installSubviews() {
        for view in [
            checkbox,
            nameLabel,
            versionLabel,
            severityGlyph
        ] {
            view.translatesAutoresizingMaskIntoConstraints = false
            addSubview(view)
        }
    }

    private func installConstraints() {
        NSLayoutConstraint.activate([
            checkbox.leadingAnchor.constraint(equalTo: leadingAnchor, constant: MonogroveMetrics.Layout.outset),
            checkbox.centerYAnchor.constraint(equalTo: centerYAnchor),
            checkbox.widthAnchor.constraint(equalToConstant: MonogroveMetrics.Control.checkboxSize),
            checkbox.heightAnchor.constraint(equalToConstant: MonogroveMetrics.Control.checkboxSize),
            nameLabel.leadingAnchor.constraint(
                equalTo: checkbox.trailingAnchor,
                constant: 12
            ),
            nameLabel.centerYAnchor.constraint(equalTo: centerYAnchor),
            // Versions form a trailing column beside the glyph; the name
            // takes what is left and truncates first.
            nameLabel.trailingAnchor.constraint(
                lessThanOrEqualTo: versionLabel.leadingAnchor,
                constant: -8
            ),
            versionLabel.trailingAnchor.constraint(
                equalTo: severityGlyph.leadingAnchor,
                constant: -8
            ),
            versionLabel.firstBaselineAnchor.constraint(equalTo: nameLabel.firstBaselineAnchor),
            severityGlyph.centerYAnchor.constraint(equalTo: centerYAnchor),
            severityGlyph.widthAnchor.constraint(equalToConstant: 14),
            severityGlyph.heightAnchor.constraint(equalToConstant: 14),
            severityGlyph.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -MonogroveMetrics.Layout.outset)
        ])
    }

    private func drawHover() {
        guard isHovered, enabled else { return }
        MonogroveColors.surface2.setFill()
        NSBezierPath(
            roundedRect: bounds,
            xRadius: MonogroveMetrics.Control.standardRadius,
            yRadius: MonogroveMetrics.Control.standardRadius
        )
        .fill()
    }

    private func drawKeyboardFocus() {
        guard keyboardFocused, window?.firstResponder === enclosingTableView else {
            return
        }
        MonogroveColors.accentSoft.setStroke()
        let outline = NSBezierPath(
            roundedRect: bounds.insetBy(dx: 1.5, dy: 1.5),
            xRadius: MonogroveMetrics.Control.compactRadius,
            yRadius: MonogroveMetrics.Control.compactRadius
        )
        outline.lineWidth = 3
        outline.stroke()
    }

    private func configureAccessibility(
        for usage: PackageProjectUsage,
        checked: Bool
    ) {
        setAccessibilityLabel("\(usage.projectName), \(usage.version), \(usage.severity.title)")
        setAccessibilityValue(checked ? "checked" : "unchecked")
        setAccessibilityHelp(
            usage.disabledDescription ?? "Press Space to include or exclude this project."
        )
        setAccessibilityEnabled(usage.isEligible)
        nameLabel.setAccessibilityElement(false)
        versionLabel.setAccessibilityElement(false)
        // A button's cell is its accessibility element, not the button.
        checkbox.cell?.setAccessibilityElement(false)
    }
}
