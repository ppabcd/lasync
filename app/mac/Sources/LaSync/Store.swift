import AppKit
import Foundation
import ServiceManagement
import UserNotifications

@MainActor
final class Store: ObservableObject {
    @Published var state: DaemonState?
    @Published var links: [LinkInfo] = []
    @Published var error: String?
    @Published var toast: String?

    let daemon = DaemonManager()
    private var seenReceived: Set<String>?
    var seenPairing: Set<String>?
    private var toastTask: Task<Void, Never>?
    var notifiedUpdate: String?
    var relaunching = false

    /// The app's store, so quitting can stop the core even if the panel was never opened.
    static weak var main: Store?

    init() {
        Store.main = self
        Task { await run() }
    }

    var onlinePeers: [Peer] { (state?.peers ?? []).filter(\.online) }
    var pairedPeers: [Peer] { onlinePeers.filter(\.paired) }
    var jobs: [Job] { Array((state?.jobs ?? []).prefix(8)) }
    var incoming: [Incoming] { state?.incoming ?? [] }
    var received: [Received] { Array((state?.received ?? []).prefix(6)) }
    var activeTransfers: Int {
        jobs.filter { !["done", "failed"].contains($0.status) }.count + incoming.count
    }
        var busy: Bool {
        jobs.contains { !["done", "failed"].contains($0.status) } || !incoming.isEmpty
            || folders.contains { $0.state == "syncing" }
    }

    // MARK: launch at login

    @Published var launchAtLogin = SMAppService.mainApp.status == .enabled

    func setLaunchAtLogin(_ on: Bool) {
        do {
            if on { try SMAppService.mainApp.register() } else { try SMAppService.mainApp.unregister() }
        } catch {
            show("Couldn’t change Open at Login: \(error.localizedDescription)")
        }
        launchAtLogin = SMAppService.mainApp.status == .enabled
        if on && SMAppService.mainApp.status == .requiresApproval {
            show("Allow LaSync in System Settings → General → Login Items")
            SMAppService.openSystemSettingsLoginItems()
        }
    }

    // MARK: no sleep while busy

    // A sleeping Mac drops the cable and the transfer. While anything is moving, prevent idle
    // sleep (the display may still turn off); closing the lid still sleeps as usual.
    private var sleepActivity: NSObjectProtocol?

    private func updateSleepGuard() {
        if busy, sleepActivity == nil {
            sleepActivity = ProcessInfo.processInfo.beginActivity(
                options: [.idleSystemSleepDisabled, .userInitiated], reason: "LaSync is transferring files")
        } else if !busy, let a = sleepActivity {
            ProcessInfo.processInfo.endActivity(a)
            sleepActivity = nil
        }
    }
    var hint: String? {
        links.first { $0.hint != nil }?.hint.map { $0.replacingOccurrences(of: #" → .*$"#, with: "", options: .regularExpression) }
    }

    private func run() async {
        // Ask in the background: the core must not wait for the user to answer the prompt.
        Task { _ = try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound]) }
        do {
            try await daemon.start()
        } catch {
            self.error = error.localizedDescription
            return
        }
        Task { await pollLinks() }
        while !Task.isCancelled {
            do {
                let s = try await API.state()
                if s != state { state = s }
                updateSleepGuard()
                if error != nil { error = nil }
                notifyNewFiles(s.received ?? [])
                notifyPairing(s.pairing ?? [])
                followUpdate(s.update)
            } catch {
                self.error = "Can’t reach the core: \(error.localizedDescription)"
            }
            try? await Task.sleep(for: .milliseconds(busy ? 500 : 1000))
        }
    }

    private func pollLinks() async {
        while !Task.isCancelled {
            if let l = try? await API.links(), l != links { links = l }
            try? await Task.sleep(for: .seconds(10))
        }
    }

