#!/bin/bash
# Removes CFBTEL VPN for Mac. Run it with:
#   sudo "/Applications/CFBTEL VPN.app/Contents/Resources/uninstall.sh"
# Add --keep-offices to keep the offices (they come back if CFBTEL VPN is installed again).
set -u
if [ "$(id -u)" != 0 ]; then
	echo "Run it with sudo: sudo \"$0\"" >&2
	exit 1
fi
LABEL=com.cfbtel.vpn.daemon
/usr/bin/pkill -x "CFBTEL VPN" 2>/dev/null || true
# Stopping the service disconnects the VPN and puts the Mac's DNS settings back.
/bin/launchctl bootout "system/$LABEL" 2>/dev/null || true
sleep 2
rm -f "/Library/LaunchDaemons/$LABEL.plist" "/Library/PrivilegedHelperTools/$LABEL" /var/run/com.cfbtel.vpn.sock
rm -rf "/Applications/CFBTEL VPN.app"
if [ "${1:-}" != "--keep-offices" ]; then
	rm -rf "/Library/Application Support/CFBTEL VPN"
fi
rm -f "/Library/Logs/CFBTEL VPN.log"
defaults delete /Library/Preferences/com.cfbtel.vpn 2>/dev/null || true
/usr/sbin/pkgutil --forget com.cfbtel.vpn >/dev/null 2>&1 || true
echo "CFBTEL VPN was removed."
