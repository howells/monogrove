#!/usr/bin/env bash
# Validate a locally built Monogrove native application without network access.

set -euo pipefail

ALLOW_UNSIGNED=0
REQUIRE_SIGNATURE=0
APP_PATH=""
DMG_PATH=""
APPCAST_PATH=""

usage() {
    cat <<'EOF'
Usage:
  validate-native-artifact.sh --app PATH [options]

Options:
  --allow-unsigned          Permit an unsigned application
  --require-signature      Require valid helper and application signatures
  --dmg PATH               Verify DMG/checksum naming against the native version
  --appcast PATH           Verify the matching appcast item, URL, minimum OS, and DMG size
EOF
}

while [ "$#" -gt 0 ]; do
    case "$1" in
        --app)
            [ "$#" -ge 2 ] || { echo "--app requires a path" >&2; exit 1; }
            APP_PATH="$2"
            shift 2
            ;;
        --dmg)
            [ "$#" -ge 2 ] || { echo "--dmg requires a path" >&2; exit 1; }
            DMG_PATH="$2"
            shift 2
            ;;
        --appcast)
            [ "$#" -ge 2 ] || { echo "--appcast requires a path" >&2; exit 1; }
            APPCAST_PATH="$2"
            shift 2
            ;;
        --allow-unsigned)
            ALLOW_UNSIGNED=1
            shift
            ;;
        --require-signature)
            REQUIRE_SIGNATURE=1
            shift
            ;;
        --help|-h)
            usage
            exit 0
            ;;
        *)
            echo "Unknown argument: $1" >&2
            usage >&2
            exit 1
            ;;
    esac
done

if [ "$ALLOW_UNSIGNED" -eq 1 ] && [ "$REQUIRE_SIGNATURE" -eq 1 ]; then
    echo "--allow-unsigned and --require-signature are mutually exclusive" >&2
    exit 1
fi
if [ -z "$APP_PATH" ]; then
    echo "--app is required" >&2
    usage >&2
    exit 1
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd -P)"
VERSION_FILE="${REPO_ROOT}/macos/Config/Version.xcconfig"
APPCAST_LEGACY_CONTRACT="${REPO_ROOT}/contracts/appcast-legacy-items.json"
EXPECTED_BUNDLE_ID="com.danielhowells.monogrove"
EXPECTED_MINIMUM_OS="26.0"
EXPECTED_APP_NAME="Monogrove.app"
EXPECTED_HELPER_NAME="monogrove"

fail() {
    echo "Artifact validation failed: $*" >&2
    exit 1
}

require_command() {
    command -v "$1" >/dev/null 2>&1 || fail "required command not found: $1"
}

