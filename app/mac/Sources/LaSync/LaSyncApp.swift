import SwiftUI

@main
struct LaSyncApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    @StateObject private var store = Store()

    var body: some Scene {
        MenuBarExtra {
            ContentView()
                .environmentObject(store)
                .onAppear { delegate.store = store }
        } label: {
            Image(nsImage: store.busy ? MenuBarIcon.busy : MenuBarIcon.idle)
        }
        .menuBarExtraStyle(.window)
    }
}

final class AppDelegate: NSObject, NSApplicationDelegate {
    weak var store: Store?

    // `LaSync --snapshot out.png`: renders the UI to a PNG (to check the look without the menu bar).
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
        MainActor.assumeIsolated { (store ?? Store.main)?.daemon.stop() }
    }
}

@MainActor
enum Snapshot {
    static func write<V: View>(_ view: V, to url: URL) {
        let host = NSHostingView(rootView: view)
        host.frame.size = host.fittingSize
        let win = NSWindow(contentRect: host.frame, styleMask: [.borderless], backing: .buffered, defer: false)
        win.contentView = host
        win.appearance = NSAppearance(named: ProcessInfo.processInfo.environment["LASYNC_DARK"] != nil ? .darkAqua : .aqua)
        host.layoutSubtreeIfNeeded()
        host.display()
        guard let rep = host.bitmapImageRepForCachingDisplay(in: host.bounds) else { return }
        host.cacheDisplay(in: host.bounds, to: rep)
        try? rep.representation(using: .png, properties: [:])?.write(to: url)
    }
}
