#!/bin/bash
set -euo pipefail

# Only these four packages may leave the build directory. Local dist/
# may also contain private reports, diagnostic snapshots and development apps.
cd "${1:-dist}"
mkdir -p release
names=()
for arch in arm64 amd64; do
    for type in dmg zip; do
        file="Kuri-macOS-$arch.$type"
        [[ -s "$arch/$file" && ! -L "$arch/$file" ]]
        cp -X "$arch/$file" "release/$file"
        names+=("$file")
    done
done
cd release
shasum -a 256 "${names[@]}" > SHA256SUMS
shasum -a 256 -c SHA256SUMS
