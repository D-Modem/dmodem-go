#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Copyright (C) 2026 D-Modem Authors
#
# Makes testdata/golden.txt again from a D-Modem checkout: it builds
# tools/golden/golden.cpp with the C++ modem's blocks and runs it.
#
#     scripts/golden.sh /path/to/D-Modem
set -eu
d=${1:?usage: scripts/golden.sh /path/to/D-Modem}
here=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
${CXX:-c++} -std=c++20 -O1 -ffp-contract=off -I"$d/dsp" -I"$d/include" -I"$d/core" \
	"$here/tools/golden/golden.cpp" "$d/dsp/dsp_util.cpp" -o "$tmp/golden"
"$tmp/golden" > "$here/testdata/golden.txt"
echo "D-Modem $(git -C "$d" rev-parse HEAD)" > "$here/testdata/golden.src"
