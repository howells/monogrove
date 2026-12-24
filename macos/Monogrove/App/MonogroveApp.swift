import AppKit
import SwiftUI

@main
struct MonogroveApp: App {
    // `@State` owns this observable reference for the lifetime of the window
    // scene. The coordinator is analogous to a small frontend store: views
    // observe its state slices and send user actions back to it.
    @State private var coordinator = AppCoordinator()

    init() {
        // With a mouse attached, macOS defaults to scroll bars that take their
        // width from the list beside them, pushing rows off the edge their
        // header sits on. Registering a default floats them over the margin
        // and still gives way to anyone who chose "Always" in System Settings.
        UserDefaults.standard.register(defaults: ["AppleShowScrollBars": "WhenScrolling"])
        Self.removeUnreachableWindowFrames(from: .standard)
    }

    /// Clears the window frames saved by 0.4.1 and earlier. Their names held a
    /// memory address that changed between launches, so none can be read back.
    static func removeUnreachableWindowFrames(from defaults: UserDefaults) {
        for key in defaults.dictionaryRepresentation().keys
        where key.hasPrefix("NSWindow Frame SwiftUI.WindowGroup<") {
            defaults.removeObject(forKey: key)
        }
    }

    var body: some Scene {
        // macOS saves the window's size and position under this name. Without
        // it, SwiftUI makes one up that changes between launches.
        WindowGroup(id: "main") {
            RootView(coordinator: coordinator)
                .ignoresSafeArea(.container, edges: .top)
                .background(WindowConfigurator())
                // Environment injection is SwiftUI's equivalent of providing
                // a React context value to every descendant view.
                .environment(MonogroveTheme())
                .task {
#if DEBUG
                    if coordinator.prepareUITestFixtureIfRequested() {
                        return
                    }
#endif
                    await coordinator.launch()
                }
        }
        .defaultSize(
            width: MonogroveMetrics.Workspace.initialWidth,
            height: MonogroveMetrics.Workspace.initialHeight
        )
        .windowStyle(.hiddenTitleBar)
        .commands {
            MonogroveCommands(coordinator: coordinator)
        }
    }
}

struct MonogroveCommands: Commands {
    let coordinator: AppCoordinator

    var body: some Commands {
        CommandGroup(after: .appInfo) {
            Button("Check for Updates…") {
                Task { await coordinator.checkForUpdates() }
            }
            Button("Install Command Line Tool…") {
                Task { await coordinator.installCLI() }
            }
        }
        CommandMenu("Projects") {
            Button("Choose Projects Folder…") {
                Task { await coordinator.chooseRoot() }
            }
            .keyboardShortcut("o", modifiers: [.command, .shift])

            Button("Rescan") {
                Task { await coordinator.load(force: true) }
            }
            .keyboardShortcut("r", modifiers: .command)
            .disabled(coordinator.workspace.phase != .ready)
        }
    }
}

/// Applies window-level AppKit options that SwiftUI's scene API does not expose.
///
/// `NSViewRepresentable` is an adapter between SwiftUI's value-based view tree
/// and AppKit's persistent, imperative `NSView` objects. The otherwise empty
/// view gives us access to its containing `NSWindow` after attachment.
private struct WindowConfigurator: NSViewRepresentable {
    func makeCoordinator() -> WindowButtonAligner {
        WindowButtonAligner()
    }

    func makeNSView(context: Context) -> NSView {
        let view = NSView()
        DispatchQueue.main.async { configure(view.window, aligner: context.coordinator) }
        return view
    }

    func updateNSView(_ nsView: NSView, context: Context) {
        DispatchQueue.main.async { configure(nsView.window, aligner: context.coordinator) }
    }

    private func configure(_ window: NSWindow?, aligner: WindowButtonAligner) {
        guard let window else { return }
        window.styleMask.insert(.fullSizeContentView)
        window.titlebarAppearsTransparent = true
        window.titleVisibility = .hidden
        window.minSize = NSSize(width: 1_040, height: 680)
        window.isMovableByWindowBackground = false
        window.standardWindowButton(.closeButton)?.isHidden = false
        window.standardWindowButton(.miniaturizeButton)?.isHidden = false
        window.standardWindowButton(.zoomButton)?.isHidden = false
        aligner.attach(to: window)
#if DEBUG
        if let appearance = ProcessInfo.processInfo.environment["MONOGROVE_UI_APPEARANCE"] {
            NSApp.appearance = NSAppearance(named: appearance == "Dark" ? .darkAqua : .aqua)
        }
        if let rawWidth = ProcessInfo.processInfo.environment["MONOGROVE_UI_WIDTH"],
           let width = Double(rawWidth) {
            window.setContentSize(
                NSSize(
                    width: max(width, MonogroveMetrics.Workspace.minimumWidth),
                    height: MonogroveMetrics.Workspace.initialHeight
                )
            )
        }
#endif
    }
}

/// Centres the window buttons in Monogrove's titlebar, on the sidebar's edge.
///
/// AppKit lays the buttons out for its own shorter titlebar, and does so again
/// whenever the window resizes or leaves full screen, so they are put back
/// each time it moves them.
@MainActor
private final class WindowButtonAligner: NSObject {
    private weak var window: NSWindow?
    /// Moving the titlebar posts the frame change this class listens for.
    private var isAligning = false

    func attach(to window: NSWindow) {
        guard self.window !== window else { return }
        self.window = window
        for name in [
            // Synchronous, so the buttons hold still during a live resize.
            NSWindow.didResizeNotification,
            NSWindow.didExitFullScreenNotification,
            // Posted after every event the window handles, which covers title
            // changes.
            NSWindow.didUpdateNotification
        ] {
            NotificationCenter.default.addObserver(
                self,
                selector: #selector(align),
                name: name,
                object: window
            )
        }
        // An appearance change resizes the titlebar without an event, so the
        // window posts no update for it.
        if let titlebar = window.standardWindowButton(.closeButton)?.superview?.superview {
            titlebar.postsFrameChangedNotifications = true
            NotificationCenter.default.addObserver(
                self,
                selector: #selector(align),
                name: NSView.frameDidChangeNotification,
                object: titlebar
            )
        }
        align()
    }

    @objc private func align() {
        guard !isAligning, let window, !window.styleMask.contains(.fullScreen),
              let close = window.standardWindowButton(.closeButton),
              let minimize = window.standardWindowButton(.miniaturizeButton),
              let zoom = window.standardWindowButton(.zoomButton),
              let titlebar = close.superview?.superview else { return }
        isAligning = true
        defer { isAligning = false }
        let height = MonogroveMetrics.Workspace.titlebarHeight
        let frame = NSRect(
            x: 0,
            y: window.frame.height - height,
            width: window.frame.width,
            height: height
        )
        if titlebar.frame != frame {
            titlebar.frame = frame
        }
        let spacing = minimize.frame.minX - close.frame.minX
        for (index, button) in [close, minimize, zoom].enumerated() {
            let origin = NSPoint(
                x: MonogroveMetrics.Layout.edge + CGFloat(index) * spacing,
                y: (height - button.frame.height) / 2
            )
            if button.frame.origin != origin {
                button.setFrameOrigin(origin)
            }
        }
    }
}
