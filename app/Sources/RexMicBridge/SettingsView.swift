import AppKit
import SwiftUI

struct SettingsView: View {
    let controller: BridgeController

    @State private var host = ""
    @State private var session = ""
    @State private var maxMinutes = 10

    var body: some View {
        Form {
            TextField("Remote Mac", text: $host, prompt: Text("user@remote-mac"))
            Text("The ssh destination of the Mac that runs Rex with Rex Microphone, as `ssh` on this Mac reaches it. It needs a key login.")
                .font(.caption)
                .foregroundStyle(.secondary)
            TextField("Rex session", text: $session, prompt: Text("default session"))
            Stepper("Longest recording: \(maxMinutes) min", value: $maxMinutes, in: 1...60)
            HStack {
                Spacer()
                Button("Apply") {
                    controller.apply(host: host, session: session, maxMinutes: maxMinutes)
                }
                .keyboardShortcut(.defaultAction)
            }
        }
        .padding(20)
        .frame(width: SettingsWindow.size.width, height: SettingsWindow.size.height)
        .onAppear {
            host = controller.host
            session = controller.session
            maxMinutes = controller.maxMinutes
        }
    }
}

/// The settings window, created on first use and kept for the next.
@MainActor
final class SettingsWindow {
    static let size = NSSize(width: 460, height: 230)

    private var window: NSWindow?

    func show(controller: BridgeController) {
        if window == nil {
            let hosting = NSHostingController(rootView: SettingsView(controller: controller))
            // Letting the hosting controller size the window loops forever on a Form and crashes AppKit;
            // the window gets a fixed size instead.
            hosting.sizingOptions = []
            let window = NSWindow(contentViewController: hosting)
            window.title = "Rex Mic Bridge"
            window.styleMask = [.titled, .closable]
            window.setContentSize(Self.size)
            window.isReleasedWhenClosed = false
            window.center()
            self.window = window
        }
        // A menu bar app is not active, so its window would otherwise open behind the others.
        NSApp.activate()
        window?.makeKeyAndOrderFront(nil)
        window?.orderFrontRegardless()
    }
}
