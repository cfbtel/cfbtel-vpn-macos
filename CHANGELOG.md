# Changelog

## 1.0.0

First release of CFBTEL VPN for Mac.

* **Sign in to CFBTEL**: the app makes its own key, opens the staff VPN page in the browser, you sign in
  (Microsoft 365 or email and password) and pick your office; the office is added and connected. The private
  key never leaves the Mac.
* **Home** in CFBTEL's dark navy look: status and connected time, the office card with one big
  Connect / Disconnect button, live traffic graph, speeds and last handshake, *More details*, and
  "Your offices" (one connected at a time, remove from the ⋯ menu).
* **Speed test** (Cloudflare) and **Diagnostics** with *Send to CFBTEL support*.
* Offices that were on reconnect after a restart or an update. The office's DNS is used while
  connected and the Mac's own DNS settings come back when you disconnect.
* Universal installer for Apple silicon and Intel Macs, macOS 11 or later. Checks for updates once a day.
