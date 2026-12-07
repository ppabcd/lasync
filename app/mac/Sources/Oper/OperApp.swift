import SwiftUI

@main
struct OperApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    @StateObject private var store = Store()

    var body: some Scene {
        MenuBarExtra {
            ContentView()
                .environmentObject(store)
                .onAppear { delegate.store = store }
        } label: {
            Image(systemName: store.busy ? "arrow.up.arrow.down.circle.fill" : "arrow.left.arrow.right.circle")
        }
        .menuBarExtraStyle(.window)
    }
}

final class AppDelegate: NSObject, NSApplicationDelegate {
    weak var store: Store?

    // `Oper --snapshot out.png`: render UI ke PNG (untuk cek tampilan tanpa klik menu bar).
    func applicationDidFinishLaunching(_ notification: Notification) {
        let args = CommandLine.arguments
        guard let i = args.firstIndex(of: "--snapshot"), i + 1 < args.count else { return }
        let out = URL(fileURLWithPath: args[i + 1])
        MainActor.assumeIsolated {
            let store = Store()
            self.store = store
            Task { @MainActor in
                try? await Task.sleep(for: .seconds(4))
                Snapshot.write(ContentView().environmentObject(store), to: out)
                NSApp.terminate(nil)
            }
        }
    }

    func applicationWillTerminate(_ notification: Notification) {
        MainActor.assumeIsolated { store?.daemon.stop() }
    }
}

@MainActor
enum Snapshot {
    static func write<V: View>(_ view: V, to url: URL) {
        let host = NSHostingView(rootView: view)
        host.frame.size = host.fittingSize
        let win = NSWindow(contentRect: host.frame, styleMask: [.borderless], backing: .buffered, defer: false)
        win.contentView = host
        win.appearance = NSAppearance(named: ProcessInfo.processInfo.environment["OPER_DARK"] != nil ? .darkAqua : .aqua)
        host.layoutSubtreeIfNeeded()
        host.display()
        guard let rep = host.bitmapImageRepForCachingDisplay(in: host.bounds) else { return }
        host.cacheDisplay(in: host.bounds, to: rep)
        try? rep.representation(using: .png, properties: [:])?.write(to: url)
    }
}
