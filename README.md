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

## What it does

- Modulations from Bell 103 to V.34, V.90 and V.92, in pure Go
- V.42, MNP, V.42bis, V.44 and zstd for error correction and compression
- Fax: class 1, class 2 and class 2.0, V.34 fax and T.38 fax over IP
- Voice mode, caller ID, text telephones, fixed-line SMS and Contact ID alarms
- `dmodem-worker`, the modem and fax machine for the calls of D-PBX
- Each feature is tested against the C++ modem in the two directions on each change

The port is in phases. Phases 1 to 4 are complete, and phases 5 and 6 have
started. [docs/status-details.md](docs/status-details.md) gives the status
of each phase.

## Quick start

Answer D-PBX calls with the Go modem, and send each caller to a BBS:

    go install github.com/D-Modem/dmodem-go/cmd/dmodem-worker@latest
    dmodem-worker -s /run/dpbx/bus.sock -tcp 127.0.0.1:2323

In the D-PBX configuration, send a number to `app.worker` with the
application `modem`:

    "_8XX": { "app": "app.worker", "args": ["modem"] }

## Documentation

- [Status](docs/status-details.md): the status of each phase of the port
- [DETAILS.md](DETAILS.md): the packages, the tests and the benchmarks
- [Documentation style](docs/STYLE.md): the rules for Simplified Technical English

## The D-Modem suite

| Repository | What it is |
| --- | --- |
| [D-Modem](https://github.com/D-Modem/D-Modem) | The open V.92 softmodem: dmodemd, libdmodem and the Asterisk, FreeSWITCH and ARI modules |
| [app](https://github.com/D-Modem/app) | The D-Modem app for Android and iOS: a dial-up modem on a SIP call |
| [gui](https://github.com/D-Modem/gui) | The D-Modem desktop app for Windows, macOS, Linux and Haiku, with the modem built in |
| [hardware](https://github.com/D-Modem/hardware) | pico-serial: RP2040 serial adapters and phone-line USB sticks |
| [login](https://github.com/D-Modem/login) | dmodem-login: the login, menu and LDAP provider for dial-up callers |
| [bbs](https://github.com/D-Modem/bbs) | A bulletin board for telnet, SSH, TN3270, TN5250 and modem callers |
| [pbx](https://github.com/D-Modem/pbx) | D-PBX: a telephone system for modems, fax, dial-up providers and bulletin boards |
| [brand](https://github.com/D-Modem/brand) | Logos, colours, type, the naming guide and the shared website theme |

## Licence

AGPL-3.0-only, or a commercial licence from the D-Modem Authors. Refer
to [LICENSING.md](LICENSING.md).
