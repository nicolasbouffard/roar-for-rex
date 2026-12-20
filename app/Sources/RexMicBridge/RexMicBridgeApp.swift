import AppKit
import SwiftUI

@main
struct RexMicBridgeApp: App {
    @State private var controller = BridgeController()

    init() {
        // Writing to the helper's standard input after it exits must fail with an error, not kill the app.
        signal(SIGPIPE, SIG_IGN)
    }

    var body: some Scene {
        // Settings open in a window of their own, not a SwiftUI Settings scene: a menu bar app has no Settings
        // menu, and SettingsLink does not bring that scene's window up from a MenuBarExtra menu.
        MenuBarExtra {
            MenuContent(controller: controller)
        } label: {
            Image(systemName: controller.symbolName)
        }
    }
}

struct MenuContent: View {
    let controller: BridgeController

    var body: some View {
        Text(controller.statusText)
        if let problem = controller.problem {
            Text(problem)
        }
        if controller.microphoneDenied {
            Button("Allow the Microphone in System Settings…") {
                controller.openMicrophoneSettings()
            }
        }
        Divider()
        Toggle("Enabled", isOn: Binding(
            get: { controller.isEnabled },
            set: { controller.setEnabled($0) }
        ))
        Toggle("Open at Login", isOn: Binding(
            get: { controller.opensAtLogin },
            set: { controller.setOpensAtLogin($0) }
        ))
        Button("Settings…") {
            controller.showSettings()
        }
        .keyboardShortcut(",")
        Button("Show Log") {
            controller.showLog()
        }
        Divider()
        Button("Quit Rex Mic Bridge") {
            NSApplication.shared.terminate(nil)
        }
        .keyboardShortcut("q")
    }
}
