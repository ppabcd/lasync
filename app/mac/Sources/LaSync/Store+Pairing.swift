import AppKit
import UserNotifications

/// Secure connection: both devices show the same 6-digit code; the user confirms on both.
extension Store {
    var pairing: [PairRequest] { state?.pairing ?? [] }

    func connect(_ peer: Peer) {
        act(nil) { try await API.connect(peer: peer.id) }
    }

    func confirmPair(_ peer: Peer, always: Bool) {
        act(nil) { try await API.confirmPair(peer.id, always: always) }
    }

    func cancelPair(_ peer: Peer) {
        act(nil) { try await API.cancelPair(peer.id) }
    }

    func disconnect(_ peer: Peer) {
        let alert = NSAlert()
        alert.messageText = "Disconnect \(peer.name)?"
        alert.informativeText = "Both devices will need to reconnect with a code before they can send or sync again."
        alert.addButton(withTitle: "Disconnect")
        alert.addButton(withTitle: "Cancel")
        NSApp.activate(ignoringOtherApps: true)
        guard alert.runModal() == .alertFirstButtonReturn else { return }
        act("Disconnected from \(peer.name)") { try await API.disconnect(peer.id) }
    }

    /// Reconnect after a certificate change: forget the old pin, then start again.
    func reconnect(_ peer: Peer) {
        act(nil) {
            try await API.disconnect(peer.id)
            try await API.connect(peer: peer.id)
        }
    }

    func notifyPairing(_ items: [PairRequest]) {
        let ids = Set(items.filter(\.incoming).map { $0.id + $0.code })
        defer { seenPairing = ids }
        guard let seen = seenPairing else { return }
        for r in items where r.incoming && !seen.contains(r.id + r.code) {
            let c = UNMutableNotificationContent()
            c.title = "\(r.name) Wants to Connect"
            c.body = "Code \(spacedCode(r.code)). Open LaSync and make sure both devices show the same code."
            c.sound = .default
            UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: "pair-" + r.id, content: c, trigger: nil))
        }
    }
}

func spacedCode(_ code: String) -> String {
    guard code.count == 6 else { return code }
    return String(code.prefix(3)) + " " + String(code.suffix(3))
}
