#!/bin/bash
# Builds CFBTEL VPN for Mac: one universal (Apple silicon + Intel) app and service, then
# dist/CFBTEL-VPN-<version>.pkg and its .sha256. Needs a Mac with Go and the Xcode command line tools.
#
# Optional environment:
#   CFBTEL_PORTAL_URL      the staff VPN page (https://...) that Sign in opens; built into the app and service
#   CFBTEL_SIGN_APP        "Developer ID Application: ..." identity in the keychain (default: ad-hoc signature)
#   CFBTEL_SIGN_INSTALLER  "Developer ID Installer: ..." identity in the keychain (default: unsigned .pkg)
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION=$(sed -n 's/.*Number *= *"\([0-9.]*\)".*/\1/p' internal/version/version.go)
[ -n "$VERSION" ] || { echo "couldn't read the version from internal/version/version.go" >&2; exit 1; }
MOD=github.com/cfbtel/cfbtel-vpn-macos
OUT=dist
WORK=$OUT/work
ROOT=$WORK/root
APP="$ROOT/Applications/CFBTEL VPN.app"
rm -rf "$OUT"
mkdir -p "$WORK" "$APP/Contents/MacOS" "$APP/Contents/Resources" "$ROOT/Library/PrivilegedHelperTools" "$ROOT/Library/LaunchDaemons"

LDFLAGS="-s -w"
if [ -n "${CFBTEL_PORTAL_URL:-}" ]; then
	case "$CFBTEL_PORTAL_URL" in https://*) ;; *) echo "CFBTEL_PORTAL_URL must start with https://" >&2; exit 1 ;; esac
	LDFLAGS="$LDFLAGS -X $MOD/internal/portal.URL=$CFBTEL_PORTAL_URL"
else
	echo "warning: CFBTEL_PORTAL_URL is not set: Sign in won't know the staff VPN page" >&2
fi

export MACOSX_DEPLOYMENT_TARGET=11.0
export CGO_CFLAGS="-mmacosx-version-min=11.0"
export CGO_LDFLAGS="-framework UniformTypeIdentifiers -mmacosx-version-min=11.0"
for arch in arm64 amd64; do
	echo "== building for $arch"
	CGO_ENABLED=0 GOOS=darwin GOARCH=$arch go build -trimpath -ldflags "$LDFLAGS" -o "$WORK/daemon-$arch" ./cmd/cfbtelvpnd
	CGO_ENABLED=1 GOOS=darwin GOARCH=$arch go build -trimpath -tags desktop,production -ldflags "$LDFLAGS" -o "$WORK/app-$arch" ./app
done
lipo -create -output "$ROOT/Library/PrivilegedHelperTools/com.cfbtel.vpn.daemon" "$WORK/daemon-arm64" "$WORK/daemon-amd64"
lipo -create -output "$APP/Contents/MacOS/CFBTEL VPN" "$WORK/app-arm64" "$WORK/app-amd64"

echo "== app bundle"
sed "s/@VERSION@/$VERSION/g" build/Info.plist > "$APP/Contents/Info.plist"
plutil -lint "$APP/Contents/Info.plist"
printf 'APPL????' > "$APP/Contents/PkgInfo"
ICONSET=$WORK/AppIcon.iconset
mkdir -p "$ICONSET"
for s in 16 32 128 256 512; do
	sips -z $s $s app/build/appicon.png --out "$ICONSET/icon_${s}x${s}.png" >/dev/null
	sips -z $((s * 2)) $((s * 2)) app/build/appicon.png --out "$ICONSET/icon_${s}x${s}@2x.png" >/dev/null
done
iconutil -c icns "$ICONSET" -o "$APP/Contents/Resources/AppIcon.icns"
install -m 755 pkg/uninstall.sh "$APP/Contents/Resources/uninstall.sh"
cp pkg/com.cfbtel.vpn.daemon.plist "$ROOT/Library/LaunchDaemons/"
chmod 755 "$ROOT/Library/PrivilegedHelperTools/com.cfbtel.vpn.daemon"
chmod 644 "$ROOT/Library/LaunchDaemons/com.cfbtel.vpn.daemon.plist"

echo "== code signing"
SIGN_APP=${CFBTEL_SIGN_APP:--}
SIGN_OPTS=(--force --options runtime)
if [ "$SIGN_APP" != "-" ]; then
	SIGN_OPTS+=(--timestamp)
fi
codesign "${SIGN_OPTS[@]}" --sign "$SIGN_APP" --identifier com.cfbtel.vpn.daemon "$ROOT/Library/PrivilegedHelperTools/com.cfbtel.vpn.daemon"
codesign "${SIGN_OPTS[@]}" --sign "$SIGN_APP" "$APP"
codesign --verify --strict --verbose=2 "$APP"
codesign --verify --strict --verbose=2 "$ROOT/Library/PrivilegedHelperTools/com.cfbtel.vpn.daemon"

echo "== installer"
chmod 755 pkg/scripts/preinstall pkg/scripts/postinstall
pkgbuild --root "$ROOT" --component-plist pkg/component.plist --scripts pkg/scripts \
	--identifier com.cfbtel.vpn --version "$VERSION" --install-location / "$WORK/component.pkg"
sed "s/@VERSION@/$VERSION/g" pkg/distribution.xml > "$WORK/distribution.xml"
PRODUCT_OPTS=(--distribution "$WORK/distribution.xml" --resources pkg/resources --package-path "$WORK")
if [ -n "${CFBTEL_SIGN_INSTALLER:-}" ]; then
	PRODUCT_OPTS+=(--sign "$CFBTEL_SIGN_INSTALLER" --timestamp)
fi
PKG=$OUT/CFBTEL-VPN-$VERSION.pkg
productbuild "${PRODUCT_OPTS[@]}" "$PKG"
(cd "$OUT" && shasum -a 256 "CFBTEL-VPN-$VERSION.pkg" > "CFBTEL-VPN-$VERSION.pkg.sha256")
ls -l "$OUT"
echo "Built $PKG"
