import AppKit
import SwiftUI

// Styled like a macOS menu bar panel (Wi-Fi / Bluetooth in Control Center): small grey
// section titles, plain rows highlighted on hover, standard buttons.

enum PanelTab: Hashable { case devices, folders, history }

struct ContentView: View {
    @EnvironmentObject var store: Store
    @State private var tab: PanelTab = .devices

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Header()
                .padding(.horizontal, 14)
                .padding(.top, 12)
                .padding(.bottom, 8)

            if let err = store.error {
                Notice(symbol: "exclamationmark.triangle.fill", tint: .red, text: err)
            }
            if let hint = store.hint {
                Notice(symbol: "tortoise.fill", tint: .orange, text: hint)
            }
            if let up = store.update, up.available || up.installing {
                UpdateBanner(update: up)
            }

            PanelTabBar(tab: $tab, invites: store.invites.count, active: store.activeTransfers)
                .padding(.horizontal, 10)
                .padding(.bottom, 6)

            Divider().padding(.horizontal, 14)

            ScrollView {
                VStack(alignment: .leading, spacing: 10) {
                    switch tab {
                    case .devices:
                        PeersSection()
                    case .folders:
                        if !store.invites.isEmpty { InvitesSection() }
                        FoldersSection()
                    case .history:
                        if !store.jobs.isEmpty || !store.incoming.isEmpty { TransfersSection() }
                        ReceivedSection()
                    }
                }
                .padding(.horizontal, 6)
                .padding(.vertical, 8)
            }
            .frame(maxHeight: 560)
            .fixedSize(horizontal: false, vertical: true)

            Divider().padding(.horizontal, 14)
            VStack(spacing: 0) {
                MenuRow(title: "Open at Login", checked: store.launchAtLogin) {
                    store.setLaunchAtLogin(!store.launchAtLogin)
                }
                MenuRow(title: "Open Received Folder") { store.openReceivedFolder() }
                MenuRow(title: "View Log") { store.openLog() }
                MenuRow(title: "Check for Updates…") { store.checkForUpdates() }
                MenuRow(title: "Quit LaSync") { NSApp.terminate(nil) }
            }
            .padding(6)
        }
        .frame(width: 340)
        .overlay(alignment: .bottom) {
            if let t = store.toast {
                Text(t)
                    .font(.callout)
                    .multilineTextAlignment(.center)
                    .padding(.horizontal, 12).padding(.vertical, 8)
                    .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 8))
                    .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(.separator))
                    .padding(.horizontal, 16)
                    .padding(.bottom, 70)
                    .transition(.opacity)
            }
        }
        .animation(.easeOut(duration: 0.15), value: store.toast)
    }
}

// MARK: - header

private struct Header: View {
    @EnvironmentObject var store: Store

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text("LaSync").font(.headline)
            Text(subtitle).font(.subheadline).foregroundStyle(.secondary).lineLimit(1)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var subtitle: String {
        guard let s = store.state else { return "Starting…" }
        let links = store.links.map { l in
            l.wired ? "Cable" + (l.speedText.isEmpty ? "" : " \(l.speedText)") : "Wi-Fi"
        }
        return ([s.me.name] + links).joined(separator: " · ")
    }
}

// MARK: - invites

private struct InvitesSection: View {
    @EnvironmentObject var store: Store

    var body: some View {
        Section("Sync Invites") {
            ForEach(store.invites) { inv in
                HStack(spacing: 10) {
                    RowIcon(symbol: "folder.badge.plus")
                    VStack(alignment: .leading, spacing: 1) {
                        Text(inv.label).lineLimit(1)
                        Text("From \(inv.fromName)").font(.caption).foregroundStyle(.secondary)
                    }
                    Spacer(minLength: 6)
                    Button("Decline") { store.decline(inv) }
                        .controlSize(.small)
                    Menu("Accept") {
                        Button("Save to ~/LaSync/\(inv.label)") { store.accept(inv, chooseLocation: false) }
                        Button("Choose Location…") { store.accept(inv, chooseLocation: true) }
                    } primaryAction: {
                        store.accept(inv, chooseLocation: false)
                    }
                    .menuStyle(.button)
                    .controlSize(.small)
                    .fixedSize()
                }
                .rowPadding()
            }
        }
    }
}

// MARK: - devices

private struct PeersSection: View {
    @EnvironmentObject var store: Store

