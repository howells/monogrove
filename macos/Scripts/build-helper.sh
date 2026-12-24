#!/bin/sh
set -eu

if [ "${MONOGROVE_SKIP_HELPER:-0}" = "1" ]; then
  exit 0
fi

repo_root="${SRCROOT}/.."
resources_dir="${BUILT_PRODUCTS_DIR}/${CONTENTS_FOLDER_PATH}/Resources"
mkdir -p "${resources_dir}"

cd "${repo_root}"
CGO_ENABLED=0 go build \
  -trimpath \
  -ldflags "-s -w -X main.version=${MONOGROVE_VERSION}" \
  -o "${resources_dir}/monogrove" \
  ./cmd/monogrove
chmod 755 "${resources_dir}/monogrove"
