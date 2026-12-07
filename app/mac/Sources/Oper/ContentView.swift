import AppKit
import SwiftUI

// Tampilan bergaya panel menu bar macOS (seperti Wi-Fi / Bluetooth di Control Center):
// judul bagian kecil abu-abu, baris polos dengan highlight saat hover, tombol standar.

struct ContentView: View {
    @EnvironmentObject var store: Store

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

            Divider().padding(.horizontal, 14)

            ScrollView {
                VStack(alignment: .leading, spacing: 10) {
                    if !store.invites.isEmpty { InvitesSection() }
                    PeersSection()
                    FoldersSection()
                    if !store.jobs.isEmpty || !store.incoming.isEmpty { TransfersSection() }
                    ReceivedSection()
                }
                .padding(.horizontal, 6)
                .padding(.vertical, 8)
            }
            .frame(maxHeight: 560)
            .fixedSize(horizontal: false, vertical: true)

            Divider().padding(.horizontal, 14)
            VStack(spacing: 0) {
                MenuRow(title: "Buka saat Login", checked: store.launchAtLogin) {
                    store.setLaunchAtLogin(!store.launchAtLogin)
                }
                MenuRow(title: "Buka Folder Diterima") { store.openReceivedFolder() }
                MenuRow(title: "Keluar Oper") { NSApp.terminate(nil) }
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
            Text("Oper").font(.headline)
            Text(subtitle).font(.subheadline).foregroundStyle(.secondary).lineLimit(1)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var subtitle: String {
        guard let s = store.state else { return "Menyiapkan…" }
        let links = store.links.map { l in
            l.wired ? "Kabel" + (l.speedText.isEmpty ? "" : " \(l.speedText)") : "Wi-Fi"
        }
        return ([s.me.name] + links).joined(separator: " · ")
    }
}

// MARK: - undangan

private struct InvitesSection: View {
    @EnvironmentObject var store: Store