    var body: some View {
        Section("Devices") {
            if store.onlinePeers.isEmpty {
                HStack(spacing: 10) {
                    ProgressView().controlSize(.small).frame(width: 26)
                    VStack(alignment: .leading, spacing: 1) {
                        Text("Looking for devices…")
                        Text("Open LaSync on another computer connected by LAN cable or on the same Wi-Fi.")
                            .font(.caption).foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .rowPadding()
            } else {
                ForEach(store.onlinePeers) { p in PeerRow(peer: p) }
            }
        }
    }
}

private struct PeerRow: View {
    @EnvironmentObject var store: Store
    let peer: Peer
    @State private var targeted = false
    @State private var hover = false

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 10) {
                RowIcon(symbol: peer.os == "darwin" ? "laptopcomputer" : "desktopcomputer", filled: true)
                VStack(alignment: .leading, spacing: 1) {
                    Text(peer.name).lineLimit(1)
                    Text(targeted ? "Drop to send" : peer.pairSubtitle ?? route)
                        .font(.caption).foregroundStyle(.secondary)
                }
                Spacer(minLength: 6)
                PeerActions(peer: peer, hover: hover)
            }
            PairPanel(peer: peer).padding(.leading, 36)
            if let r = store.speedReport(for: peer) {
                SpeedView(report: r).padding(.leading, 36)
            }
        }
        .rowPadding()
        .background(RoundedRectangle(cornerRadius: 6).fill(
            targeted ? Color.accentColor.opacity(0.25) : hover ? Color.primary.opacity(0.06) : .clear))
        .onHover { hover = $0 }
        .dropDestination(for: URL.self) { urls, _ in
            guard peer.paired else { return false }
            store.send(to: peer, urls: urls)
            return true
        } isTargeted: { targeted = $0 && peer.paired }
    }

    private var route: String {
        switch (peer.hasCable, peer.hasLAN) {
        case (true, true): return "Cable and Wi-Fi"
        case (true, false): return "Cable"
        default: return "Wi-Fi"
        }
    }
}

private struct SpeedView: View {
    @EnvironmentObject var store: Store
    let report: SpeedReport

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            ForEach(Array((report.results ?? []).enumerated()), id: \.offset) { _, r in
                HStack(spacing: 6) {
                    Text(r.kindLabel).frame(width: 40, alignment: .leading)
                    if let e = r.error {
                        Text(e).foregroundStyle(.secondary).lineLimit(2)
                    } else {
                        Text(r.pingMs > 0 ? String(format: "%.1f ms", r.pingMs) : "–")
                            .frame(width: 50, alignment: .trailing)
                        Label(r.downMbs > 0 ? speedText(r.downMbs) : "…", systemImage: "arrow.down")
                            .frame(width: 80, alignment: .trailing)
                            .help(mbitText(r.downMbs))
                        Label(r.upMbs > 0 ? speedText(r.upMbs) : "…", systemImage: "arrow.up")
                            .frame(width: 80, alignment: .trailing)
                            .help(mbitText(r.upMbs))
                    }
                }
                .labelStyle(CompactLabel())
            }
            HStack(spacing: 6) {
                if report.running {
                    ProgressView().controlSize(.mini)
                    Text(report.phase ?? "Measuring…")
                } else if let e = report.error {
                    Text(e)
                } else {
                    Text("Speed test complete")
                    Spacer()
                    Button("Run Again") { store.speedTest(peerFromReport) }.buttonStyle(.link)
                    Button("Close") { store.hideSpeed(report) }.buttonStyle(.link)
                }
            }
            .foregroundStyle(.secondary)
        }
        .font(.caption.monospacedDigit())
        .padding(.top, 2)
    }

    private var peerFromReport: Peer {
        store.onlinePeers.first { $0.id == report.peerId }
            ?? Peer(id: report.peerId, name: report.peer, os: "", addrs: nil, online: true)
    }
}

private struct CompactLabel: LabelStyle {
    func makeBody(configuration: Configuration) -> some View {
        HStack(spacing: 2) { configuration.icon.imageScale(.small); configuration.title }
    }
}

// MARK: - folder sync

private struct FoldersSection: View {
    @EnvironmentObject var store: Store

    var body: some View {
        Section("Synced Folders", accessory: { addButton }) {
            if store.folders.isEmpty {
                Text("A synced folder keeps the same contents on both computers.")
                    .font(.caption).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .rowPadding()
            }
            ForEach(store.folders) { f in FolderRow(folder: f) }
        }
    }

