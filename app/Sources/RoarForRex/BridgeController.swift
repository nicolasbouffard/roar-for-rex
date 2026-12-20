import AVFoundation
import AppKit
import Observation
import ServiceManagement
import os

/// The helper's states, as `bridge.State` numbers them in the Go code.
enum BridgeState: Int, Decodable {
    case unknown = 0
    case connecting = 1
    case waiting = 2
    case recording = 3
    case disconnected = 4
    case notReady = 5
    case noSession = 6
}

/// One line of the helper's standard output.
struct HelperEvent: Decodable {
    let state: BridgeState
    let error: String?
}

/// Runs the roar-for-rex helper, feeds it the microphone while it records, and keeps the settings.
@MainActor
@Observable
final class BridgeController {
    private enum Key {
        static let host = "host"
        static let session = "session"
        static let maxMinutes = "maxMinutes"
        static let enabled = "enabled"
    }

    private static let restartDelay: Duration = .seconds(5)
    private static let maxLogBytes: UInt64 = 5 << 20

    private(set) var host: String
    private(set) var session: String
    private(set) var maxMinutes: Int
    private(set) var isEnabled: Bool
    private(set) var state: BridgeState = .unknown
    private(set) var problem: String?
    private(set) var microphoneDenied = false
    private(set) var opensAtLogin = SMAppService.mainApp.status == .enabled

    @ObservationIgnored private var process: Process?
    @ObservationIgnored private var restartTask: Task<Void, Never>?
    @ObservationIgnored private let capture = AudioCapture()
    @ObservationIgnored private let settingsWindow = SettingsWindow()
    @ObservationIgnored private let logger = Logger(subsystem: "io.github.nicolasbouffard.roar-for-rex", category: "app")
    @ObservationIgnored private let logURL: URL
    @ObservationIgnored private let logHandle: FileHandle?

    init() {
        let defaults = UserDefaults.standard
        host = defaults.string(forKey: Key.host) ?? ""
        session = defaults.string(forKey: Key.session) ?? ""
        let minutes = defaults.integer(forKey: Key.maxMinutes)
        maxMinutes = minutes > 0 ? minutes : 10
        isEnabled = defaults.object(forKey: Key.enabled) as? Bool ?? true
        logURL = FileManager.default.homeDirectoryForCurrentUser
            .appending(path: "Library/Logs/Roar for Rex/roar-for-rex.log")
        logHandle = Self.openLog(at: logURL)
        start()
        if host.isEmpty {
            // First launch: there is nothing to do until the remote Mac is known.
            Task { @MainActor in
                self.showSettings()
            }
        }
    }

    var symbolName: String {
        if !isEnabled || host.isEmpty || microphoneDenied {
            return "mic.slash"
        }
        switch state {
        case .recording:
            return "mic.fill"
        case .disconnected, .notReady:
            return "mic.slash"
        case .unknown, .connecting, .waiting, .noSession:
            return "mic"
        }
    }

    var statusText: String {
        if host.isEmpty {
            return "Choose the remote Mac in Settings"
        }
        if !isEnabled {
            return "Off"
        }
        if microphoneDenied {
            return "No access to the microphone"
        }
        switch state {
        case .unknown, .connecting:
            return "Connecting to \(host)…"
        case .waiting:
            return "Ready: \(host)"
        case .recording:
            return "Microphone on: \(host) is recording"
        case .disconnected:
            return "Not connected to \(host), retrying"
        case .notReady:
            return "Rex Microphone isn't ready on \(host)"
        case .noSession:
            return "Waiting for a Rex session on \(host)"
        }
    }

    func setEnabled(_ enabled: Bool) {
        isEnabled = enabled
        UserDefaults.standard.set(enabled, forKey: Key.enabled)
        if enabled {
            start()
        } else {
            stop()
        }
    }

    func apply(host: String, session: String, maxMinutes: Int) {
        self.host = host.trimmingCharacters(in: .whitespacesAndNewlines)
        self.session = session.trimmingCharacters(in: .whitespacesAndNewlines)
        self.maxMinutes = maxMinutes
        let defaults = UserDefaults.standard
        defaults.set(self.host, forKey: Key.host)
        defaults.set(self.session, forKey: Key.session)
        defaults.set(maxMinutes, forKey: Key.maxMinutes)
        stop()
        start()
    }

    func setOpensAtLogin(_ opens: Bool) {
        do {
            if opens {
                try SMAppService.mainApp.register()
            } else {
                try SMAppService.mainApp.unregister()
            }
            problem = nil
        } catch {
            problem = "Couldn't change Open at Login: \(error.localizedDescription)"
            log("Couldn't change Open at Login: \(error.localizedDescription)")
        }
        let status = SMAppService.mainApp.status
        opensAtLogin = status == .enabled
        if status == .requiresApproval {
            SMAppService.openSystemSettingsLoginItems()
        }
    }

    func showSettings() {
        settingsWindow.show(controller: self)
    }

