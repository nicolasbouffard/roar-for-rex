import AVFoundation
import os

/// Records the default input device as 16 kHz mono signed 16-bit little-endian samples, the format the helper
/// streams to Rex Microphone, and writes them to `output`.
final class AudioCapture {
    enum CaptureError: LocalizedError {
        case noInput

        var errorDescription: String? {
            "No microphone is available."
        }
    }

    var output: FileHandle?

    private var engine: AVAudioEngine?
    private let writes = DispatchQueue(label: "rex-mic-bridge.audio-output")
    private let logger = Logger(subsystem: "io.github.nicolasbouffard.rex-mic-bridge", category: "audio")
    private let target = AVAudioFormat(commonFormat: .pcmFormatInt16, sampleRate: 16000, channels: 1, interleaved: true)!

    var isRunning: Bool {
        engine != nil
    }

    func start() throws {
        guard engine == nil, let output else {
            return
        }
        // A new engine each time follows the input device chosen in System Settings at that moment.
        let engine = AVAudioEngine()
        let input = engine.inputNode
        let format = input.outputFormat(forBus: 0)
        guard format.sampleRate > 0, format.channelCount > 0,
              let converter = AVAudioConverter(from: format, to: target) else {
            throw CaptureError.noInput
        }
        let target = self.target
        let writes = self.writes
        let logger = self.logger
        input.installTap(onBus: 0, bufferSize: 1024, format: format) { buffer, _ in
            let capacity = AVAudioFrameCount(Double(buffer.frameLength) * target.sampleRate / format.sampleRate) + 32
            guard let converted = AVAudioPCMBuffer(pcmFormat: target, frameCapacity: capacity) else {
                return
            }
            var fed = false
            var error: NSError?
            converter.convert(to: converted, error: &error) { _, status in
                if fed {
                    status.pointee = .noDataNow
                    return nil
                }
                fed = true
                status.pointee = .haveData
                return buffer
            }
            if let error {
                logger.error("Couldn't convert audio: \(error.localizedDescription, privacy: .public)")
                return
            }
            guard converted.frameLength > 0, let samples = converted.int16ChannelData else {
                return
            }
            let data = Data(bytes: samples[0], count: Int(converted.frameLength) * MemoryLayout<Int16>.size)
            // Writing can block while the helper is busy: keep it off the audio thread.
            writes.async {
                do {
                    try output.write(contentsOf: data)
                } catch {
                    logger.debug("Couldn't send audio to the helper: \(error.localizedDescription, privacy: .public)")
                }
            }
        }
        engine.prepare()
        do {
            try engine.start()
        } catch {
            input.removeTap(onBus: 0)
            throw error
        }
        self.engine = engine
    }

    func stop() {
        guard let engine else {
            return
        }
        engine.inputNode.removeTap(onBus: 0)
        engine.stop()
        self.engine = nil
    }
}
