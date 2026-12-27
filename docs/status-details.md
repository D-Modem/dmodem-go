<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# dmodem-go: the status of the port

This file gives the status of each phase of the port. For a summary, refer
to [README.md](../README.md). For the packages, the tests and the
benchmarks, refer to [DETAILS.md](../DETAILS.md).

The C++ modem is the reference. Each item below connects to the C++ modem
and moves data in the two directions, with the Go modem as the caller and
as the answerer. CI does these tests on each change.

## Phase 1: the first modulations (complete)

- V.22bis (2400 bit/s), V.22 and Bell 212A (1200 bit/s)
- V.21, Bell 103 (300 bit/s), V.23 and Bell 202
- Automode: an answerer that starts at V.22bis falls back to V.21 and Bell 103
- Basic AT commands (`ATA`, `ATD`, `ATH`, `ATO`, `+++`, S-registers, `+MS`)
- `dmodem-worker`, a worker for the `app.worker` application of D-PBX

## Phase 2: error correction and compression (complete)

- V.42 error correction (LAPM) with the detection phase
- MNP 2 to 4 error correction, and MNP 10 (rate shifts and the cellular mode)
- V.42bis, V.44, zstd, MNP 5 and MNP 7 data compression
- AT commands for error correction and compression (`\N`, `\V`, `%C`, `+ES`, `+DS`, `+DS44`, `+DSZ`)
- V.80 synchronous access (`+ES=6`, `+ESA`, `+ITF`)
- ETC for cellular calls, as the 3Com cards have it (S116, `AT&F5`, `AT&F6`, `+EF`)
- EBCDIC terminals (`+DEBC`). The modem finds them from the "AT" of each command line.
- The remote feature upgrade of a USRobotics Courier (`+X2UP`)
- Caller ID on the line (Bell 202, V.23 and DTMF) and from SIP (`+VCID`, `+VRID`)
- The voice mode (`+FCLASS=8` and the `#CLS=8` dialect): voice samples in 13 formats, tones, voice dial, the events of the line, and fax or data callers on a voice call
- The password security of ZyXEL with call back (`*G`, `*H`, `*V`), and the fax inactivity timer (`+FIT`)

The Go modem and the C++ modem agree on LAPM, MNP, V.42bis, V.44, zstd,
MNP 5, MNP 7 and MNP 10. With MNP 10, the two modems change the rate of a
call up or down together.

## Phase 3: V.32 and V.32bis (complete)

- V.32terbo and ZyX of ZyXEL (up to 19200 bit/s), V.32bis (4800 to 14400 bit/s) and V.32 (4800 and 9600 bit/s)
- The near and far echo cancellers, retrains and rate renegotiation
- `+MS=V32B` and `+MS=V32`, with rate limits
- V.wb, a wideband modem for a bare copper pair (about 148000 bit/s on a short pair)

The Go modem connects to the C++ modem at 14400 bit/s on a line with
noise. One V.32bis call uses about 0.3% of one processor core.

## Phase 4: fax (complete)

- The fax modulations V.27ter, V.29 and V.17
- The page coding T.4 and T.6
- The T.30 fax procedure with error correction, at all rates and in all codings
- Class 1, class 2 and class 2.0 AT commands for fax software, for example HylaFAX
- Class 6 for old ZyXEL fax programs
- Polling (to get a document from the other machine), in the two directions
- Adaptive answer (`+FAA=1`): the modem answers a call and checks if the caller is a fax machine or a data modem

In class 2, the modem runs the fax procedure itself.

## Phase 5: V.8 and V.34 (started)

- The V.34 data mode at up to 33600 bit/s, the same bit for bit as the C++ modem
- Full V.34 calls on a line with echo, with retrains, rate changes and the V.34 end of call
- The D-PBX worker answers with V.34 and falls back to slower modulations
- Half-duplex V.34 fax (T.30 Annex F) at up to 33600 bit/s. If the other machine has no V.34, the call continues at V.17 or slower.
- Fax over T.38 (fax over IP), also when packets are lost
- Colour and grey pages with error correction (JPEG, T.43, and T.44 with sharp text over a picture), and binary files
- A T.38 gateway between a fax machine on an audio call and a T.38 call
- The D-PBX worker as a fax machine: it receives faxes into TIFF files, and sends TIFF files with a header line on each page

## Phase 6: the other modes of the C++ modem (started)

Call progress:

- Detection of the busy tone, the answer tone and the tone for a number that the network cannot reach
- DTMF dial

Modulations before V.34:

- V.FC, the Rockwell modulation before V.34, at up to 26400 bit/s
- HST, the USRobotics modulation, at up to 16800 bit/s in one direction and 300 bit/s in the other. HST also starts as a USRobotics Courier starts it, with its own link.
- V.26 ter and V.26 bis at 2400 and 1200 bit/s
- V.29 FastPOS for point of sale terminals
- The 4-wire leased line (V.29, V.33, V.27ter, V.26, Bell 201 and Bell 208) with loop 3
- PEP of Telebit, between two D-Modems

PCM modems:

| Mode | Direction | Rates |
| --- | --- | --- |
| V.90 digital modem (server) on a D-PBX line | Go to analogue modem | Sends at up to 56000 bit/s, receives at up to 33600 bit/s |
| V.92 digital modem | Analogue modem to Go | Receives at up to 41333 bit/s (PCM upstream), with quick connect and modem on hold |
| V.90 and V.92 analogue modem (client) | Both | Receives at up to 56000 bit/s. With V.92, sends at up to 41333 bit/s, with the short phase 2, quick connect and modem on hold. |
| V.91, between two digital modems | Both | 62666 bit/s |
| K56flex, as each end | Both | Up to 56000 bit/s down |
| x2 of U.S. Robotics, as each end | Both | Also the symmetric form at 64000 bit/s |

Other modes:

- The loop tests of V.54 (AT&T and the +T test commands)
- A Contact ID alarm receiver or panel
- Fixed-line SMS, to send and to receive
- A text telephone: V.18 and the TTY, EDT, DTMF, V.21, V.23 and Bell 103 modes
- V.ARC/G.711, which carries data in the G.711 codewords of a SIP call at up to 60928 bit/s
- V.ARC/DMT, for a path that changes the codewords
- V.ARC/PCM locked, and V.ARC/QAM and V.ARC/PCM as waveforms
- The compression of V.ARC in all V.ARC modes
- V.cvm, the modem for calls through the speech codec of a mobile network
- V.61, which sends speech and data together on one call
- DSVD, which sends speech and data together on a V.34 call in digital form, with its own G.729 speech coder
- V.110 and the X.75, V.120 and PPP links on a clear 64 kbit/s channel, as on ISDN
- V.8 bis, which agrees on the mode before V.8
- The statistics of the last call (ATI6, ATI11 and ATI12), as the C++ modem shows them

A lost packet on VoIP gives a short silence in the received signal. In each
data and fax modulation, this silence now gives wrong data only for its own
length.

## Next

- The other V.92 parts of the analogue modem
- The other modes of the C++ modem
