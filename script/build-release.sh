#!/usr/bin/env bash
# Build, validate, sign, notarize, and package the native Monogrove app.
#
# Usage:
#   ./script/build-release.sh
#   ./script/build-release.sh --unsigned
#   ./script/build-release.sh --unsigned --bundle-only
#   ./script/build-release.sh --no-notarize
#
# Full signed builds require:
#   APPLE_DEVELOPER_ID       Developer ID Application identity
#   APPLE_KEYCHAIN_PROFILE  notarytool profile (preferred)
# or:
#   APPLE_ID
#   APPLE_TEAM_ID
#   APPLE_APP_PASSWORD

set -euo pipefail

UNSIGNED=0
NO_NOTARIZE=0
BUNDLE_ONLY=0

for arg in "$@"; do
    case "$arg" in
        --unsigned) UNSIGNED=1 ;;
        --no-notarize) NO_NOTARIZE=1 ;;
        --bundle-only) BUNDLE_ONLY=1 ;;
        --help|-h)
            sed -n '2,/^$/p' "$0"
            exit 0
            ;;
        *)
            echo "Unknown argument: $arg" >&2
            exit 1
            ;;
    esac
done

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd -P)"
VERSION_FILE="${REPO_ROOT}/macos/Config/Version.xcconfig"
XCODE_PROJECT="${REPO_ROOT}/macos/Monogrove.xcodeproj"
VALIDATOR="${SCRIPT_DIR}/validate-native-artifact.sh"
PRODUCT_NAME="Monogrove"
BUNDLE_ID="com.danielhowells.monogrove"
APP_BUNDLE_NAME="${PRODUCT_NAME}.app"
APP_OUTPUT_DIR="${REPO_ROOT}/build/native"
APP_PATH="${APP_OUTPUT_DIR}/${APP_BUNDLE_NAME}"
DIST_DIR="${REPO_ROOT}/dist"