    var body: some View {
        Section("Undangan Sync") {
            ForEach(store.invites) { inv in
                HStack(spacing: 10) {
                    RowIcon(symbol: "folder.badge.plus")
                    VStack(alignment: .leading, spacing: 1) {
                        Text(inv.label).lineLimit(1)
                        Text("dari \(inv.fromName)").font(.caption).foregroundStyle(.secondary)
                    }
                    Spacer(minLength: 6)
                    Button("Tolak") { store.decline(inv) }
                        .controlSize(.small)
                    Menu("Terima") {
                        Button("Simpan di ~/Oper/\(inv.label)") { store.accept(inv, chooseLocation: false) }
                        Button("Pilih Lokasi…") { store.accept(inv, chooseLocation: true) }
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

// MARK: - perangkat

private struct PeersSection: View {
    @EnvironmentObject var store: Store

    var body: some View {
        Section("Perangkat") {
            if store.onlinePeers.isEmpty {
                HStack(spacing: 10) {
                    ProgressView().controlSize(.small).frame(width: 26)
                    VStack(alignment: .leading, spacing: 1) {
                        Text("Mencari perangkat…")
                        Text("Buka Oper di komputer lain lewat kabel LAN atau Wi-Fi yang sama.")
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
                    Text(targeted ? "Lepaskan untuk mengirim" : route)
                        .font(.caption).foregroundStyle(.secondary)
                }
                Spacer(minLength: 6)
                Button("Kirim…") { store.pickAndSend(to: peer) }
                    .help("Pilih file atau folder untuk dikirim ke \(peer.name)")
                    .controlSize(.small)
                Menu {
                    Button("Tes Kecepatan") { store.speedTest(peer) }
                        .disabled(store.speedReport(for: peer)?.running == true)
                } label: { Image(systemName: "ellipsis.circle") }
                    .menuStyle(.borderlessButton)
                    .menuIndicator(.hidden)
                    .fixedSize()
                    .opacity(hover ? 1 : 0.6)
            }
            if let r = store.speedReport(for: peer) {
                SpeedView(report: r).padding(.leading, 36)
            }
        }
        .rowPadding()
        .background(RoundedRectangle(cornerRadius: 6).fill(
            targeted ? Color.accentColor.opacity(0.25) : hover ? Color.primary.opacity(0.06) : .clear))
        .onHover { hover = $0 }
        .dropDestination(for: URL.self) { urls, _ in
            store.send(to: peer, urls: urls)
            return true
        } isTargeted: { targeted = $0 }
    }

    private var route: String {
        switch (peer.hasCable, peer.hasLAN) {
        case (true, true): return "Kabel dan Wi-Fi"
        case (true, false): return "Kabel"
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
                    Text(report.phase ?? "Mengukur…")
                } else if let e = report.error {
                    Text(e)
                } else {
                    Text("Tes kecepatan selesai")
                    Spacer()
                    Button("Ulangi") { store.speedTest(peerFromReport) }.buttonStyle(.link)
                    Button("Tutup") { store.hideSpeed(report) }.buttonStyle(.link)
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
        Section("Folder Sync", accessory: { addButton }) {
            if store.folders.isEmpty {
                Text("Folder yang disinkronkan selalu sama isinya di kedua komputer.")
                    .font(.caption).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .rowPadding()
            }
            ForEach(store.folders) { f in FolderRow(folder: f) }
        }
    }

    @ViewBuilder private var addButton: some View {
        let peers = store.onlinePeers
        if peers.count == 1 {
            Button { store.addFolder(with: peers[0]) } label: { Image(systemName: "plus") }
                .help("Sync folder dengan \(peers[0].name)")
                .buttonStyle(.borderless)
        } else {
            Menu {
                ForEach(peers) { p in Button("Dengan \(p.name)…") { store.addFolder(with: p) } }
            } label: { Image(systemName: "plus") }
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)
                .fixedSize()
                .disabled(peers.isEmpty)
                .help(peers.isEmpty ? "Belum ada perangkat yang terhubung" : "Sync folder baru")
        }
    }
}

private struct FolderRow: View {
    @EnvironmentObject var store: Store
    let folder: SyncFolder
    @State private var hover = false

    var body: some View {
        HStack(spacing: 10) {
            RowIcon(symbol: folder.state == "error" ? "exclamationmark.triangle" : folder.state == "pending" ? "clock" : "folder")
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
                Button("Buka di Finder") { NSWorkspace.shared.open(URL(fileURLWithPath: folder.path)) }
                Divider()
                Button("Berhenti Sync…") { store.stopSync(folder) }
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
            return folder.error ?? "Error"
        case "syncing":
            let pct = folder.needBytes > 0 ? " · \(Int(Double(folder.doneBytes) / Double(folder.needBytes) * 100))%" : ""
            return "Menyinkronkan \(folder.needFiles) file dengan \(who)\(pct)"
        case "pending":
            return (folder.error ?? "menunggu undangan diterima").prefix(1).uppercased() + (folder.error ?? "menunggu undangan diterima").dropFirst()
        case "scanning":
            return "Memeriksa perubahan…"
        default:
            if !folder.anyPeerOnline { return "Menunggu \(who) online" }
            var s = "Sama dengan \(who) · \(folder.files) file, \(humanSize(folder.bytes))"
            if folder.skipped > 0 { s += " · \(folder.skipped) dilewati" }
            return s
        }
    }
}

// MARK: - transfer

private struct TransfersSection: View {
    @EnvironmentObject var store: Store

    var body: some View {
        Section("Transfer") {
            ForEach(store.jobs) { j in
                TransferRow(symbol: j.isFolder ? "folder" : "arrow.up.circle", name: j.name,
                            fraction: j.status == "done" || j.status == "failed" ? nil : j.fraction,
                            status: jobStatus(j), failed: j.status == "failed")
            }
            ForEach(store.incoming) { i in
                let stalled = Date().timeIntervalSince(i.updated) > 15
                TransferRow(symbol: "arrow.down.circle", name: i.name, fraction: i.fraction,
                            status: stalled ? "Terhenti, menunggu \(i.from)…"
                                : "Dari \(i.from) · \(Int(i.fraction * 100))% dari \(humanSize(i.size))",
                            failed: false)
            }
        }
    }

    private func jobStatus(_ j: Job) -> String {
        switch j.status {
        case "done":
            return j.isFolder ? "Terkirim ke \(j.peer) · \(j.files ?? 0) file, \(humanSize(j.size))"
                : "Terkirim ke \(j.peer) · \(humanSize(j.size))"
        case "failed": return "Gagal: \(j.error ?? "")"
        case "hashing", "queued": return "Menyiapkan…"
        case "waiting": return "Menunggu jalur ke \(j.peer)…"
        case "verifying": return "Memeriksa…"
        default:
            let files = j.isFolder ? " · \(j.filesDone ?? 0)/\(j.files ?? 0) file" : ""
            return "Ke \(j.peer) · \(Int(j.fraction * 100))%\(files) · \(Int(j.speedMbs)) MB/s \(viaLabel(j.via))"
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

// MARK: - diterima

private struct ReceivedSection: View {
    @EnvironmentObject var store: Store

    var body: some View {
        Section("Diterima") {
            if store.received.isEmpty {
                Text("Belum ada file.").font(.caption).foregroundStyle(.secondary).rowPadding()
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
                    Text("\(item.from) · \(item.folder == true ? "\(item.files ?? 0) file, " : "")\(humanSize(item.size)) · \(item.at.formatted(date: .omitted, time: .shortened))")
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
        .help("Tampilkan di Finder")
    }
}

// MARK: - komponen kecil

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

/// Ikon bulat abu-abu seperti di panel Wi-Fi/Bluetooth.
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
