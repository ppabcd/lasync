import SwiftUI

/// "LaSync X.Y.Z is available" with Update and What's New, or the download progress.
struct UpdateBanner: View {
    @EnvironmentObject var store: Store
    let update: UpdateStatus

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Label {
                Text(title).font(.caption).fixedSize(horizontal: false, vertical: true)
            } icon: {
                Image(systemName: "arrow.down.circle.fill").foregroundStyle(.blue)
            }
            if update.installing {
                ProgressView(value: update.progress).controlSize(.small)
            } else {
                HStack(spacing: 8) {
                    Button("Update") { store.installUpdate() }
                        .buttonStyle(.borderedProminent).controlSize(.small)
                    Button("What’s New") { store.openReleaseNotes() }
                        .controlSize(.small)
                }
            }
            if let err = update.error, !update.installing {
                Text(err).font(.caption2).foregroundStyle(.red).fixedSize(horizontal: false, vertical: true)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 14)
        .padding(.bottom, 8)
    }

    private var title: String {
        let v = update.latest ?? "A new version"
        if update.installing {
            return update.progress < 1 ? "Downloading LaSync \(v)…" : "Installing LaSync \(v)…"
        }
        return "LaSync \(v) is available (you have \(update.current))."
    }
}
