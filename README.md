# LaSync (lansync)

Send and sync files between computers (Mac, Windows, Linux) over a LAN cable and/or WiFi,
without setting up the network. The fastest path is picked automatically and switched when it drops.

- **core/**: Go: discovery (UDP 47100), transfer & sync (HTTPS 47101), local API (127.0.0.1:47102)
- **cmd/lansync/**: CLI + daemon (`lansync help`), also for headless servers
- **app/mac/**: SwiftUI menu bar app → `app/mac/build.sh` → `bin/LaSync.app`
- **app/windows/**: WPF (Fluent) → `powershell -ExecutionPolicy Bypass -File app\windows\build.ps1 [-Install]`
- **deploy/linux/**: systemd unit + installer; `./build-cli.sh` builds binaries for every OS in `bin/cli/`

## Download

Installers for Mac (.dmg), Windows (setup.exe) and Linux (CLI tarballs) are on the
[Releases](../../releases) page.

Features: manual file and folder sending, two-way folder sync (invites + a key per folder, conflicts
keep both copies, deletes go to `.lasync/trash`), per-path speed test, cable link diagnostics
(EEE / Realtek power saving on Windows), Windows Firewall permission.

## Security

All device-to-device traffic is TLS 1.3 with a certificate on both sides. Devices must be
**connected** once before anything is sent: both show the same 6-digit code, derived from both
certificates and a random value from each side (the initiator commits to its value before it sees
the other's), and the user confirms it on both. Someone in the middle would have to use their own
certificate, so the codes would differ, and connect attempts are rate-limited so they cannot be
retried unseen. After that the certificate is pinned; if it ever changes,
sending stops and the app warns. Trust is either "always" (`trusted.json` in the config folder) or
"this session" (forgotten after the device is gone for 30 s or LaSync restarts). The device key lives
in `identity-key.pem` in the config folder (mode 0600).

On a server: `lansync connect <device>` (or `--code 123456` without a terminal).

## Development

Tests: `go test -race ./core`. Code standard and checks: `.claude/skills/` (`strict-code-rules`,
`strict-check-go`, `commit-messages`, `versioning`).

CI (`.github/workflows/ci.yml`) runs on every pull request and push to `main`: Go tests on Linux,
macOS and Windows, gofmt, strict-check, CLI cross-builds, both apps, and the commit messages of a
pull request. Pushing a `vX.Y.Z` tag runs `.github/workflows/release.yml`, which builds every
installer and publishes the release.

## License

LaSync is dual-licensed:

- **[AGPL-3.0](LICENSE)**: free to use, change and share, as long as any distributed or
  network-served version comes with its source code under the same license.
- **Commercial license**: for use without the AGPL's obligations (closed-source products,
  bundling, private modifications offered to customers). See
  [COMMERCIAL-LICENSE.md](COMMERCIAL-LICENSE.md) or write to contact@rezajuliandri.my.id.

Contributions are accepted under the terms in [CONTRIBUTING.md](CONTRIBUTING.md).