    func showLog() {
        NSWorkspace.shared.open(logURL)
    }

    func openMicrophoneSettings() {
        if let url = URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_Microphone") {
            NSWorkspace.shared.open(url)
        }
    }

    private func start() {
        guard isEnabled, !host.isEmpty, process == nil else {
            return
        }
        restartTask?.cancel()
        Task {
            guard await microphoneAllowed() else {
                return
            }
            launchHelper()
        }
    }

    private func microphoneAllowed() async -> Bool {
        switch AVCaptureDevice.authorizationStatus(for: .audio) {
        case .authorized:
            microphoneDenied = false
        case .notDetermined:
            microphoneDenied = !(await AVCaptureDevice.requestAccess(for: .audio))
        default:
            microphoneDenied = true
        }
        return !microphoneDenied
    }

    private func launchHelper() {
        guard isEnabled, !host.isEmpty, process == nil else {
            return
        }
        guard let helper = Bundle.main.url(forAuxiliaryExecutable: "roar-for-rex") else {
            problem = "The app is missing its roar-for-rex helper."
            return
        }
        let process = Process()
        process.executableURL = helper
        var arguments = ["--app", "--max-duration", "\(maxMinutes)m"]
        if !session.isEmpty {
            arguments += ["--session", session]
        }
        process.arguments = arguments + ["--", host]
        let input = Pipe()
        let output = Pipe()
        process.standardInput = input
        process.standardOutput = output
        process.standardError = logHandle ?? FileHandle.nullDevice
        let lines = LineSplitter()
        output.fileHandleForReading.readabilityHandler = { [weak self] handle in
            let data = handle.availableData
            if data.isEmpty {
                handle.readabilityHandler = nil
                return
            }
            for line in lines.feed(data) {
                Task { @MainActor in
                    self?.handle(line: line)
                }
            }
        }
        process.terminationHandler = { [weak self] ended in
            let status = ended.terminationStatus
            Task { @MainActor in
                self?.helperExited(process: ended, status: status)
            }
        }
        do {
            try process.run()
        } catch {
            problem = "Couldn't start the helper: \(error.localizedDescription)"
            log("Couldn't start the helper: \(error.localizedDescription)")
            return
        }
        capture.output = input.fileHandleForWriting
        self.process = process
        state = .connecting
        problem = nil
    }

    private func stop() {
        restartTask?.cancel()
        restartTask = nil
        capture.stop()
        capture.output = nil
        if let process {
            // On SIGTERM the helper turns the microphone off and gives the microphone block back.
            process.terminate()
        }
        process = nil
        state = .unknown
    }

    private func handle(line: Data) {
        let event: HelperEvent
        do {
            event = try JSONDecoder().decode(HelperEvent.self, from: line)
        } catch {
            log("Couldn't read the helper's state: \(error.localizedDescription)")
            return
        }
        state = event.state
        problem = event.error
        if event.state == .recording {
            do {
                try capture.start()
            } catch {
                problem = "Couldn't record: \(error.localizedDescription)"
                log("Couldn't record: \(error.localizedDescription)")
            }
        } else {
            capture.stop()
        }
    }

    private func helperExited(process ended: Process, status: Int32) {
        guard ended === process else {
            return
        }
        capture.stop()
        capture.output = nil
        process = nil
        guard isEnabled else {
            state = .unknown
            return
        }
        state = .disconnected
        log("The helper exited with status \(status), restarting it")
        restartTask = Task {
            try? await Task.sleep(for: Self.restartDelay)
            guard !Task.isCancelled else {
                return
            }
            start()
        }
    }

    private func log(_ message: String) {
        logger.notice("\(message, privacy: .public)")
        let line = "time=\(Date.now.ISO8601Format()) app=\"\(message)\"\n"
        logHandle?.write(Data(line.utf8))
    }

    /// Opens the log in append mode, so that the helper, which writes to it directly, and the app never
    /// overwrite each other. A log over the size limit starts over.
    private static func openLog(at url: URL) -> FileHandle? {
        let manager = FileManager.default
        do {
            try manager.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
            if let size = try? manager.attributesOfItem(atPath: url.path)[.size] as? UInt64, size > maxLogBytes {
                try manager.removeItem(at: url)
            }
        } catch {
            return nil
        }
        let fd = open(url.path, O_WRONLY | O_APPEND | O_CREAT, 0o644)
        guard fd >= 0 else {
            return nil
        }
        return FileHandle(fileDescriptor: fd, closeOnDealloc: true)
    }
}

/// Cuts the helper's output into lines. It is only used from the pipe's reading thread.
private final class LineSplitter {
    private var buffer = Data()

    func feed(_ data: Data) -> [Data] {
        buffer.append(data)
        var lines: [Data] = []
        while let end = buffer.firstIndex(of: UInt8(ascii: "\n")) {
            lines.append(Data(buffer[buffer.startIndex..<end]))
            buffer.removeSubrange(buffer.startIndex...end)
        }
        return lines
    }
}
