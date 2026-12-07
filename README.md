# Oper (lansync)

Kirim dan sinkronkan file antar komputer (Mac, Windows, Linux) lewat kabel LAN dan/atau WiFi,
tanpa mengatur jaringan. Jalur tercepat dipilih otomatis, pindah sendiri kalau putus.

- **core/**: Go: discovery (UDP 47100), transfer & sync (HTTP 47101), API lokal (127.0.0.1:47102)
- **cmd/lansync/**: CLI + daemon (`lansync help`), juga untuk server tanpa layar
- **app/mac/**: SwiftUI menu bar app → `app/mac/build.sh` → `bin/Oper.app`
- **app/windows/**: WPF (Fluent) → `powershell -ExecutionPolicy Bypass -File app\windows\build.ps1 [-Install]`
- **deploy/linux/**: systemd unit + installer; `./build-cli.sh` membuat binary semua OS di `bin/cli/`

Fitur: kirim file manual, folder sync dua arah (undangan + kunci per folder, konflik disimpan
dua-duanya, hapus → `.oper/trash`), speed test per jalur, diagnosa link kabel
(EEE / hemat daya Realtek di Windows), izin Windows Firewall.

Tes: `go test ./core` (pakai `-race` juga bisa).

Batasan: lalu lintas belum dienkripsi (HTTP biasa di LAN); kirim manual belum mendukung folder.
