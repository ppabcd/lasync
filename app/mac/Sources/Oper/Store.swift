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
    private var toastTask: Task<Void, Never>?

    init() {
        Task { await run() }
    }

    var onlinePeers: [Peer] { (state?.peers ?? []).filter(\.online) }
    var jobs: [Job] { Array((state?.jobs ?? []).prefix(8)) }
    var incoming: [Incoming] { state?.incoming ?? [] }
    var received: [Received] { Array((state?.received ?? []).prefix(6)) }
    var busy: Bool {
        jobs.contains { !["done", "failed"].contains($0.status) } || !incoming.isEmpty
            || folders.contains { $0.state == "syncing" }
    }

    // ---- buka saat login ----

    @Published var launchAtLogin = SMAppService.mainApp.status == .enabled

    func setLaunchAtLogin(_ on: Bool) {
        do {
            if on { try SMAppService.mainApp.register() } else { try SMAppService.mainApp.unregister() }
        } catch {
            show("Gagal mengubah Buka saat Login: \(error.localizedDescription)")
        }
        launchAtLogin = SMAppService.mainApp.status == .enabled
        if on && SMAppService.mainApp.status == .requiresApproval {
            show("Izinkan Oper di Pengaturan Sistem → Umum → Item Login")
            SMAppService.openSystemSettingsLoginItems()
        }
    }

    // ---- jangan tidur saat sibuk ----

    // Mac yang tidur memutus kabel dan transfer. Selama ada transfer / sync, cegah tidur
    // otomatis (layar tetap boleh mati); tutup laptop tetap menidurkan seperti biasa.
    private var sleepActivity: NSObjectProtocol?

    private func updateSleepGuard() {
        if busy, sleepActivity == nil {
            sleepActivity = ProcessInfo.processInfo.beginActivity(
                options: [.idleSystemSleepDisabled, .userInitiated], reason: "Oper sedang mentransfer file")
        } else if !busy, let a = sleepActivity {
            ProcessInfo.processInfo.endActivity(a)
            sleepActivity = nil
        }
    }
    var hint: String? {
        links.first { $0.hint != nil }?.hint.map { $0.replacingOccurrences(of: #" → jalankan.*$"#, with: "", options: .regularExpression) }
    }

    private func run() async {
        _ = try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound])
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
            } catch {
                self.error = "Tidak bisa menghubungi core: \(error.localizedDescription)"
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
        guard let seen = seenReceived else { return } // saat start, jangan notifikasi file lama
        for r in items where !seen.contains(r.id) {
            let c = UNMutableNotificationContent()
            c.title = "File diterima"
            c.body = r.folder == true
            ? "Folder \(r.name) dari \(r.from) (\(r.files ?? 0) file, \(humanSize(r.size)))"
            : "\(r.name) dari \(r.from) (\(humanSize(r.size)))"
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
            show(failed.isEmpty ? (files.count == 1 ? "Mengirim \(files[0].lastPathComponent)…" : "Mengirim \(files.count) file…")
                 : failed.joined(separator: "\n"))
        }
    }

    func pickAndSend(to peer: Peer) {
        let panel = NSOpenPanel()
        panel.title = "Kirim ke \(peer.name)"
        panel.prompt = "Kirim"
        panel.allowsMultipleSelection = true
        panel.canChooseDirectories = true
        panel.message = "Pilih file atau folder"
        NSApp.activate(ignoringOtherApps: true)
        if panel.runModal() == .OK { send(to: peer, urls: panel.urls) }
    }

    // ---- speed test ----

    @Published var hiddenSpeed: Set<String> = [] // peer yang hasilnya sudah ditutup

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

    // ---- folder sync ----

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
        guard let url = pickFolder(title: "Sync folder dengan \(peer.name)", prompt: "Sync", canCreate: true) else { return }
        act("Undangan dikirim ke \(peer.name). Terima di sana untuk mulai sync.") {
            try await API.addFolder(path: url.path, peer: peer.id)
        }
    }

    func accept(_ inv: Invite, chooseLocation: Bool) {
        var path: String?
        if chooseLocation {
            guard let url = pickFolder(title: "Simpan “\(inv.label)” di…", prompt: "Pilih", canCreate: true) else { return }
            path = url.path
        }
        act("“\(inv.label)” mulai disinkronkan") { try await API.acceptInvite(inv.folderId, path: path) }
    }

    func decline(_ inv: Invite) {
        act(nil) { try await API.declineInvite(inv.folderId) }
    }

    func stopSync(_ f: SyncFolder) {
        let alert = NSAlert()
        alert.messageText = "Berhenti sync “\(f.label)”?"
        alert.informativeText = "File di Mac ini tidak dihapus. Perubahan berikutnya tidak lagi dikirim atau diterima."
        alert.addButton(withTitle: "Berhenti Sync")
        alert.addButton(withTitle: "Batal")
        NSApp.activate(ignoringOtherApps: true)
        guard alert.runModal() == .alertFirstButtonReturn else { return }
        act(nil) { try await API.removeFolder(f.id) }
    }

    private func act(_ ok: String?, _ op: @escaping () async throws -> Void) {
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