read_version() {
    local source_file="$1"
    local count
    local value

    if [ ! -f "$source_file" ]; then
        echo "Missing version authority: $source_file" >&2
        return 1
    fi

    count="$(awk '
        /^[[:space:]]*MONOGROVE_VERSION[[:space:]]*=/ {
            sub(/[[:space:]]*(\/\/|#).*$/, "")
            seen++
        }
        END { print seen + 0 }
    ' "$source_file")"
    if [ "$count" -ne 1 ]; then
        echo "Expected exactly one MONOGROVE_VERSION assignment in $source_file" >&2
        return 1
    fi

    value="$(awk '
        /^[[:space:]]*MONOGROVE_VERSION[[:space:]]*=/ {
            sub(/[[:space:]]*(\/\/|#).*$/, "")
            sub(/^[^=]*=[[:space:]]*/, "")
            sub(/[[:space:]]*$/, "")
            print
        }
    ' "$source_file")"
    if ! printf '%s\n' "$value" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$'; then
        echo "MONOGROVE_VERSION must be an exact numeric semantic version, got: $value" >&2
        return 1
    fi
    printf '%s\n' "$value"
}

require_command() {
    if ! command -v "$1" >/dev/null 2>&1; then
        echo "Required command not found: $1" >&2
        exit 1
    fi
}

safe_remove_app() {
    local target="$1"
    case "$target" in
        "${REPO_ROOT}/build/native/"*.app)
            rm -rf -- "$target"
            ;;
        *)
            echo "Refusing to remove unexpected app path: $target" >&2
            exit 1
            ;;
    esac
}

VERSION="$(read_version "$VERSION_FILE")"

if [ ! -d "$XCODE_PROJECT" ]; then
    echo "Missing native Xcode project: $XCODE_PROJECT" >&2
    echo "Generate and check in macos/Monogrove.xcodeproj before building a release." >&2
    exit 1
fi
if [ ! -x "$VALIDATOR" ]; then
    echo "Artifact validator is missing or not executable: $VALIDATOR" >&2
    exit 1
fi

require_command go
require_command lipo
require_command xcodebuild
require_command ditto
require_command shasum

if [ "$BUNDLE_ONLY" -eq 0 ]; then
    require_command create-dmg
fi

if [ "$UNSIGNED" -eq 0 ]; then
    : "${APPLE_DEVELOPER_ID:?must be set for a signed release}"
    require_command codesign
    if [ "$NO_NOTARIZE" -eq 0 ]; then
        require_command xcrun
        if [ -z "${APPLE_KEYCHAIN_PROFILE:-}" ]; then
            : "${APPLE_ID:?must be set when APPLE_KEYCHAIN_PROFILE is not used}"
            : "${APPLE_TEAM_ID:?must be set when APPLE_KEYCHAIN_PROFILE is not used}"
            : "${APPLE_APP_PASSWORD:?must be set when APPLE_KEYCHAIN_PROFILE is not used}"
        fi
    fi
fi

TEMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/monogrove-release.XXXXXX")"
cleanup() {
    rm -rf -- "$TEMP_DIR"
}
trap cleanup EXIT INT TERM

HELPER_ARM64="${TEMP_DIR}/monogrove-arm64"
HELPER_X86_64="${TEMP_DIR}/monogrove-x86_64"
UNIVERSAL_HELPER="${TEMP_DIR}/monogrove"
DERIVED_DATA="${TEMP_DIR}/DerivedData"
BUILT_APP="${DERIVED_DATA}/Build/Products/Release/${APP_BUNDLE_NAME}"

echo "Monogrove native release build"
echo "  version:       $VERSION"
echo "  bundle id:     $BUNDLE_ID"
echo "  deployment:    macOS 26.0"
echo "  signed:        $([ "$UNSIGNED" -eq 0 ] && echo yes || echo no)"
echo "  notarized:     $([ "$UNSIGNED" -eq 0 ] && [ "$NO_NOTARIZE" -eq 0 ] && [ "$BUNDLE_ONLY" -eq 0 ] && echo yes || echo no)"
echo "  bundle only:   $([ "$BUNDLE_ONLY" -eq 1 ] && echo yes || echo no)"

echo "[1/6] Building arm64 and x86_64 Go helpers"
(
    cd "$REPO_ROOT"
    CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 \
        go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
        -o "$HELPER_ARM64" ./cmd/monogrove
    CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 \
        go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
        -o "$HELPER_X86_64" ./cmd/monogrove
)
lipo -create -output "$UNIVERSAL_HELPER" "$HELPER_ARM64" "$HELPER_X86_64"
chmod 755 "$UNIVERSAL_HELPER"

echo "[2/6] Building the universal Swift application"
XCODE_OVERRIDES=(
    ARCHS="arm64 x86_64"
    ONLY_ACTIVE_ARCH=NO
    CODE_SIGNING_ALLOWED=NO
)
if [ "$UNSIGNED" -eq 1 ]; then
    # Local unsigned bundles must be launchable for manual and UI smoke tests.
    # Signed distribution builds omit this compile-time condition and enforce
    # the full Developer ID team requirement in HelperSecurity.
    XCODE_OVERRIDES+=(
        'SWIFT_ACTIVE_COMPILATION_CONDITIONS=$(inherited) MONOGROVE_UNSIGNED_BUILD'
    )
fi
MONOGROVE_SKIP_HELPER=1 xcodebuild \
    -project "$XCODE_PROJECT" \
    -scheme Monogrove \
    -configuration Release \
    -destination "generic/platform=macOS" \
    -derivedDataPath "$DERIVED_DATA" \
    "${XCODE_OVERRIDES[@]}" \
    clean build

if [ ! -d "$BUILT_APP" ]; then
    echo "Xcode did not produce the expected app: $BUILT_APP" >&2
    exit 1
fi

mkdir -p "$APP_OUTPUT_DIR"
if [ -e "$APP_PATH" ]; then
    safe_remove_app "$APP_PATH"
fi
ditto "$BUILT_APP" "$APP_PATH"
mkdir -p "${APP_PATH}/Contents/Resources"
install -m 755 "$UNIVERSAL_HELPER" "${APP_PATH}/Contents/Resources/monogrove"

echo "[3/6] Validating the unsigned native bundle"
"$VALIDATOR" --allow-unsigned --app "$APP_PATH"

if [ "$UNSIGNED" -eq 0 ]; then
    echo "[4/6] Signing nested helper, then application"
    codesign \
        --force \
        --options runtime \
        --timestamp \
        --sign "$APPLE_DEVELOPER_ID" \
        "${APP_PATH}/Contents/Resources/monogrove"
    codesign \
        --force \
        --options runtime \
        --timestamp \
        --sign "$APPLE_DEVELOPER_ID" \
        "$APP_PATH"

    codesign --verify --strict --verbose=2 "${APP_PATH}/Contents/Resources/monogrove"
    codesign --verify --strict --verbose=2 "$APP_PATH"
    "$VALIDATOR" --require-signature --app "$APP_PATH"
else
    echo "[4/6] Signing skipped for local unsigned build"
fi

if [ "$BUNDLE_ONLY" -eq 1 ]; then
    echo "Native bundle ready: $APP_PATH"
    exit 0
fi

mkdir -p "$DIST_DIR"

if [ "$UNSIGNED" -eq 0 ] && [ "$NO_NOTARIZE" -eq 0 ]; then
    echo "[5/6] Notarizing and stapling the application"
    NOTARIZE_ZIP="${TEMP_DIR}/${PRODUCT_NAME}-${VERSION}-notarize.zip"
    ditto -c -k --keepParent "$APP_PATH" "$NOTARIZE_ZIP"
    if [ -n "${APPLE_KEYCHAIN_PROFILE:-}" ]; then
        xcrun notarytool submit "$NOTARIZE_ZIP" \
            --keychain-profile "$APPLE_KEYCHAIN_PROFILE" \
            --wait
    else
        xcrun notarytool submit "$NOTARIZE_ZIP" \
            --apple-id "$APPLE_ID" \
            --team-id "$APPLE_TEAM_ID" \
            --password "$APPLE_APP_PASSWORD" \
            --wait
    fi
    xcrun stapler staple "$APP_PATH"
    xcrun stapler validate "$APP_PATH"
else
    echo "[5/6] Application notarization skipped"
fi

echo "[6/6] Creating DMG, checksum, and release-notes template"
DMG_PATH="${DIST_DIR}/${PRODUCT_NAME}-${VERSION}.dmg"
if [ -e "$DMG_PATH" ]; then
    rm -f -- "$DMG_PATH"
fi
create-dmg \
    --volname "${PRODUCT_NAME} ${VERSION}" \
    --window-size 540 360 \
    --icon-size 96 \
    --icon "$APP_BUNDLE_NAME" 140 180 \
    --app-drop-link 400 180 \
    --no-internet-enable \
    --hdiutil-quiet \
    "$DMG_PATH" \
    "$APP_PATH"

if [ "$UNSIGNED" -eq 0 ]; then
    codesign --force --sign "$APPLE_DEVELOPER_ID" --timestamp "$DMG_PATH"
    codesign --verify --verbose=2 "$DMG_PATH"
fi
if [ "$UNSIGNED" -eq 0 ] && [ "$NO_NOTARIZE" -eq 0 ]; then
    if [ -n "${APPLE_KEYCHAIN_PROFILE:-}" ]; then
        xcrun notarytool submit "$DMG_PATH" \
            --keychain-profile "$APPLE_KEYCHAIN_PROFILE" \
            --wait
    else
        xcrun notarytool submit "$DMG_PATH" \
            --apple-id "$APPLE_ID" \
            --team-id "$APPLE_TEAM_ID" \
            --password "$APPLE_APP_PASSWORD" \
            --wait
    fi
    xcrun stapler staple "$DMG_PATH"
    xcrun stapler validate "$DMG_PATH"
fi

SHASUM="$(shasum -a 256 "$DMG_PATH" | awk '{print $1}')"
printf '%s  %s\n' "$SHASUM" "$(basename "$DMG_PATH")" > "${DMG_PATH}.sha256"

RELEASE_NOTES="${DIST_DIR}/${PRODUCT_NAME}-${VERSION}-release-notes.md"
if [ ! -f "$RELEASE_NOTES" ]; then
    {
        printf '# Monogrove %s\n\n' "$VERSION"
        printf '## What'\''s new\n\n-\n\n'
        printf '## Bug fixes\n\n-\n\n'
        printf '## Notes\n\n-\n'
    } > "$RELEASE_NOTES"
fi

VALIDATION_ARGS=(--app "$APP_PATH" --dmg "$DMG_PATH")
if [ "$UNSIGNED" -eq 0 ]; then
    VALIDATION_ARGS=(--require-signature "${VALIDATION_ARGS[@]}")
else
    VALIDATION_ARGS=(--allow-unsigned "${VALIDATION_ARGS[@]}")
fi
"$VALIDATOR" "${VALIDATION_ARGS[@]}"

echo
echo "Build complete"
echo "  $APP_PATH"
echo "  $DMG_PATH"
echo "  ${DMG_PATH}.sha256"
echo "  $RELEASE_NOTES"
echo "  sha256: $SHASUM"
echo
echo "Release publication is not finalized yet."
echo "Add the final DMG byte length to site/public/appcast.xml, then run:"
echo "  ./script/finalize-native-release.sh"
