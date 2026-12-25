<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# dmodem-go

[![part of D-Modem suite](https://raw.githubusercontent.com/D-Modem/brand/main/badges/d-modem-suite.svg)](https://github.com/D-Modem)

dmodem-go is [D-Modem](https://github.com/D-Modem/D-Modem), the open
softmodem, written again in pure Go. It needs no C compiler and no
modem hardware. It connects to dial-up modems through a telephone call
that a PBX or a SIP stack gives it.

The main use is [D-PBX](https://github.com/D-Modem/pbx). D-PBX runs the
Go modem in its own process with `app.modem`, or in a separate process
with the `dmodem-worker` program on its media bus. The C++ modem stays
available for the standards that the Go port does not have yet.

## Status

The port is in phases. Phase 1 is complete:

- V.22bis (2400 bit/s), V.22 and Bell 212A (1200 bit/s)
- V.21, Bell 103 (300 bit/s), V.23 and Bell 202
- Automode: an answerer that starts at V.22bis falls back to V.21 and Bell 103
- Basic AT commands (`ATA`, `ATD`, `ATH`, `ATO`, `+++`, S-registers, `+MS`)
- `dmodem-worker`, a worker for D-PBX's `app.worker`

Each modulation connects to the C++ modem and moves data both ways,
with the Go modem as the caller and as the answerer. CI does these tests
on each change.

Phase 2 is complete:

- V.42 error correction (LAPM) with the detection phase
- MNP 2 to 4 error correction, and MNP 10 (rate shifts and the cellular mode)
- V.42bis, V.44, zstd, MNP 5 and MNP 7 data compression
- AT commands for error correction and compression (`\N`, `\V`, `%C`, `+ES`, `+DS`, `+DS44`, `+DSZ`)
- V.80 synchronous access (`+ES=6`, `+ESA`, `+ITF`), tested against the C++ modem
- ETC for cellular calls, as 3Com's cards have it (S116, `AT&F5`, `AT&F6`, `+EF`)
- EBCDIC terminals (`+DEBC`), found from the "AT" of each command line
- The remote feature upgrade of a USRobotics Courier (`+X2UP`)
- Caller ID on the line (Bell 202, V.23 and DTMF) and from SIP (`+VCID`, `+VRID`)
- The voice mode (`+FCLASS=8` and the `#CLS=8` dialect): voice samples in 13 formats, tones, voice dial, the events of the line, and fax or data callers found on a voice call
- ZyXEL's password security with call back (`*G`, `*H`, `*V`), and the fax inactivity timer (`+FIT`)

The Go modem and the C++ modem agree on LAPM, MNP, V.42bis, V.44, zstd, MNP 5,
MNP 7 and MNP 10 in both directions. With MNP 10 the two modems change the
rate of a call up or down together.

Phase 3 is complete:

- V.32terbo and ZyXEL's ZyX (up to 19200 bit/s), V.32bis (4800 to 14400 bit/s) and V.32 (4800 and 9600 bit/s)
- The near and far echo cancellers, retrains and rate renegotiation
- `+MS=V32B` and `+MS=V32`, with rate limits
- V.wb, a wideband modem for a bare copper pair (about 148000 bit/s on a short pair)

The Go modem connects to the C++ modem at 14400 bit/s in both
directions on a line with noise. One V.32bis call uses about 0.3% of
one processor core.

Phase 4, fax, is complete. The fax modulations (V.27ter, V.29 and
V.17) and the page coding (T.4 and T.6) are done and agree with the
C++ modem. The T.30 fax procedure, with error correction, sends pages
from the Go fax machine to the C++ fax machine and back, at all rates
and in all codings. Fax software (for example HylaFAX) can use the Go
modem with the class 1, class 2 or class 2.0 AT commands, and old
ZyXEL fax programs with class 6. In class 2
the modem runs the fax procedure itself; it sends pages to the C++ fax
machine and receives them from it. Polling (to get a document from the
other machine) works in both directions too. With adaptive answer
(`+FAA=1`), the modem answers a call and finds out if the caller is a
fax machine or a data modem.

Phase 5, V.8 and V.34, has started. The coding of the V.34 data mode
(up to 33600 bit/s) is done and agrees with the C++ modem bit for bit.
A whole V.34 call, at up to 33600 bit/s, works against the C++ modem
in both directions: on a line with echo, with retrains and rate
changes, and with the V.34 end of call. The D-PBX worker answers with
V.34 and falls back to slower modulations. The fax machine sends
pages on half-duplex V.34 (T.30 Annex F) at up to 33600 bit/s, to and
from the C++ fax machine. When the other machine has no V.34, the call
goes on at V.17 or slower. The fax machine also sends and receives
faxes over T.38 (fax over IP) with the C++ fax machine, also when
packets are lost. With error correction it sends and receives colour and grey pages (JPEG, T.43, and T.44 with the text sharp over a picture) and binary files, bit for bit as the C++ fax machine does. A T.38 gateway connects a fax machine on an audio
call to a T.38 call; it works with the C++ fax machines on both sides.
The D-PBX worker is also a fax machine: it receives faxes into TIFF
files, and sends TIFF files with a header line on each page.

Phase 6, the other modes of the C++ modem, has started. When the modem calls, it listens for a busy
tone, an answer tone and the tone that tells that a number cannot be
reached, and it can dial a number itself in DTMF. V.FC (the
Rockwell modulation before V.34, at up to 26400 bit/s) and HST (the
USRobotics modulation, at up to 16800 bit/s one way and 300 bit/s the
other) work against the C++ modem in both directions. HST also starts
as a USRobotics Courier starts it, with its own link. The Go modem is
the digital modem (the server) of V.90 on a D-PBX line: it sends at up
to 56000 bit/s and receives at up to 33600 bit/s from the C++ analogue
modem, in both directions. With V.92 it receives at up to 41333 bit/s
(PCM upstream), it answers the quick connect, and it can put the other
modem on hold, or be put on hold, and continue the call. The Go modem
can also be the analogue modem (the client) of V.90 and V.92: it
receives at up to 56000 bit/s from the C++ digital modem, and with V.92
sends at up to 41333 bit/s (PCM upstream), uses the short phase 2 and
the quick connect, and puts the call on hold. Two digital modems (Go and C++, or two Go
modems) connect with V.91 at 62666 bit/s both ways. The Go modem also has K56flex, the PCM
modem from before V.90, as each end: it connects with the C++ modem at
up to 56000 bit/s down. It also has x2, U.S. Robotics' PCM modem, as each end and in its symmetric form at 64000 bit/s. It runs V.54's loop tests with the C++ modem (AT&T and the +T test commands). It is also a Contact ID alarm receiver or panel, it sends and receives fixed-line SMS, and it is a text telephone (V.18 and the TTY, EDT, DTMF, V.21, V.23 and Bell 103 modes). It also has V.29 FastPOS for point of sale terminals, V.26 ter and V.26 bis at 2400 and 1200 bit/s, and the 4-wire leased line (V.29, V.33, V.27ter, V.26, Bell 201 and Bell 208) with loop 3, and Telebit's PEP between two D-Modems. It has V.ARC/G.711, which carries data in the G.711 codewords of a SIP call at up to 60928 bit/s, V.ARC/DMT, which it uses when the path changes the codewords, V.ARC/PCM locked, and V.ARC/QAM and V.ARC/PCM as waveforms, all with V.ARC's compression and with the C++ modem in both directions. It has V.cvm, the modem for calls through the speech codec of a mobile network, and V.61, which sends speech and data together on one call, both with the C++ modem in both directions. It has DSVD, which sends speech and data together on a V.34 call in digital form, with its own G.729 speech coder, with the C++ modem in both directions. On an ISDN-style clear 64 kbit/s channel it runs V.110 and the X.75, V.120 and PPP links, with the C++ modem in both directions. It can start a data call with V.8 bis, which agrees on the mode before V.8. It shows the statistics of the last call (ATI6, ATI11 and ATI12) as the C++ modem does. A lost packet over VoIP (a
short silence in the received signal) now gives wrong data only for its
own length, in each data and fax modulation. After that: the other V.92
parts of the analogue modem, and the other modes.

## Quick start

Answer D-PBX calls with the Go modem, and send each caller to a BBS:

    go install github.com/D-Modem/dmodem-go/cmd/dmodem-worker@latest
    dmodem-worker -s /run/dpbx/bus.sock -tcp 127.0.0.1:2323

In the D-PBX configuration, send a number to `app.worker` with the
application `modem`:

    "_8XX": { "app": "app.worker", "args": ["modem"] }

## More information

- [DETAILS.md](DETAILS.md): the packages, the tests and the benchmarks

## Licence

AGPL-3.0-only, or a commercial licence from the D-Modem Authors. Refer
to [LICENSING.md](LICENSING.md).