    @ViewBuilder private var addButton: some View {
        let peers = store.pairedPeers
        if peers.count == 1 {
            Button { store.addFolder(with: peers[0]) } label: { Image(systemName: "plus") }
                .help("Sync a Folder with \(peers[0].name)")
                .buttonStyle(.borderless)
        } else {
            Menu {
                ForEach(peers) { p in Button("With \(p.name)…") { store.addFolder(with: p) } }
            } label: { Image(systemName: "plus") }
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)
                .fixedSize()
                .disabled(peers.isEmpty)
                .help(peers.isEmpty ? "No connected devices yet" : "Sync a New Folder")
        }
    }
}

private struct FolderRow: View {
    @EnvironmentObject var store: Store
    let folder: SyncFolder
    @State private var hover = false

    var body: some View {
        HStack(spacing: 10) {
            RowIcon(symbol: folder.stateSymbol)
            VStack(alignment: .leading, spacing: 3) {
                Text(folder.label).lineLimit(1)
                if folder.state == "syncing", folder.needBytes > 0 {
                    ProgressView(value: min(1, Double(folder.doneBytes) / Double(folder.needBytes)))
                        .controlSize(.small)
                }
                Text(status).font(.caption).foregroundStyle(folder.state == "error" ? .red : .secondary)
                    .lineLimit(2)
            }
            Spacer(minLength: 6)
            Menu {
                Button("Show in Finder") { NSWorkspace.shared.open(URL(fileURLWithPath: folder.path)) }
                Divider()
                Button("Stop Syncing…") { store.stopSync(folder) }
            } label: { Image(systemName: "ellipsis.circle") }
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)
                .fixedSize()
                .opacity(hover ? 1 : 0.6)
        }
        .rowPadding()
        .background(RoundedRectangle(cornerRadius: 6).fill(hover ? Color.primary.opacity(0.06) : .clear))
        .contentShape(Rectangle())
        .onHover { hover = $0 }
        .onTapGesture(count: 2) { NSWorkspace.shared.open(URL(fileURLWithPath: folder.path)) }
        .help(folder.path)
    }

    private var status: String {
        let who = folder.peerNames
        switch folder.state {
        case "error":
            return "Problem: " + (folder.error ?? "unknown error")
        case "retrying":
            return "Connection to \(who) lost, retrying…"
        case "unpaired":
            return "Connect to \(who) first"
        case "syncing":
            let pct = folder.needBytes > 0 ? " · \(Int(Double(folder.doneBytes) / Double(folder.needBytes) * 100))%" : ""
            return "Syncing \(filesText(folder.needFiles)) with \(who)\(pct)"
        case "pending":
            return "Waiting for \(who) to accept the invite"
        case "scanning":
            return "Checking for changes…"
        default:
            if !folder.anyPeerOnline { return "Waiting for \(who) to come online" }
            var s = "In sync with \(who) · \(filesText(folder.files)), \(humanSize(folder.bytes))"
            if folder.skipped > 0 { s += " · \(folder.skipped) skipped" }
            return s
        }
    }
}

// MARK: - transfer

private struct TransfersSection: View {
    @EnvironmentObject var store: Store

    var body: some View {
        Section("Transfers") {
            ForEach(store.jobs) { j in
                TransferRow(symbol: j.isFolder ? "folder" : "arrow.up.circle", name: j.name,
                            fraction: j.status == "done" || j.status == "failed" ? nil : j.fraction,
                            status: jobStatus(j), failed: j.status == "failed")
            }
            ForEach(store.incoming) { i in
                let stalled = Date().timeIntervalSince(i.updated) > 15
                TransferRow(symbol: "arrow.down.circle", name: i.name, fraction: i.fraction,
                            status: stalled ? "Stalled, waiting for \(i.from)…"
                                : "From \(i.from) · \(Int(i.fraction * 100))% of \(humanSize(i.size))",
                            failed: false)
            }
        }
    }

    /// What went wrong, in the user's words; the technical detail only when there is no better one.
    private func failureText(_ j: Job) -> String {
        switch j.errorKind {
        case "offline": return "connection to \(j.peer) lost. Send again to resume where it left off."
        case "firewall": return "\(j.peer) is visible but can’t be reached. Usually a firewall: click “Allow” in LaSync on that computer."
        case "not_paired": return "not connected to \(j.peer). Connect first."
        case "cert_changed": return "\(j.peer)’s certificate changed. Reconnect only if you’re sure it’s safe."
        default: return j.error ?? "unknown error"
        }
    }

