#!/bin/bash
# Standalone usage: bash scripts/package-macos.sh {app|package} {arm64|amd64} [output-root]
set -euo pipefail
cd "$(dirname "$0")/.."

mode=${1:-package}
arch=${2:-}
out=${3:-dist}
case "$mode" in app|package) ;; *) echo "Expected app or package" >&2; exit 2 ;; esac
if [[ -n "$arch" || "$mode" == package ]]; then
    arch=${arch:-$(go env GOHOSTARCH)}
    out="$out/$arch"
else
    arch=$(go env GOHOSTARCH)
fi
case "$arch" in
    arm64) cpu=arm64 ;;
    amd64) cpu=x86_64 ;;
    *) echo "Expected arm64 or amd64" >&2; exit 2 ;;
esac

mkdir -p "$out"
out=$(cd "$out" && pwd -P)
stage=$(mktemp -d "$out/.kuri-build.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
app="$stage/Kuri.app"
contents="$app/Contents"
bin="$contents/MacOS"
icons="$stage/Kuri.iconset"
mkdir -p "$bin" "$contents/Resources" "$icons"

plutil -lint assets/Info.plist
cp -X assets/Info.plist "$contents/Info.plist"
cp -X internal/localmodel/qwen.py "$contents/Resources/qwen.py"
for size in 16 32 128 256 512; do
    retina=$((size*2))
    sips -s format png -z "$size" "$size" assets/icon.png --out "$icons/icon_${size}x${size}.png" >/dev/null
    sips -s format png -z "$retina" "$retina" assets/icon.png --out "$icons/icon_${size}x${size}@2x.png" >/dev/null
done
iconutil -c icns "$icons" -o "$contents/Resources/Kuri.icns"

export MACOSX_DEPLOYMENT_TARGET=13.0
export SDKROOT="$(xcrun --sdk macosx --show-sdk-path)"
export CC="$(xcrun --sdk macosx --find clang)"
export CGO_ENABLED=1 GOOS=darwin GOARCH="$arch"
export CGO_CFLAGS="-O2 -arch $cpu -mmacosx-version-min=$MACOSX_DEPLOYMENT_TARGET"
export CGO_LDFLAGS="-arch $cpu -mmacosx-version-min=$MACOSX_DEPLOYMENT_TARGET"
xcrun --sdk macosx swiftc -parse-as-library -O -target "$cpu-apple-macosx$MACOSX_DEPLOYMENT_TARGET" \
    internal/localmodel/KuriLocalModel.swift -o "$bin/KuriLocalModel"
go build -buildvcs=false -trimpath -ldflags="-s -w -linkmode=external" -o "$bin/Kuri" .

for file in "$bin/Kuri" "$bin/KuriLocalModel"; do
    [[ $(lipo -archs "$file") == "$cpu" ]] || { echo "Unexpected architecture: $file" >&2; exit 1; }
    otool -l "$file" | awk -v version="$MACOSX_DEPLOYMENT_TARGET" '
        $1 == "minos" && $2 == version { ok=1 }
        END {exit !ok}
    ' || { echo "Unexpected minimum macOS version: $file" >&2; exit 1; }
done
codesign --force --sign - --timestamp=none "$bin/KuriLocalModel"
codesign --force --sign - --timestamp=none "$app"
codesign --verify --deep --strict --verbose=2 "$app"

if [[ "$mode" == package ]]; then
    name="Kuri-macOS-$arch"
    ditto -c -k --norsrc --keepParent "$app" "$stage/$name.zip"
    ditto -x -k "$stage/$name.zip" "$stage/unpacked"
    codesign --verify --deep --strict "$stage/unpacked/Kuri.app"
    ln -s /Applications "$stage/unpacked/Applications"
    hdiutil create -quiet -volname Kuri -fs HFS+ -format UDZO -nospotlight \
        -srcfolder "$stage/unpacked" "$stage/$name.dmg"
    codesign --force --sign - --timestamp=none "$stage/$name.dmg"
    codesign --verify --strict "$stage/$name.dmg"
    hdiutil verify -quiet "$stage/$name.dmg"
    mv -f "$stage/$name.zip" "$stage/$name.dmg" "$out/"
fi

# Replace only a previous Kuri build, never an unrelated directory. Staging
# a clean bundle also avoids carrying stale files into a later signature.
if [[ -e "$out/Kuri.app" || -L "$out/Kuri.app" ]]; then
    [[ ! -L "$out/Kuri.app" && $(plutil -extract CFBundleIdentifier raw "$out/Kuri.app/Contents/Info.plist") == com.wing.kuri ]] || {
        echo "Refusing to replace unknown output at $out/Kuri.app" >&2
        exit 1
    }
    mv "$out/Kuri.app" "$stage/previous.app"
fi
if ! mv "$app" "$out/Kuri.app"; then
    if [[ -d "$stage/previous.app" ]]; then mv "$stage/previous.app" "$out/Kuri.app"; fi
    exit 1
fi
printf 'Built %s for macOS %s in %s\n' "$mode" "$arch" "$out"