    private func notifyNewFiles(_ items: [Received]) {
        let ids = Set(items.map(\.id))
        defer { seenReceived = ids }
        guard let seen = seenReceived else { return } // on start, do not notify about old files
        for r in items where !seen.contains(r.id) {
            let c = UNMutableNotificationContent()
            c.title = "File Received"
            c.body = r.folder == true
            ? "Folder \(r.name) from \(r.from) (\(filesText(r.files ?? 0)), \(humanSize(r.size)))"
            : "\(r.name) from \(r.from) (\(humanSize(r.size)))"
            c.sound = .default
            UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: r.id, content: c, trigger: nil))
        }
    }

    func send(to peer: Peer, urls: [URL]) {
        let files = urls
        guard !files.isEmpty else { return }
        Task {
            var failed: [String] = []
            for f in files {
                do { try await API.send(peer: peer.id, file: f.path) } catch {
                    failed.append("\(f.lastPathComponent): \(error.localizedDescription)")
                }
            }
            show(failed.isEmpty ? (files.count == 1 ? "Sending \(files[0].lastPathComponent)…" : "Sending \(files.count) files…")
                 : failed.joined(separator: "\n"))
        }
    }

    func pickAndSend(to peer: Peer) {
        let panel = NSOpenPanel()
        panel.title = "Send to \(peer.name)"
        panel.prompt = "Send"
        panel.allowsMultipleSelection = true
        panel.canChooseDirectories = true
        panel.message = "Choose files or folders"
        NSApp.activate(ignoringOtherApps: true)
        if panel.runModal() == .OK { send(to: peer, urls: panel.urls) }
    }

    // MARK: speed test

    @Published var hiddenSpeed: Set<String> = [] // results the user closed

    func speedReport(for peer: Peer) -> SpeedReport? {
        guard let r = state?.speed?.first(where: { $0.peerId == peer.id }) else { return nil }
        return hiddenSpeed.contains(peer.id + "|" + String(r.started.timeIntervalSince1970)) ? nil : r
    }

    func hideSpeed(_ r: SpeedReport) {
        hiddenSpeed.insert(r.peerId + "|" + String(r.started.timeIntervalSince1970))
    }

    func speedTest(_ peer: Peer) {
        act(nil) { try await API.speedTest(peer: peer.id) }
    }

    // MARK: folder sync

    var folders: [SyncFolder] { state?.folders ?? [] }
    var invites: [Invite] { state?.invites ?? [] }

    private func pickFolder(title: String, prompt: String, canCreate: Bool) -> URL? {
        let panel = NSOpenPanel()
        panel.title = title
        panel.prompt = prompt
        panel.canChooseFiles = false
        panel.canChooseDirectories = true
        panel.canCreateDirectories = canCreate
        panel.allowsMultipleSelection = false
        NSApp.activate(ignoringOtherApps: true)
        return panel.runModal() == .OK ? panel.url : nil
    }

    func addFolder(with peer: Peer) {
        guard let url = pickFolder(title: "Sync a Folder with \(peer.name)", prompt: "Sync", canCreate: true) else { return }
        act("Invite sent to \(peer.name). Accept it there to start syncing.") {
            try await API.addFolder(path: url.path, peer: peer.id)
        }
    }

    func accept(_ inv: Invite, chooseLocation: Bool) {
        var path: String?
        if chooseLocation {
            guard let url = pickFolder(title: "Save “\(inv.label)” To…", prompt: "Choose", canCreate: true) else { return }
            path = url.path
        }
        act("Started syncing “\(inv.label)”") { try await API.acceptInvite(inv.folderId, path: path) }
    }

    func decline(_ inv: Invite) {
        act(nil) { try await API.declineInvite(inv.folderId) }
    }

    func stopSync(_ f: SyncFolder) {
        let alert = NSAlert()
        alert.messageText = "Stop syncing “\(f.label)”?"
        alert.informativeText = "Files on this Mac won’t be deleted. Future changes will no longer be sent or received."
        alert.addButton(withTitle: "Stop Syncing")
        alert.addButton(withTitle: "Cancel")
        NSApp.activate(ignoringOtherApps: true)
        guard alert.runModal() == .alertFirstButtonReturn else { return }
        act(nil) { try await API.removeFolder(f.id) }
    }

    func act(_ ok: String?, _ op: @escaping () async throws -> Void) {
        Task {
            do {
                try await op()
                if let ok { show(ok) }
                if let s = try? await API.state() { state = s }
            } catch {
                show(error.localizedDescription)
            }
        }
    }

    func reveal(_ path: String) {
        NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: path)])
    }

    /// The core's activity log (paths used, switches, errors), opened in Console.
    func openLog() {
        NSWorkspace.shared.open(DaemonManager.logURL)
    }

    func openReceivedFolder() {
        guard let dir = state?.recvDir else { return }
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        NSWorkspace.shared.open(URL(fileURLWithPath: dir))
    }

    func show(_ msg: String) {
        toast = msg
        toastTask?.cancel()
        toastTask = Task {
            try? await Task.sleep(for: .seconds(3.5))
            if !Task.isCancelled { toast = nil }
        }
    }
}
