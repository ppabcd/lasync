<p align="center">
  <img src="assets/icon-1024.png" alt="LaSync" width="128" height="128">
</p>

<h1 align="center">LaSync</h1>

<p align="center">
  Send files and sync folders between Mac, Windows and Linux over a LAN cable or Wi-Fi.<br>
  No account, no cloud, no network setup.
</p>

<p align="center">
  <a href="https://github.com/ppabcd/lasync/actions/workflows/ci.yml"><img src="https://github.com/ppabcd/lasync/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://github.com/ppabcd/lasync/actions/workflows/release.yml"><img src="https://github.com/ppabcd/lasync/actions/workflows/release.yml/badge.svg" alt="Release"></a>
  <a href="https://github.com/ppabcd/lasync/releases/latest"><img src="https://img.shields.io/github/v/release/ppabcd/lasync?label=version" alt="Latest release"></a>
  <a href="https://github.com/ppabcd/lasync/releases"><img src="https://img.shields.io/github/downloads/ppabcd/lasync/total" alt="Downloads"></a>
  <img src="https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux-lightgrey" alt="Platforms">
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/ppabcd/lasync" alt="Go version"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0%20%2B%20commercial-blue" alt="License"></a>
</p>

---

Plug a cable between two computers (or just put them on the same Wi-Fi), open LaSync on both,
and they find each other. Drag a file onto the other device to send it, or pick a folder to keep
in sync both ways. A direct cable is used first and Wi-Fi is the fallback: pull the cable in the
middle of a transfer and it carries on over Wi-Fi within seconds, then moves back when the cable
returns.

## Features

- **Zero setup**: devices discover each other on the local network; nothing to configure, no
  IP addresses, no shared folders, no account.
- **Fastest path, automatically**: a direct LAN cable first (gigabit, about 110 MB/s), Wi-Fi as
  the fallback, switched on the fly when a path drops.
- **Send files and folders**: drag and drop; large files are sent in resumable chunks.
- **Two-way folder sync**: edits flow both ways; when both sides change the same file, both
  copies are kept; deleted files go to a `.lasync/trash` folder instead of disappearing.
- **Secure by default**: devices pair once with a 6-digit code shown on both screens; all
  traffic is mutual TLS 1.3 pinned to each device's key (see [Security](#security)).
- **Speed test and cable diagnostics**: measure every path, and turn off the adapter power
  saving that limits many direct cable links to 100 Mbps.
- **Native apps**: a menu bar app on macOS, a Fluent app on Windows, and a headless CLI for
  Linux servers.

## Install

