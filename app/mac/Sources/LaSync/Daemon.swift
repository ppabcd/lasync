import Foundation

/// Runs the Go core (`lansync run`) bundled in Contents/Resources.
/// If a daemon is already running (e.g. started from a terminal), that one is used.
final class DaemonManager {
    private var process: Process?

    enum StartError: LocalizedError {
        case missingBinary, notResponding(String)
        var errorDescription: String? {
            switch self {
            case .missingBinary: return "The lansync core is missing from the app bundle."
            case .notResponding(let log): return "The lansync core is not responding. \(log)"
            }
        }
    }

    static var logURL: URL {
        let dir = FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("Library/Logs/LaSync")
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        return dir.appendingPathComponent("lansync.log")
    }

    func start() async throws {
        if await API.isUp() { return }

        guard let bin = Bundle.main.url(forResource: "lansync", withExtension: nil) else {
            throw StartError.missingBinary
        }
        FileManager.default.createFile(atPath: Self.logURL.path, contents: nil)
        let log = try FileHandle(forWritingTo: Self.logURL)

        let p = Process()
        p.executableURL = bin
        p.arguments = ["run"]
        p.standardOutput = log
        p.standardError = log
        try p.run()
        process = p

        for _ in 0..<40 {
            if await API.isUp() { return }
            if !p.isRunning { break }
            try await Task.sleep(for: .milliseconds(150))
        }
        let tail = (try? String(contentsOf: Self.logURL, encoding: .utf8))?
            .split(separator: "\n").suffix(2).joined(separator: " ") ?? ""
        throw StartError.notResponding(tail)
    }

    func stop() {
        guard let p = process, p.isRunning else { return }
        p.terminate() // SIGTERM: the core closes its sockets cleanly
        p.waitUntilExit()
    }
}
