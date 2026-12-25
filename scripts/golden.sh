#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Copyright (C) 2026 D-Modem Authors
#
# Makes testdata/golden.txt and testdata/v42bis.txt again from a D-Modem
# checkout: it builds the golden tools of tools/CMakeLists.txt with the
# C++ modem's blocks and runs them.
#
#     scripts/golden.sh /path/to/D-Modem
set -eu
d=${1:?usage: scripts/golden.sh /path/to/D-Modem}
here=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cmake -S "$here/tools" -B "$tmp" -DDMODEM_SOURCE="$d" -DCMAKE_BUILD_TYPE=Release >/dev/null
cmake --build "$tmp" --target golden link-golden pcm-golden >/dev/null
"$tmp/golden" > "$here/testdata/golden.txt"
"$tmp/link-golden" > "$here/testdata/v42bis.txt"
"$tmp/link-golden" mnp5 > "$here/testdata/mnp5.txt"
"$tmp/link-golden" mnp7 > "$here/testdata/mnp7.txt"
"$tmp/link-golden" v44 > "$here/testdata/v44.txt"
"$tmp/link-golden" zstd > "$here/testdata/zstd.txt"
"$tmp/pcm-golden" > "$here/testdata/pcm_golden.txt"
echo "D-Modem $(git -C "$d" rev-parse HEAD)" > "$here/testdata/golden.src"