Download the latest version from the [Releases](https://github.com/ppabcd/lasync/releases/latest) page.

| Platform | File | Notes |
|---|---|---|
| macOS 14+ (Apple Silicon and Intel) | `LaSync-X.Y.Z-mac.dmg` | Drag LaSync to Applications. Not notarized yet: on first open, go to **System Settings → Privacy & Security → Open Anyway**. |
| Windows 10/11 (x64) | `LaSync-X.Y.Z-windows-setup.exe` | No administrator rights needed. Tick **Allow LaSync through Windows Firewall** so other computers can find this PC. If SmartScreen warns: **More info → Run anyway**. |
| Linux (amd64, arm64, arm) | `lansync-X.Y.Z-linux-<arch>.tar.gz` | Headless CLI and systemd service, see below. |

Keep every device on the same version of LaSync: older builds may not be able to pair with newer ones.

### Linux server

```sh
tar xzf lansync-X.Y.Z-linux-amd64.tar.gz && cd linux-amd64
sudo ./install.sh <user>          # installs /usr/local/bin/lansync and the lansync@<user> service
lansync status
lansync connect <device>          # compare the 6-digit code with the other screen
```

If a firewall is active, open `47100/udp` and `47101/tcp` for the local network.

### Updates

LaSync checks for a new release once a day. When there is one, the app shows **Update**: one
click downloads it, verifies it and restarts LaSync on the new version. You can also use **Check
for updates** in the app, or `lansync update` on a server (`sudo lansync update`, then restart the
service).

Every release is signed in CI with an Ed25519 key; the app has the public key built in and
installs an update only if the signature over `SHA256SUMS` and the installer's hash both match.

## Usage

1. Open LaSync on both computers and connect them with a LAN cable, or put them on the same Wi-Fi.
2. Click **Connect** on the other device. Both screens show a 6-digit code: when they match,
   accept on both sides ("always" or "this session").
3. Drag files onto the device to send them, or use **Folders → Sync folder** to keep a folder
   in sync. Received files land in `~/Downloads/lansync`.

The same from a terminal:

```sh
lansync peers                      # devices on the network
lansync send <device> report.pdf   # send files or folders
lansync sync ~/Projects <device>   # keep a folder in sync (the other side accepts)
lansync speedtest <device>         # ping, download and upload per path
lansync help                       # every command
```

## Security

All device-to-device traffic is TLS 1.3 with a certificate on both sides. Before anything is
sent, two devices must be **connected** once:

- Both screens show the same 6-digit code, derived from both certificates and a random value
  from each side. The initiator commits to its value before it sees the other's, so a machine in
  the middle cannot pick keys that make the two codes match; connect attempts are rate-limited so
  they cannot be retried unseen.
- The user confirms the code on both devices. Trust is either **always** (saved in
  `trusted.json`) or **this session** (forgotten once the device is gone for 30 seconds or LaSync
  restarts).
- From then on the certificate is pinned. If it ever changes, sending stops and the app warns.

The device key lives in `identity-key.pem` in the config folder (mode 0600). The local API for the
apps listens on `127.0.0.1` only and refuses browser requests.

| Port | Use |
|---|---|
| 47100/udp | discovery (local network broadcast) |
| 47101/tcp | transfers and sync between devices (mutual TLS) |
| 127.0.0.1:47102/tcp | local API for the Mac and Windows apps |

Found a security issue? Please email contact@rezajuliandri.my.id instead of opening a public issue.

## Building from source

Requirements: Go 1.26+; Xcode 16+ for the Mac app; the .NET 10 SDK (and Inno Setup 6 for the
installer) for the Windows app.

```sh
go test ./...                       # core tests
./scripts/build-cli.sh              # the CLI for every OS → bin/cli/
app/mac/build.sh                    # bin/LaSync.app
app/mac/make-dmg.sh                 # bin/release/LaSync-X.Y.Z-mac.dmg
```

```powershell
powershell -ExecutionPolicy Bypass -File app\windows\build.ps1            # bin\LaSync-win\
powershell -ExecutionPolicy Bypass -File app\windows\build.ps1 -Install   # + install for this user
powershell -ExecutionPolicy Bypass -File app\windows\build.ps1 -Release   # installer in bin\release\
```

### Project layout

```
app/mac/            SwiftUI menu bar app
app/windows/        WPF (Fluent) app and Inno Setup installer
cmd/lansync/        CLI and headless daemon
internal/core/      discovery, pairing, transfer, folder sync, local API
internal/netlink/   cable speed, power saving, Windows Firewall, binding to an interface
internal/identity/  the device's TLS key and certificate
internal/stall/     gives up on transfers that stop moving (a pulled cable)
internal/update/    in-app updates: find, verify and install a release
internal/appdir/    config folder
internal/fsutil/    small file helpers
deploy/linux/       systemd unit and installer for servers
scripts/            build-cli.sh, signsums (release signing)
assets/             app icon (make-icons.sh regenerates .icns and .ico)
```

### CI/CD

- **[CI](.github/workflows/ci.yml)** runs on every pull request and push to `main`: Go tests on
  Linux, macOS and Windows, gofmt, the code rules check, CLI cross-builds, both apps, and the
  commit messages of a pull request.
- **[Release](.github/workflows/release.yml)** runs when a `vX.Y.Z` tag is pushed: it checks the
  app versions match the tag, builds the Mac `.dmg`, the Windows installer and the Linux tarballs,
  signs their `SHA256SUMS` for the in-app updater (`UPDATE_SIGNING_KEY` secret, see
  [scripts/signsums](scripts/signsums/main.go)), and publishes the GitHub release with all of them
  attached. It can also be started by hand as a
  dry run that publishes nothing.

## Contributing

Issues and pull requests are welcome. Please read [CONTRIBUTING.md](CONTRIBUTING.md) first:
commits follow [Conventional Commits](https://www.conventionalcommits.org/), and contributions
are accepted under the terms needed for dual licensing.

## License

LaSync is dual-licensed:

- **[AGPL-3.0](LICENSE)**: free to use, change and share, as long as any distributed or
  network-served version comes with its source code under the same license.
- **Commercial license**: for use without the AGPL's obligations (closed-source products,
  bundling, private modifications offered to customers). See
  [COMMERCIAL-LICENSE.md](COMMERCIAL-LICENSE.md) or write to contact@rezajuliandri.my.id.

Copyright © 2026 Reza Juliandri.
