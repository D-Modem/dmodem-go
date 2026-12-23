<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# dmodem-go: technical details

This file is for the people who change the code. For a summary, refer to
[README.md](README.md).

## Packages

| Package | Contents | C++ source |
| --- | --- | --- |
| `dmodem` (root) | `Modem`: one line. Samples in and out, data in and out, call control, events | `core/modem.cpp` |
| `at` | `Terminal`: the AT command interpreter on a `Modem` | `core/at.cpp` |
| `pump` | The `Pump` interface, the registry, `Base`, and the pumps: FSK (V.21, V.23, Bell 103, Bell 202) and V.22 (V.22, V.22bis, Bell 212A) | `dsp/modem_dp.h`, `dsp/pump.h`, `dsp/dp_fsk.cpp`, `dsp/dp_v22.cpp` |
| `dsp` | Complex numbers, oscillator, biquads, Goertzel, power meters, circuit 109, RRC pulse, QAM transmitter, V.22 scrambler | `dsp/dsp_util.cpp`, `dsp/dsp.h`, `dsp/qam.cpp` |
| `g711` | mu-law and A-law, by table look-up | `dsp/g711.h` |
| `link` | The link layer between the pump and the DTE: start-stop characters, HDLC framing, the V.42 detection phase and V.42 LAPM | `link/link.cpp`, `link/hdlc.cpp`, `link/lapm.cpp` |
| `link/compress` | V.42bis data compression | `link/v42bis.cpp` |
| `async` | Start-stop framing of bytes (8N1). The modem uses `link` now; `async` stays for other users | `core/modem.cpp` |
| `bus` | The messages of the D-PBX media bus, version 1 | `frontend/dpbx/bus.cpp` |
| `cmd/dmodem-worker` | The Go modem as a D-PBX worker | `frontend/dpbx/dmodem_dpbx.cpp` |
| `internal/interop` | The tests against the C++ modem | |

## How a call runs

1. The host calls `Modem.Answer` or `Modem.Dial`. The modem makes the
   first pump from the registry (`pump.New`).
2. The host calls `Modem.Process` (or `ProcessG711`) for each 20 ms
   frame. The modem gives the frame to the pump.
3. The pump gets the bits to send from the `link.Link` and gives the
   received bits to it.
4. When the pump returns `Connect`, the modem starts the link. The link
   does the V.42 detection phase and, if the other modem agrees, LAPM
   with XID and V.42bis. When the link is up, the modem sends a
   `Connect` event with the protocol and the compression. When the
   pump returns `ChangeDP`, the modem makes the pump that
   `Runtime.Requested` names (the automode fallback).
5. When the pump returns `Error` (time limit or carrier loss), the
   modem sends a `Disconnect` event and goes to `Idle`.

## Link layer

The `link` package is a port of the C++ link layer without the parts
that later phases need (MNP, V.44, the V.80 and V.76 modes).

| Part | File | Notes |
| --- | --- | --- |
| Bit queue, FCS-16 and FCS-32 | `bits.go` | Tables as in `include/dm_fcs.h` |
| Start-stop characters | `async.go` | Used before LAPM and when the other modem has no V.42 |
| HDLC framing | `hdlc.go` | Flags, zero-bit insertion, FCS, aborts |
| V.42 detection | `detect.go` | ODP and ADP (8.10/V.42). The answerer waits 3 × T400, as the C++ modem does when MNP is on |
| LAPM | `lapm.go` | SABME, I, RR, RNR, REJ, SREJ, XID, DISC, DM, FRMR; windows up to 15 frames; XID with the V.42bis parameters and the 32-bit FCS |
| V.42bis | `compress/v42bis.go` | The encoder output is bit-exact with the C++ encoder |

The modem gives the link a `link.Config`. `Modem.SetLink` sets it for
the next call. `DefaultConfig` is V.42 with detection, V.42bis both
ways, and plain characters when the other modem has no V.42. The modem
does not start the link layer for V.21, V.23, Bell 103 and Bell 202,
as the C++ modem does.

The AT commands of the link:

| Command | Effect |
| --- | --- |
| `\N0`, `\N1` | No error correction |
| `\N2` | Error correction required: the call ends without it |
| `\N3` | Error correction when the other modem has it (the default) |
| `\N4` | V.42 required |
| `\N5` | `ERROR`: MNP is not in the Go modem yet |
| `\V1` | The result shows the protocol: `CONNECT 2400/LAPM/V42bis` |
| `%C0`, `%C1` | No compression (MNP 5 is not in the Go modem yet) |
| `%C2`, `%C3` | V.42bis both ways |
| `+ES=a,b,c` | The values of one `\N` mode, as in the C++ modem |
| `+DS=d` | V.42bis directions: 0 none, 1 transmit, 2 receive, 3 both |

## Pumps

Each pump embeds `pump.Base`. `Base` has the sample loop, the counters,
the time limits (S7 and S10), and the steps to connect and to hand over
to another pump. A pump adds only `sample` (one sample in, one sample
out) and `inData`.

