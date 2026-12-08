import SwiftUI

/// Trailing controls of a device row, by connection state.
struct PeerActions: View {
    @EnvironmentObject var store: Store
    let peer: Peer
    let hover: Bool

    var body: some View {
        switch peer.pair ?? "" {
        case "paired":
            Button("Send…") { store.pickAndSend(to: peer) }
                .help("Choose files or folders to send to \(peer.name)")
                .controlSize(.small)
            moreMenu
        case "pending", "waiting":
            EmptyView()
        case "mismatch":
            Button("Reconnect") { store.reconnect(peer) }
                .controlSize(.small)
        default:
            Button("Connect") { store.connect(peer) }
                .help("Connect securely: both devices show the same code")
                .controlSize(.small)
        }
    }

    private var moreMenu: some View {
        Menu {
            Button("Speed Test") { store.speedTest(peer) }
                .disabled(store.speedReport(for: peer)?.running == true)
            Divider()
            Button("Disconnect…") { store.disconnect(peer) }
        } label: { Image(systemName: "ellipsis.circle") }
            .menuStyle(.borderlessButton)
            .menuIndicator(.hidden)
            .fixedSize()
            .opacity(hover ? 1 : 0.6)
    }
}

/// Shown under a device row while connecting: the code to compare, or what we wait for.
struct PairPanel: View {
    @EnvironmentObject var store: Store
    let peer: Peer

    var body: some View {
        switch peer.pair ?? "" {
        case "pending": codePanel
        case "waiting": waitingPanel
        case "mismatch": mismatchPanel
        default: EmptyView()
        }
    }

    private var codePanel: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(spacedCode(peer.code ?? ""))
                .font(.system(size: 22, weight: .semibold, design: .monospaced))
                .textSelection(.enabled)
            Text("Make sure \(peer.name) shows the same code. If it differs, press Cancel.")
                .font(.caption).foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            HStack {
                Button("Cancel") { store.cancelPair(peer) }
                Spacer()
                Menu("Codes Match") {
                    Button("Always Trust") { store.confirmPair(peer, always: true) }
                    Button("This Session Only") { store.confirmPair(peer, always: false) }
                } primaryAction: {
                    store.confirmPair(peer, always: true)
                }
                .menuStyle(.button)
                .fixedSize()
                .keyboardShortcut(.defaultAction)
            }
            .controlSize(.small)
        }
        .padding(10)
        .background(RoundedRectangle(cornerRadius: 8).fill(Color.primary.opacity(0.05)))
    }

    private var waitingPanel: some View {
        HStack(spacing: 8) {
            ProgressView().controlSize(.small)
            Text("Waiting for \(peer.name) to accept…").font(.caption).foregroundStyle(.secondary)
            Spacer()
            Button("Cancel") { store.act(nil) { try await API.disconnect(peer.id) } }
                .controlSize(.small)
        }
    }

    private var mismatchPanel: some View {
        Label {
            Text("\(peer.name)’s certificate changed. LaSync may have been reinstalled there, or someone may be intercepting the connection. Reconnect only if you’re sure.")
                .font(.caption).fixedSize(horizontal: false, vertical: true)
        } icon: {
            Image(systemName: "exclamationmark.shield.fill").foregroundStyle(.red)
        }
    }
}

extension Peer {
    /// Subtitle while not (fully) connected; nil when connected.
    var pairSubtitle: String? {
        switch pair ?? "" {
        case "paired": return nil
        case "pending": return "Compare the code"
        case "waiting": return "Waiting for confirmation"
        case "mismatch": return "Certificate changed"
        default: return "Not connected"
        }
    }
}
