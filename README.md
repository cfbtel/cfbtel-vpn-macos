# CFBTEL VPN for Mac

CFBTEL's VPN app for macOS (Apple silicon and Intel, macOS 11 or later). It connects a Mac to the offices a
company's administrator gives it access to, over WireGuard® ([wireguard-go](https://git.zx2c4.com/wireguard-go),
the official user-space implementation). "WireGuard" is a registered trademark of Jason A. Donenfeld; this is an
independent app by CFBTEL and is not endorsed by the WireGuard project. The Windows app is
[cfbtel-vpn-windows](https://github.com/cfbtel/cfbtel-vpn-windows); both use the same sign-in.

## Install

Download `CFBTEL-VPN-<version>.pkg` from the [latest release](https://github.com/cfbtel/cfbtel-vpn-macos/releases/latest)
(or from the CFBTEL VPN page) and open it. The app opens when the installer finishes: click **Sign in to CFBTEL**.

Until the builds are signed and notarized by Apple, macOS asks once: open **System Settings → Privacy & Security**
and click **Open Anyway** next to the CFBTEL VPN message, then open the installer again.

Remove it with `sudo "/Applications/CFBTEL VPN.app/Contents/Resources/uninstall.sh"` (add `--keep-offices` to keep
the offices for a reinstall).

## How it works

* **Background service** `cfbtelvpnd` (`/Library/PrivilegedHelperTools/com.cfbtel.vpn.daemon`, started by launchd
  as root from `/Library/LaunchDaemons/com.cfbtel.vpn.daemon.plist`). It runs wireguard-go on a `utun` interface,
  sets the addresses and routes (a full tunnel uses `0.0.0.0/1` + `128.0.0.0/1` and keeps a host route to the office
  through the Mac's real gateway, following Wi-Fi changes), and sets the office DNS on every network service while
  connected. The Mac's own DNS settings are saved first and put back on disconnect, also after a crash or a power
  cut (`dns-backup.json`). Offices that were on reconnect when the service starts.
* **Storage**: `/Library/Application Support/CFBTEL VPN/tunnels/*.conf` (root only, mode 0600) with the office name
  next to it. The private key is made on the Mac and never leaves it.
* **App** (`app/`, [Wails](https://wails.io) with a plain HTML/CSS/JS window): talks to the service over
  `/var/run/com.cfbtel.vpn.sock`. Anyone signed in to the Mac can connect, disconnect and sign in; removing an office
  needs an administrator. Window: Home (status, timer, office card, big Connect / Disconnect button, traffic graph,
  *More details*, "Your offices"), **Speed test** (Cloudflare) and **Diagnostics** (internet, DNS, the service, each
  office, and *Send to CFBTEL support*).
* **Sign in to CFBTEL**: the service makes a key pair, the app listens on `127.0.0.1:<port>/callback` and opens the
  staff VPN page (`/vpn/app?state&port&pub&name`) in the browser. After the person signs in and picks the office, the
  service exchanges the one-time code (`POST /vpn/app/token`), saves the office and connects. The staff VPN page
  address is built in at release time (`CFBTEL_PORTAL_URL`); an administrator can set another one with
  `sudo defaults write /Library/Preferences/com.cfbtel.vpn PortalURL https://...`.
* **Updates**: once a day the app reads the latest release of this repository. When it's newer, the app shows
  **Update**; it downloads `CFBTEL-VPN-<version>.pkg`, checks it against the `.sha256`, and opens the installer. The
  installer restarts the service (offices that were on reconnect) and reopens the app.
* Brand: navy `#0E2238`, cyan `#33C5F3`, CFBTEL logo (`docs/brand/`, `app/build/appicon.png`).

## Building

On a Mac with Go and the Xcode command line tools: `./scripts/build.sh` → `dist/CFBTEL-VPN-<version>.pkg`.
Set `CFBTEL_PORTAL_URL` to build in the staff VPN page. `go test ./internal/...` runs the unit tests anywhere.

`.github/workflows/check.yml` builds the installer on a GitHub Mac on every change, installs it, and runs
`tools/vpntest`: a test office (a WireGuard peer on 127.0.0.1 with a web page and a DNS relay inside the tunnel)
is added and connected, the page is loaded and names are resolved through the tunnel, then it disconnects and checks
the Mac's DNS is back as it was. It keeps screenshots of the app.

## Releasing

1. Add the release notes under `## <version>` in `CHANGELOG.md` and raise `Number` in `internal/version/version.go`.
2. Push to `main`. **Build and release** builds, installs and tests the installer, then publishes release `v<version>`.

Repository secrets (Settings → Secrets and variables → Actions): `CFBTEL_PORTAL_URL` (required). For Apple signing
and notarization: `APPLE_DEVELOPER_ID_APP_P12`, `APPLE_DEVELOPER_ID_INSTALLER_P12`, `APPLE_P12_PASSWORD`,
`APPLE_NOTARY_KEY` (App Store Connect API key, base64), `APPLE_NOTARY_KEY_ID`, `APPLE_NOTARY_ISSUER`. Without them
the app is ad-hoc signed and the installer unsigned.

## License

MIT (see `LICENSE`); the open-source parts and their licenses are listed in the app under **About** and in the
installer.
