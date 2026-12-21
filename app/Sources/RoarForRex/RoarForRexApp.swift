import AppKit
import SwiftUI

@main
struct RoarForRexApp: App {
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
            Image(nsImage: controller.menuBarIcon.image)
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
        Button("About Roar for Rex") {
            showAbout()
        }
        Button("Quit Roar for Rex") {
            NSApplication.shared.terminate(nil)
        }
        .keyboardShortcut("q")
    }

    // The standard About panel shows the credits in a scrolling view: they carry the licenses of the code
    // bundled in the app, which scripts/build-app gathers into Acknowledgements.txt.
    private func showAbout() {
        var options: [NSApplication.AboutPanelOptionKey: Any] = [:]
        if let url = Bundle.main.url(forResource: "Acknowledgements", withExtension: "txt") {
            let text: String
            do {
                text = try String(contentsOf: url, encoding: .utf8)
            } catch {
                text = "Couldn't read the licenses: \(error.localizedDescription)"
            }
            options[.credits] = NSAttributedString(string: text, attributes: [
                .font: NSFont.monospacedSystemFont(ofSize: NSFont.smallSystemFontSize, weight: .regular),
                .foregroundColor: NSColor.labelColor,
            ])
        }
        NSApp.activate()
        NSApp.orderFrontStandardAboutPanel(options: options)
    }
}