A pump registers its modulations in an `init` function with
`pump.Register`. To add a modulation, add a file with a new pump type,
register it, and add a case to `TestGoToGo` and to
`internal/interop`.

Not ported yet from `dp_v22.cpp`: remote loop 2 (7.1/V.22) and the
call statistics other than the SNR.

## Tests

| Test | What it checks |
| --- | --- |
| `go test ./...` | All unit tests |
| `dsp`, `g711` golden tests | The Go blocks against the vectors of the C++ blocks in `testdata/golden.txt`. The oscillator, the scrambler and G.711 are bit-exact. The filters and the pulse agree to 1e-6 |
| `pump.TestGoToGo` | Two Go pumps through G.711, with and without noise, in each modulation |
| `internal/interop` `TestCallCpp` | A Go pump calls the C++ D-PBX worker `dmodem-dpbx-diag` over the media bus, in 5 modes: V.22bis, V.22, V.21, Bell 103 forced, and V.22bis with the C++ automode |
| `link/compress` `TestGoldenCpp` | The V.42bis encoder and decoder against `testdata/v42bis.txt` from the C++ code: text, short and long strings, random data, all byte values and runs |
| `link` | Two Go links: LAPM with and without V.42bis, FCS-16, a line with a bit error rate of 1e-4, no detection, one side without V.42, a slow DTE and a remote modem that stops |
| `internal/interop` `TestPeer` | The whole Go modem against the C++ modem `dmodem-cpppeer`, in both directions (Go calls C++, C++ calls Go). The cases are each modulation, no compression on each side, and no V.42 on each side. Each side sends data and the test checks that the other side receives the same bytes. Both `CONNECT` lines must show the same protocol and compression |
| `cmd/dmodem-worker` | A Go caller against the Go worker over the media bus |

The C and C++ test tools are in `tools/` and build with CMake from a
D-Modem checkout:

| Tool | What it does |
| --- | --- |
| `golden` | Writes `testdata/golden.txt` from the C++ DSP blocks |
| `link-golden` | Writes `testdata/v42bis.txt` from the C++ V.42bis code |
| `dmodem-cpppeer` | The C++ modem (libdmodem) on raw samples. Standard input and output carry blocks of 160 samples (16 bit, little-endian). File descriptor 3 is the DTE socket. Standard error gets a `CONNECT` line and a `HANGUP` line. The `-i` option adds AT commands before the call |

To make the golden vectors again from a D-Modem checkout:

    scripts/golden.sh /path/to/D-Modem

`testdata/golden.src` records the D-Modem commit of the vectors.

To run the interop tests, build the C++ programs and give their paths.
A test that has no path is skipped:

    cmake -S tools -B build/tools -DDMODEM_SOURCE=/path/to/D-Modem
    cmake --build build/tools --target dmodem-dpbx-diag dmodem-cpppeer
    DMODEM_DPBX=$PWD/build/tools/dmodem/dpbx/dmodem-dpbx-diag \
    DMODEM_CPPPEER=$PWD/build/tools/dmodem-cpppeer go test ./internal/interop

## CI

- `ci.yml`: on a pull request, `scripts/test-affected.sh` runs `go vet`
  and the race tests only for the changed packages and the packages that
  import them. On main, it tests all packages. The shared workflow keeps
  the Go build and module caches. A cross job builds for Windows and
  macOS.
- `interop.yml`: builds the C++ programs from D-Modem's main branch
  with `tools/CMakeLists.txt` and runs `internal/interop`. The programs
  are cached by the D-Modem commit and the hash of `tools/`.
  On a pull request, it runs only when the modem path changes.

## Benchmarks

`go test -run='^$' -bench=. ./pump` runs one second of a call in data
mode, both sides, on a 4-core Intel Xeon at 2.3 GHz:

| Modulation | Time for 1 s, both sides | One call, share of one core | Allocations |
| --- | --- | --- | --- |
| V.21 | 0.83 ms | 0.04% | 0 |
| V.22 | 1.78 ms | 0.09% | 0 |
| V.22bis | 1.82 ms | 0.09% | 0 |

`go test -run='^$' -bench=. ./link ./link/compress` on the same
computer:

| Benchmark | Result |
| --- | --- |
| LAPM with V.42bis, 1 s of a 2400 bit/s link, both sides | 0.13 ms (0.013% of one core) |
| V.42bis encoder, English text | 62 MB/s |
| V.42bis decoder, English text | 100 MB/s |

The link layer does no allocations during a call (the allocations of
`BenchmarkLAPM` are in the test line). Its CPU profile shows these hot
spots: the HDLC receiver (`rxScan`, 32%), the HDLC transmitter
(`txFill`, 14% without V.42bis) and the V.42bis dictionary (`addChar`
and `decodeCompressed`, 24%).

The CPU profile of V.22bis shows these hot spots: the matched filter
(`dsp.DotSplit`, 25%), the rest of `rxSample` (17%), the oscillator
(`sincosCycles`, 9%) and the pulse shaping of the transmitter
(`LerpDotSplit`, 7%). The faster pumps of the later phases will need
work on these kernels first.
