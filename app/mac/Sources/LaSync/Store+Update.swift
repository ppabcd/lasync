import AppKit
import UserNotifications

/// In-app updates: the core checks GitHub once a day and installs a verified release on request;
/// the app shows it, and restarts itself once the new version is in place.
extension Store {
    var update: UpdateStatus? { state?.update }

    func checkForUpdates() {
        Task {
            do {
                let st = try await API.checkForUpdate()
                if let s = try? await API.state() { state = s }
                if let err = st.error {
                    show("Couldn’t check for updates: \(err)")
                } else if !st.available {
                    show("LaSync \(st.current) is up to date.")
                }
            } catch {
                show("Couldn’t check for updates: \(error.localizedDescription)")
            }
        }
    }

    func installUpdate() {
        act(nil) { _ = try await API.installUpdate() }
    }

    func openReleaseNotes() {
        if let u = update?.url, let url = URL(string: u) { NSWorkspace.shared.open(url) }
    }

    /// Called on every state change: notify once per new version, restart once installed.
    func followUpdate(_ st: UpdateStatus?) {
        guard let st else { return }
        if st.installed {
            // Only the old app restarts; a relaunched one that already is the new version does not.
            let mine = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String
            if mine != st.latest { relaunch() }
        } else if st.available, let v = st.latest, notifiedUpdate != v {
            notifiedUpdate = v
            let c = UNMutableNotificationContent()
            c.title = "LaSync \(v) is available"
            c.body = "Open LaSync to update."
            UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: "update-\(v)", content: c, trigger: nil))
        }
    }

    /// Quits, and opens the (replaced) app again once this process has exited.
    private func relaunch() {
        guard !relaunching else { return }
        relaunching = true
        let pid = ProcessInfo.processInfo.processIdentifier
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/bin/sh")
        p.arguments = ["-c", "while kill -0 \(pid) 2>/dev/null; do sleep 0.2; done; sleep 0.5; open \"$0\"", Bundle.main.bundlePath]
        try? p.run()
        NSApp.terminate(nil)
    }
}