read_version() {
    local source_file="$1"
    local count
    local value

    [ -f "$source_file" ] || fail "missing version authority: $source_file"
    count="$(awk '
        /^[[:space:]]*MONOGROVE_VERSION[[:space:]]*=/ {
            sub(/[[:space:]]*(\/\/|#).*$/, "")
            seen++
        }
        END { print seen + 0 }
    ' "$source_file")"
    [ "$count" -eq 1 ] || fail "expected exactly one MONOGROVE_VERSION assignment"

    value="$(awk '
        /^[[:space:]]*MONOGROVE_VERSION[[:space:]]*=/ {
            sub(/[[:space:]]*(\/\/|#).*$/, "")
            sub(/^[^=]*=[[:space:]]*/, "")
            sub(/[[:space:]]*$/, "")
            print
        }
    ' "$source_file")"
    printf '%s\n' "$value" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$' ||
        fail "invalid MONOGROVE_VERSION: $value"
    printf '%s\n' "$value"
}

plist_value() {
    /usr/libexec/PlistBuddy -c "Print :$2" "$1" 2>/dev/null ||
        fail "missing Info.plist key $2"
}

require_universal_binary() {
    local binary="$1"
    local arches
    local required

    [ -f "$binary" ] || fail "binary is missing: $binary"
    [ ! -L "$binary" ] || fail "binary must not be a symlink: $binary"
    [ -x "$binary" ] || fail "binary is not executable: $binary"
    arches="$(lipo -archs "$binary" 2>/dev/null)" ||
        fail "not a Mach-O binary: $binary"
    for required in arm64 x86_64; do
        case " $arches " in
            *" $required "*) ;;
            *) fail "$binary is missing $required (has: $arches)" ;;
        esac
    done
}

version_at_least() {
    awk -v actual="$1" -v required="$2" '
        BEGIN {
            split(actual, a, ".")
            split(required, r, ".")
            for (i = 1; i <= 3; i++) {
                av = (a[i] == "" ? 0 : a[i]) + 0
                rv = (r[i] == "" ? 0 : r[i]) + 0
                if (av > rv) exit 0
                if (av < rv) exit 1
            }
            exit 0
        }
    '
}

assert_no_entitlements() {
    local target="$1"
    local entitlement_file="$2"

    : > "$entitlement_file"
    if codesign -d --entitlements :- "$target" > "$entitlement_file" 2>/dev/null; then
        # codesign exits successfully and writes no payload when a Mach-O has no
        # entitlement blob. That is the desired state, not an invalid plist.
        [ -s "$entitlement_file" ] || return 0
        python3 - "$target" "$entitlement_file" <<'PY'
import plistlib
import sys

target, entitlement_file = sys.argv[1:]
with open(entitlement_file, "rb") as handle:
    entitlements = plistlib.load(handle)
if not isinstance(entitlements, dict) or entitlements:
    keys = ", ".join(sorted(entitlements)) if isinstance(entitlements, dict) else "invalid plist"
    raise SystemExit(f"{target} must have no entitlements; found: {keys}")
PY
    elif [ "$REQUIRE_SIGNATURE" -eq 1 ]; then
        fail "could not inspect signed entitlements for $target"
    fi
}

require_command lipo
require_command python3
require_command shasum

VERSION="$(read_version "$VERSION_FILE")"
[ -d "$APP_PATH" ] || fail "application bundle does not exist: $APP_PATH"
[ ! -L "$APP_PATH" ] || fail "application bundle must not be a symlink"
[ "$(basename "$APP_PATH")" = "$EXPECTED_APP_NAME" ] ||
    fail "expected bundle name $EXPECTED_APP_NAME, got $(basename "$APP_PATH")"

INFO_PLIST="${APP_PATH}/Contents/Info.plist"
[ -f "$INFO_PLIST" ] || fail "missing Contents/Info.plist"

BUNDLE_ID="$(plist_value "$INFO_PLIST" CFBundleIdentifier)"
MARKETING_VERSION="$(plist_value "$INFO_PLIST" CFBundleShortVersionString)"
BUNDLE_VERSION="$(plist_value "$INFO_PLIST" CFBundleVersion)"
MINIMUM_OS="$(plist_value "$INFO_PLIST" LSMinimumSystemVersion)"
APP_EXECUTABLE_NAME="$(plist_value "$INFO_PLIST" CFBundleExecutable)"

[ "$BUNDLE_ID" = "$EXPECTED_BUNDLE_ID" ] ||
    fail "bundle id is $BUNDLE_ID, expected $EXPECTED_BUNDLE_ID"
[ "$MARKETING_VERSION" = "$VERSION" ] ||
    fail "marketing version $MARKETING_VERSION differs from $VERSION_FILE ($VERSION)"
[ "$BUNDLE_VERSION" = "$VERSION" ] ||
    fail "bundle version $BUNDLE_VERSION differs from $VERSION_FILE ($VERSION)"
version_at_least "$MINIMUM_OS" "$EXPECTED_MINIMUM_OS" ||
    fail "deployment target $MINIMUM_OS is below macOS $EXPECTED_MINIMUM_OS"

APP_EXECUTABLE="${APP_PATH}/Contents/MacOS/${APP_EXECUTABLE_NAME}"
HELPER="${APP_PATH}/Contents/Resources/${EXPECTED_HELPER_NAME}"
require_universal_binary "$APP_EXECUTABLE"
require_universal_binary "$HELPER"

HELPER_VERSION="$("$HELPER" version)"
[ "$HELPER_VERSION" = "Monogrove ${VERSION}" ] ||
    fail "helper version output is '$HELPER_VERSION', expected 'Monogrove ${VERSION}'"

SMOKE_HOME="$(mktemp -d "${TMPDIR:-/tmp}/monogrove-artifact-smoke.XXXXXX")"
ENTITLEMENTS_DIR="$(mktemp -d "${TMPDIR:-/tmp}/monogrove-entitlements.XXXXXX")"
cleanup() {
    rm -rf -- "$SMOKE_HOME" "$ENTITLEMENTS_DIR"
}
trap cleanup EXIT INT TERM

python3 - "$HELPER" "$VERSION" "$SMOKE_HOME" <<'PY'
import json
import os
import pathlib
import subprocess
import sys

helper, expected_version, smoke_home = sys.argv[1:]
env = os.environ.copy()
env["HOME"] = smoke_home
env["XDG_CONFIG_HOME"] = str(pathlib.Path(smoke_home) / "config")
env.pop("MONOGROVE_ROOT", None)

def run(args, payload=b"", timeout=8):
    completed = subprocess.run(
        args,
        input=payload,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        env=env,
        timeout=timeout,
        check=False,
    )
    if completed.returncode != 0:
        raise SystemExit(
            f"{args!r} exited {completed.returncode}; stderr contained "
            f"{len(completed.stderr)} redacted bytes"
        )
    return completed.stdout

schema_bytes = run([helper, "schema", "--json"])
schema = json.loads(schema_bytes)
if schema.get("version") != expected_version:
    raise SystemExit("public schema version does not match Version.xcconfig")
serialized_schema = json.dumps(schema)
if "desktop-serve" in serialized_schema:
    raise SystemExit("private desktop mode leaked into public schema")

help_text = run([helper, "help"]).decode("utf-8")
if "desktop-serve" in help_text:
    raise SystemExit("private desktop mode leaked into public help")

eof_output = run([helper, "desktop-serve", "--stdio"])
if eof_output.strip():
    raise SystemExit("private helper emitted protocol output after immediate EOF")

bootstrap_request = (
    b'{"id":"artifact-bootstrap","method":"bootstrap","params":{}}\n'
)
bootstrap_output = run([helper, "desktop-serve", "--stdio"], bootstrap_request)
bootstrap_lines = [line for line in bootstrap_output.splitlines() if line]
if len(bootstrap_lines) != 1:
    raise SystemExit("bootstrap did not return exactly one protocol frame")
bootstrap = json.loads(bootstrap_lines[0])
result = bootstrap.get("result", {})
if bootstrap.get("id") != "artifact-bootstrap":
    raise SystemExit("bootstrap response id did not match")
if result.get("helperVersion") != expected_version:
    raise SystemExit("bootstrap helperVersion did not match Version.xcconfig")
if not isinstance(result.get("protocolVersion"), int):
    raise SystemExit("bootstrap omitted integer protocolVersion")

malformed_request = (
    b'{"id":"artifact-invalid","method":"bootstrap","params":{},"unknown":true}\n'
)
malformed_output = run([helper, "desktop-serve", "--stdio"], malformed_request)
malformed_lines = [line for line in malformed_output.splitlines() if line]
if len(malformed_lines) != 1:
    raise SystemExit("malformed request did not return exactly one protocol frame")
malformed = json.loads(malformed_lines[0])
error = malformed.get("error", {})
if error.get("code") != "protocol/invalid-request":
    raise SystemExit("malformed request did not return protocol/invalid-request")
PY

if [ "$REQUIRE_SIGNATURE" -eq 1 ]; then
    require_command codesign
    codesign --verify --strict --verbose=2 "$HELPER"
    codesign --verify --strict --verbose=2 "$APP_PATH"
elif [ "$ALLOW_UNSIGNED" -ne 1 ]; then
    fail "choose either --allow-unsigned or --require-signature"
fi

assert_no_entitlements "$HELPER" "${ENTITLEMENTS_DIR}/helper.plist"
assert_no_entitlements "$APP_PATH" "${ENTITLEMENTS_DIR}/app.plist"

if [ -n "$DMG_PATH" ]; then
    [ -f "$DMG_PATH" ] || fail "DMG does not exist: $DMG_PATH"
    [ "$(basename "$DMG_PATH")" = "Monogrove-${VERSION}.dmg" ] ||
        fail "DMG filename does not agree with Version.xcconfig"
    [ -f "${DMG_PATH}.sha256" ] || fail "DMG checksum file is missing"
    EXPECTED_SUM="$(shasum -a 256 "$DMG_PATH" | awk '{print $1}')"
    RECORDED_SUM="$(awk 'NR == 1 { print $1 }' "${DMG_PATH}.sha256")"
    RECORDED_NAME="$(awk 'NR == 1 { print $2 }' "${DMG_PATH}.sha256")"
    [ "$EXPECTED_SUM" = "$RECORDED_SUM" ] || fail "DMG checksum file is stale"
    [ "$RECORDED_NAME" = "$(basename "$DMG_PATH")" ] ||
        fail "DMG checksum filename is stale"
fi

if [ -n "$APPCAST_PATH" ]; then
    [ -f "$APPCAST_PATH" ] || fail "appcast does not exist: $APPCAST_PATH"
    [ -f "$APPCAST_LEGACY_CONTRACT" ] || fail "legacy appcast contract is missing"
    python3 - "$APPCAST_PATH" "$VERSION" "$EXPECTED_MINIMUM_OS" "$DMG_PATH" "$APPCAST_LEGACY_CONTRACT" <<'PY'
import hashlib
import json
import os
import pathlib
import sys
import xml.etree.ElementTree as ET
from urllib.parse import urlparse

appcast, version, minimum_os, dmg, legacy_contract = sys.argv[1:]
sparkle = "{http://www.andymatuschak.org/xml-namespaces/sparkle}"
root = ET.parse(appcast).getroot()
matching = []
items = root.findall("./channel/item")
for item in items:
    short_version = item.findtext(f"{sparkle}shortVersionString")
    if short_version == version:
        matching.append(item)
if len(matching) != 1:
    raise SystemExit(f"appcast must contain exactly one item for {version}")

item = matching[0]
minimum = item.findtext(f"{sparkle}minimumSystemVersion") or ""
def parts(value):
    return tuple((int(part) for part in value.split("."))) + (0, 0, 0)
if parts(minimum)[:3] != parts(minimum_os)[:3]:
    raise SystemExit(f"appcast minimum macOS {minimum} must equal {minimum_os}")

enclosure = item.find("enclosure")
if enclosure is None:
    raise SystemExit("matching appcast item has no enclosure")
expected_name = f"Monogrove-{version}.dmg"
download = urlparse(enclosure.get("url", ""))
if download.scheme != "https" or download.hostname not in {"monogrove.com", "www.monogrove.com"}:
    raise SystemExit("appcast enclosure must use the approved Monogrove HTTPS origin")
if download.username or download.password or download.query or download.fragment:
    raise SystemExit("appcast enclosure URL contains credentials, a query, or a fragment")
actual_name = pathlib.PurePosixPath(download.path).name
if actual_name != expected_name:
    raise SystemExit("appcast enclosure filename does not match Version.xcconfig")
if enclosure.get("type") != "application/octet-stream":
    raise SystemExit("appcast enclosure type must be application/octet-stream")
if dmg:
    actual_length = os.path.getsize(dmg)
    if enclosure.get("length") != str(actual_length):
        raise SystemExit("appcast enclosure length does not match the DMG")

with open(legacy_contract, encoding="utf-8") as handle:
    expected_legacy = json.load(handle)
actual_legacy = {}
for candidate in items:
    candidate_version = candidate.findtext(f"{sparkle}shortVersionString")
    if candidate_version == version:
        continue
    actual_legacy[candidate_version] = hashlib.sha256(
        ET.tostring(candidate, encoding="utf-8")
    ).hexdigest()
if actual_legacy != expected_legacy:
    raise SystemExit("older appcast items changed or were removed")
PY
fi

echo "Native artifact validation passed"
echo "  version:       $VERSION"
echo "  bundle id:     $BUNDLE_ID"
echo "  deployment:    $MINIMUM_OS"
echo "  app arches:    $(lipo -archs "$APP_EXECUTABLE")"
echo "  helper arches: $(lipo -archs "$HELPER")"
