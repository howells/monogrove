#!/usr/bin/env bash
# Final release gate: the signed app, DMG, checksum, and completed appcast must
# agree before publication. This intentionally runs after the DMG byte length
# has been inserted into the new appcast item.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd -P)"
VERSION_FILE="${REPO_ROOT}/macos/Config/Version.xcconfig"
APP_PATH="${REPO_ROOT}/build/native/Monogrove.app"
APPCAST_PATH="${REPO_ROOT}/site/public/appcast.xml"

if [ "$#" -gt 0 ]; then
    if [ "$#" -ne 2 ] || [ "$1" != "--appcast" ]; then
        echo "Usage: finalize-native-release.sh [--appcast PATH]" >&2
        exit 1
    fi
    APPCAST_PATH="$2"
fi

VERSION="$(awk -F= '
    /^[[:space:]]*MONOGROVE_VERSION[[:space:]]*=/ {
        value=$2
        gsub(/^[[:space:]]+|[[:space:]]+$/, "", value)
        print value
    }
' "$VERSION_FILE")"
DMG_PATH="${REPO_ROOT}/dist/Monogrove-${VERSION}.dmg"

"${SCRIPT_DIR}/validate-native-artifact.sh" \
    --require-signature \
    --app "$APP_PATH" \
    --dmg "$DMG_PATH" \
    --appcast "$APPCAST_PATH"

echo "Native release finalized for publication: ${VERSION}"