    private func jobStatus(_ j: Job) -> String {
        switch j.status {
        case "done":
            return j.isFolder ? "Sent to \(j.peer) · \(filesText(j.files ?? 0)), \(humanSize(j.size))"
                : "Sent to \(j.peer) · \(humanSize(j.size))"
        case "failed": return "Failed: " + failureText(j)
        case "hashing", "queued": return "Preparing…"
        case "waiting": return "Waiting for a route to \(j.peer)…"
        case "verifying": return "Verifying…"
        default:
            let files = j.isFolder ? " · \(j.filesDone ?? 0)/\(j.files ?? 0) files" : ""
            return "To \(j.peer) · \(Int(j.fraction * 100))%\(files) · \(Int(j.speedMbs)) MB/s \(viaLabel(j.via))"
        }
    }
}

private struct TransferRow: View {
    let symbol: String
    let name: String
    let fraction: Double?
    let status: String
    let failed: Bool

    var body: some View {
        HStack(spacing: 10) {
            RowIcon(symbol: failed ? "xmark.circle" : symbol)
            VStack(alignment: .leading, spacing: 3) {
                Text(name).lineLimit(1).truncationMode(.middle)
                if let fraction { ProgressView(value: fraction).controlSize(.small) }
                Text(status).font(.caption.monospacedDigit())
                    .foregroundStyle(failed ? .red : .secondary)
                    .lineLimit(2)
            }
        }
        .rowPadding()
    }
}

// MARK: - received

private struct ReceivedSection: View {
    @EnvironmentObject var store: Store

    var body: some View {
        Section("Received") {
            if store.received.isEmpty {
                Text("No files yet.").font(.caption).foregroundStyle(.secondary).rowPadding()
            }
            ForEach(store.received) { r in ReceivedRow(item: r) }
        }
    }
}

private struct ReceivedRow: View {
    @EnvironmentObject var store: Store
    let item: Received
    @State private var hover = false

    var body: some View {
        Button { store.reveal(item.path) } label: {
            HStack(spacing: 10) {
                Image(nsImage: NSWorkspace.shared.icon(forFile: item.path))
                    .resizable().frame(width: 26, height: 26)
                VStack(alignment: .leading, spacing: 1) {
                    Text(item.name).lineLimit(1).truncationMode(.middle)
                    Text("\(item.from) · \(item.folder == true ? "\(filesText(item.files ?? 0)), " : "")\(humanSize(item.size)) · \(item.at.formatted(date: .omitted, time: .shortened))")
                        .font(.caption).foregroundStyle(.secondary)
                }
                Spacer(minLength: 0)
            }
            .rowPadding()
            .background(RoundedRectangle(cornerRadius: 6).fill(hover ? Color.primary.opacity(0.06) : .clear))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
        .help("Show in Finder")
    }
}

// MARK: - small components

private struct Section<Content: View, Accessory: View>: View {
    let title: String
    let accessory: Accessory
    let content: Content

    init(_ title: String, @ViewBuilder accessory: () -> Accessory, @ViewBuilder content: () -> Content) {
        self.title = title
        self.accessory = accessory()
        self.content = content()
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack {
                Text(title).font(.subheadline.weight(.semibold)).foregroundStyle(.secondary)
                Spacer()
                accessory
            }
            .padding(.horizontal, 8)
            .padding(.bottom, 2)
            .frame(minHeight: 20)
            content
        }
    }
}

extension Section where Accessory == EmptyView {
    init(_ title: String, @ViewBuilder content: () -> Content) {
        self.init(title, accessory: { EmptyView() }, content: content)
    }
}

/// Round grey icon like in the Wi-Fi/Bluetooth panels.
private struct RowIcon: View {
    let symbol: String
    var filled = false

    var body: some View {
        Image(systemName: symbol)
            .font(.system(size: 13))
            .foregroundStyle(.primary)
            .frame(width: 26, height: 26)
            .background(Circle().fill(Color.primary.opacity(0.09)))
    }
}

private struct MenuRow: View {
    let title: String
    var checked: Bool? = nil
    let action: () -> Void
    @State private var hover = false

    var body: some View {
        Button(action: action) {
            HStack {
                Text(title)
                Spacer()
                if checked == true { Image(systemName: "checkmark").font(.caption.weight(.semibold)) }
            }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 8).padding(.vertical, 4)
                .background(RoundedRectangle(cornerRadius: 5).fill(hover ? Color.primary.opacity(0.08) : .clear))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
    }
}

private struct Notice: View {
    let symbol: String
    let tint: Color
    let text: String

    var body: some View {
        Label {
            Text(text).font(.caption).fixedSize(horizontal: false, vertical: true)
        } icon: {
            Image(systemName: symbol).foregroundStyle(tint)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 14)
        .padding(.bottom, 8)
    }
}

private extension View {
    func rowPadding() -> some View {
        padding(.horizontal, 8).padding(.vertical, 5)
    }
}
