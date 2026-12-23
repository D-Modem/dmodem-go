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
| `async` | Start-stop framing of bytes (8N1) | `core/modem.cpp` |
| `bus` | The messages of the D-PBX media bus, version 1 | `frontend/dpbx/bus.cpp` |
| `cmd/dmodem-worker` | The Go modem as a D-PBX worker | `frontend/dpbx/dmodem_dpbx.cpp` |
| `internal/interop` | The tests against the C++ modem | |

## How a call runs

1. The host calls `Modem.Answer` or `Modem.Dial`. The modem makes the
   first pump from the registry (`pump.New`).
2. The host calls `Modem.Process` (or `ProcessG711`) for each 20 ms
   frame. The modem gives the frame to the pump.
3. The pump gets the bits to send from the `async.Tx` queue and gives
   the received bits to `async.Rx`.
4. When the pump returns `Connect`, the modem sends a `Connect` event.
   When it returns `ChangeDP`, the modem makes the pump that
   `Runtime.Requested` names (the automode fallback).
5. When the pump returns `Error` (time limit or carrier loss), the
   modem sends a `Disconnect` event and goes to `Idle`.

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
| `internal/interop` `TestPeer` | The whole Go modem against the C++ modem `dmodem-cpppeer`, in each modulation, in both directions (Go calls C++, C++ calls Go). Each side sends a message and the test checks that the other side receives it |
| `cmd/dmodem-worker` | A Go caller against the Go worker over the media bus |

The C and C++ test tools are in `tools/` and build with CMake from a
D-Modem checkout:

| Tool | What it does |
| --- | --- |
| `golden` | Writes `testdata/golden.txt` from the C++ DSP blocks |
| `dmodem-cpppeer` | The C++ modem (libdmodem) on raw samples. Standard input and output carry blocks of 160 samples (16 bit, little-endian). File descriptor 3 is the DTE socket. Standard error gets a `CONNECT` line and a `HANGUP` line |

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

The CPU profile of V.22bis shows these hot spots: the matched filter
(`dsp.DotSplit`, 25%), the rest of `rxSample` (17%), the oscillator
(`sincosCycles`, 9%) and the pulse shaping of the transmitter
(`LerpDotSplit`, 7%). The faster pumps of the later phases will need
work on these kernels first.
