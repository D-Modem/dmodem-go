<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# dmodem-go: technical details

This file is for the people who change the code. For a summary, refer to
[README.md](README.md).

## Packages

| Package | Contents | C++ source |
| --- | --- | --- |
| `dmodem` (root) | `Modem`: one line. Samples in and out, data in and out, call control, events | `core/modem.cpp` |
| `at` | `Terminal`: the AT command interpreter on a `Modem` | `core/at.cpp` |
| `pump` | The `Pump` interface, the registry, `Base`, and the pumps: FSK (V.21, V.23, Bell 103, Bell 202), V.22 (V.22, V.22bis, Bell 212A), V.32 (V.32, V.32bis), V.8 and V.34 (phases 2 to 4 and the data mode), V.FC (its start-up), HST, V.26 ter, V.26 bis, PEP, V.cvm, V.61, V.ARC (V.ARC/G.711, DMT, PCM locked, QAM and the PCM waveform), Contact ID, fixed-line SMS, the text telephones (V.18) | `dsp/modem_dp.h`, `dsp/pump.h`, `dsp/qam_rx_core.h`, `dsp/dp_fsk.cpp`, `dsp/dp_v22.cpp`, `dsp/dp_v32.cpp`, `dsp/dp_v34.cpp`, `dsp/dp_vfc.cpp`, `dsp/dp_hst.cpp`, `dsp/dp_v26.cpp`, `dsp/dp_v26bis.cpp`, `dsp/dp_pep.cpp`, `dsp/dp_vcvm.cpp`, `dsp/dp_varc.cpp`, `dsp/dp_v61.cpp`, `dsp/v61_audio.cpp`, `dsp/dp_contactid.cpp`, `dsp/dp_sms.cpp`, `dsp/dp_text.cpp` |
| `dsp` | Complex numbers, oscillator, biquads, Goertzel, power meters, circuit 109, RRC pulse, the scramblers, the QAM transmitter and receiver, the trellis encoder, the Viterbi decoder, the echo canceller, the V.34 echo canceller (a near and a far part), the tone tracker, the V.32bis constellations, the complex vector kernels, the 8000 Hz to 9600 Hz resampler, the DTMF generator and detector, the detectors of the call progress tones and of the calling tones, the multicarrier parts (a complex FFT, a band-limited interpolator, a history of samples) | `dsp/dsp_util.cpp`, `dsp/vwb.cpp` (VwbFft, VwbInterp, VwbHistory), `dsp/dsp.h`, `dsp/qam.cpp`, `dsp/qam_tables.cpp`, `dsp/dsp_kernels_impl.h`, `dsp/dsp.h` (Resampler), `dsp/v34_echo.h` and `dsp/dp_v34.cpp` (V34Echo) |
| `fax` | The fax modulations: V.21 channel 2, V.27ter (2400 and 4800 bit/s), V.29 (4800 to 9600 bit/s) and V.17 (7200 to 14400 bit/s, long and short train). The V.29 FastPOS pump and the pumps of the 4-wire leased line (`pumpCore` has what they share) | `dsp/fax_modems.cpp`, `dsp/dp_v29fp.cpp`, `dsp/dp_4wire.cpp` |
| `fax` (T.30) | The T.30 fax machine: phases A to E, DIS, DCS, TCF, the page, the post-page commands, and ECM with PPS, PPR, CTC and EOR. HDLC framing for V.21 and ECM | `dsp/t30.cpp`, `dsp/fax_hdlc.h` |
| `fax` (class 1) | `Class1`: the T.31 class 1 engine, which gives the fax modulations and HDLC to fax software on the DTE, on the audio or on T.38 | `dsp/fax_class1.cpp` |
| `fax` (class 2) | `Class2`: the T.32 class 2 and class 2.0 engine. The modem runs T.30 and the DTE gives and takes the pages. T.30's host mode (`t30host.go`) waits for the DTE between the steps of the call | `dsp/fax_class2.cpp`, `dsp/t30.cpp` (host mode) |
| `t38` | T.38 (fax over IP): the IFP packets in the encodings of 1998 and 2002, UDPTL with redundancy or the parity FEC of Annex C, TPKT on TCP, RTP, and the SDP values of rate management and UDP error recovery | `dsp/t38.cpp`, `dsp/t38.h` |
| `fax` (T.38) | The T.30 fax machine as a T.38 terminal: IFP packets in place of the modulations | `dsp/t30.cpp` (T.38 part) |
| `fax` (gateway) | The T.38 gateway: a fax machine on the audio of one call leg, a T.38 end on the other | `dsp/t38_gateway.cpp` |
| `fax/t4` | Fax pages and their coding: T.4 MH and MR, T.6 MMR, the uncompressed mode, a receiver bit by bit with EOLs, MMR rows for T.88, and the header line of a sent page | `dsp/t4.cpp`, `dsp/fax_header.cpp` |
| `fax/tiff` | TIFF class F files: written in MH (colour and grey pages as their samples), read in any fax coding or as 8-bit samples | `dsp/tiff.cpp` |
| `fax` (files) | `FileFax`: a fax machine that sends TIFF files or receives into a TIFF file, as the `dmodem_fax` API of the C++ modem | `frontend/dmodemd/dmodem_fax.cpp` |
| `fax/jbig` | T.82 (JBIG1) bi-level images as T.85 uses them for fax pages, with more bit-planes for T.43 and progressive coding | `dsp/jbig.cpp` |
| `fax/t42` | T.42 colour and grey JPEG (T.81 baseline and 12-bit sequential), with CIELAB, sYCC and the G3FAX segments | `dsp/jpeg.cpp` |
| `fax/t43` | T.43 lossless colour, grey and palette images in JBIG bit-planes | `dsp/t43.cpp` |
| `fax/t434` | T.434 binary file transfer: the BINARY-DATA message of files and their attributes | `dsp/t434.cpp` |
| `fax/t44` | T.44 mixed raster content (MRC) modes 1 to 3: text sharp in a mask over JPEG image layers, and MRCbw | `dsp/t44.cpp` |
| `fax/jbig2` | T.88 JBIG2: all segment types, Huffman and arithmetic coding, refinement, halftone, the colour extension; the encoder (symbol coding, lossy matching, refinement, halftone areas, colour, shared dictionaries) and a recoder | `dsp/jbig2.cpp` |
| `fax/t45` | T.45 run-length colour encoding, for the colour tags of T.44 | `dsp/t45.cpp` |
| `v34` | The V.34 data mode: the rate tables, the shell mapper, the 16, 32 and 64 state 4D trellis codes, the Viterbi decoder, superframe sync, the precoder, the non-linear encoder, the auxiliary channel, the MP frames; and V.FC's data mode. The PCM transmitter of the V.90 digital modem. The V.91 modem (`V91`). K56flex's data mode encoder and decoder, the digital modem's training and the analogue modem's PCM receiver (`K56Enc`, `K56Dec`, `K56Train`, `K56Rx`). Phase 2's INFO frames and the line probing: L1 and L2, and the analysis of the remote's L2. The primary channel's transmitter (S, PP, TRN, J, MP, E, pre-emphasis) and receiver (training of the equalizer, timing, the precoder's design) | `dsp/v34_tables.cpp`, `dsp/v34_data.cpp`, `dsp/vfc_data.cpp`, `dsp/v34.h`, `dsp/v34_modem.cpp`, `dsp/dp_v34.cpp` (INFO, probing), `dsp/v90.cpp`, `dsp/v91.cpp`, `dsp/k56flex*.cpp` |
| `pep` | Telebit's PEP: the ensemble of 511 carriers, the start-up, Hughes-Hartogs's allocation, the packets with selective retransmission, and the turns (micro turns too) | `dsp/pep.cpp`, `dsp/pep.h` |
| `vcvm` | V.cvm, the modem for calls through the speech codec of a mobile network: the comb and parametric signal sets, the message mode, the probing, the start-up, the data mode, the renegotiations and the retrains | `dsp/vcvm*.cpp`, `dsp/vcvm*.h` |
| `vwb` | V.wb, the DMT modem for a bare copper pair at 48000 to 192000 Hz: the start-up, the bit loading, QAM up to 12 bits a tone, the pilot clock recovery, Reed-Solomon codewords and retrains | `dsp/dp_vwb.cpp` |
| `rs` | The Reed-Solomon code RS(n,k) over GF(256), with errors and erasures, that the data modes of V.cvm and V.ARC use | `dsp/rs.cpp`, `dsp/rs.h` |
| `varc` | V.ARC: its block in V.8, the capabilities and the agreement, the handshake (DBPSK, HDLC, CL, MS, ACK, the probe tones), the framing layer, the link layer (the tables, the selective repeat, the recovery, the level control) and the direct modes V.ARC/G.711 and V.ARC/L16, V.ARC/DMT, V.ARC/PCM locked, the single-carrier modes (QAM and the PCM waveform, with the trellis code and the low-density code), the pace and fit wrappers, and the compression | `dsp/varc.cpp`, `dsp/varc_hello.cpp`, `dsp/varc_dmt.cpp`, `dsp/varc_locked.cpp`, `dsp/varc_sc.cpp`, `dsp/varc_trellis.cpp`, `dsp/varc_ldpc.cpp`, `dsp/varc_pace.cpp`, `dsp/varc_lz.cpp`, `dsp/varc_squeeze.cpp` |
| `v54` | V.54's loop tests (loop 2 with V.54's patterns) and V.52's self-test pattern, at the bit level between the link and the pump | `core/v54.h`, `core/v54.cpp` |
| `sms` | The transfer layer of short messages (3GPP TS 23.040): SMS-SUBMIT, SMS-DELIVER, their reports, the GSM 7-bit alphabet and UCS2 | `dsp/sms_pdu.cpp` |
| `g711` | mu-law and A-law, by table look-up | `dsp/g711.h` |
| `voice` | The voice mode: the sample formats of `+VSM` (8-bit linear, mu-law, A-law, 16-bit linear, IMA ADPCM, G.726 at 32 kbit/s and the ADPCM of ZyXEL with 2, 3 and 4 bits), and the engine (the streams with `<DLE>` shielding, the tones of `+VTS`, the events of the line, Type II caller ID) | `dsp/voice_codec.h`, `dsp/dsp_glue.cpp` (Voice) |
| `cid` | The caller ID receiver (Bell 202 and V.23 FSK, DTMF), the messages (SDMF and MDMF) and their reports, and the FSK signal of a sender | `dsp/dsp_glue.cpp` (CallerId), `core/modem.cpp` (caller_id) |
| `g729` | G.729 Annex A, the 8 kbit/s speech coder of DSVD, with the silence compression of Annex B | `link/g729a*.cpp`, `link/g729b.cpp`, `link/g729_ops.h` |
| `link` | The link layer between the pump and the DTE: start-stop characters, HDLC framing, the V.42 detection phase, V.42 LAPM, MNP 2 to 4, MNP 10, the link of HST, the multiplexer of V.76 for DSVD, the synchronous access mode of V.80, and the remote feature upgrade of the Courier | `link/link.cpp`, `link/hdlc.cpp`, `link/lapm.cpp`, `link/mnp.cpp`, `link/mnp10.cpp`, `link/hst_link.cpp`, `link/v76.cpp`, `link/v80.cpp`, `link/usr_feature.cpp` |
| `link/h245` | The H.245 messages of V.75 that open and close the channels of DSVD (aligned PER) | `link/h245.cpp` |
| `ebcdic` | The EBCDIC code pages of `+DEBC`, and how the "AT" of a command line tells EBCDIC from ASCII | `core/ebcdic.h`, `core/ebcdic_tables.h` |
| `link/compress` | V.42bis, V.44, zstd, MNP 5, MNP 7 and Hayes ADC data compression, and the preset dictionaries of V.cvm | `link/v42bis.cpp`, `link/v44.cpp`, `link/zstd_codec.cpp`, `link/zstd_dict.cpp`, `link/v44_preset.cpp`, `link/mnp5.cpp`, `link/mnp7.cpp`, `link/hayes_adc.cpp` |
| `async` | Start-stop framing of bytes (8N1). The modem uses `link` now; `async` stays for other users | `core/modem.cpp` |
| `country` | The countries: their T.35 codes and parameters, the tones of their networks, and their national rules (the repeated call attempts, the times on hook) | `core/modem_homolog.h`, `core/homolog_data.cpp`, `core/national.cpp`, `dsp/tones.cpp` |
| `q850` | The Q.850 cause values: their texts, and the values of SIP's status codes and Reason headers | `core/q850.cpp` |
| `bus` | The messages of the D-PBX media bus, version 1 | `frontend/dpbx/bus.cpp` |
| `cmd/dmodem-worker` | The Go modem as a D-PBX worker | `frontend/dpbx/dmodem_dpbx.cpp` |
| `internal/interop` | The tests against the C++ modem | |
| `internal/hooks` | The switches of the parts of the port that are not complete, for the tests | |

## How a call runs

1. The host calls `Modem.Answer` or `Modem.Dial`. The modem makes the
   first pump from the registry (`pump.New`). A data caller starts with
   call progress (see below); its answer tone starts the pump of the
   modulation.
2. The host calls `Modem.Process` (or `ProcessG711`) for each 20 ms
   frame. The modem gives the frame to the pump.
3. The pump gets the bits to send from the `link.Link` and gives the
   received bits to it.
4. When the pump returns `Connect`, the modem starts the link. The link
   does the V.42 detection phase and, if the other modem agrees, LAPM
   with XID and V.42bis. Else it tries MNP, else it sends plain
   characters. When the link is up, the modem sends a
   `Connect` event with the protocol and the compression. When the
   pump returns `ChangeDP`, the modem makes the pump that
   `Runtime.Requested` names (the automode fallback).
5. When the pump returns `Error` (time limit or carrier loss), the
   modem sends a `Disconnect` event and goes to `Idle`.

### Call progress

`pump/callprog.go` is a port of `dsp/dp_callprog.cpp`, and `dial.go`
connects it to the modem. It runs on the calling side of a data call,
from off hook to the answer tone. A leased line and the 4-wire pumps
do not use it.

- On an analogue line (`DialSettings.Analog`), the modem dials the
  number in DTMF. With `ATX2` and `ATX4` it first waits for a dial tone
  for S6 seconds, else `NO DIALTONE`. The others dial after 2.7 s. In
  the dial string, `,` pauses for S8 seconds, `W` waits for a dial tone
  and `@` waits for 5 s of quiet after a ring. S11 sets the length of
  each digit.
- On a line that the network dials (D-PBX and SIP, the default), the
  modem does not dial and does not wait for a dial tone. It sends the
  `EvDial` event: its text is the digits up to the `;`, without the
  dial modifiers (`T`, `P`, `W`, the pauses and the separators). The
  host makes the call, and gives the samples of the line to `Process`
  when the call is up. If the network cannot make the call, the host
  calls `Modem.DialFailed` with `pump.Busy` (`BUSY`), `pump.NoAnswer`
  (`NO ANSWER`), `pump.NoDialtone` (`NO DIALTONE`), or another status
  (`NO CARRIER`). After a `;`, `ATD` sends `EvDial` again with the new
  digits.
- Then it waits for 300 ms of an answer tone: 2100 Hz, 2225 Hz or the
  unscrambled ones of V.22. It puts the tone in `Runtime.AnswerTone`
  and hands the call to the pump of the modulation.
- With `ATX3` and `ATX4` (the default), four cycles of a busy tone (on
  and off of 0.2 to 0.8 s) give `BUSY`.
- The special information tone (950, 1400 and 1800 Hz) gives
  `NO CARRIER`.
- No answer tone in S7 seconds gives `NO ANSWER`.
- At a `;` the modem gives `OK` and holds the line. `ATD` dials more.
  `ATA` answers on the line.
- The pumps that listen for the answer themselves get the call when
  the dialling ends: the text telephones, Contact ID, SMS, K56flex, PEP
  and V.29 FastPOS.

These parts of the C++ pump are not in Go: pulse dialling, the calling
tones of ETC and FastPOS, and the CNG of a fax call. The Go modem has no
hook to break, so it dials in DTMF, as the C++ pump does on such a line.
The fax engine sends its own CNG.

### Countries and national rules

The modem has a country (`Modem.SetCountry`, `country.ByCode`,
`country.ByName`). The USA is the country at the start. The table has
72 countries with their T.35 codes and parameters, as the C++ modem
has them. A name of the ITU's list of tones (192 countries) that has no
parameters gives the parameters of the USA with that country's tones
(`ALBANIA (USA line)`).

- **Call progress.** An on or off of the country's busy or congestion
  tone, within 15 % or 80 ms, is a part of a busy tone. A country with
  no such tones uses the bounds of its parameters, two blocks wider. A
  country with neither uses 0.2 to 0.8 s. The parameters also give the
  cycles of a busy tone and the calling tone.
- **S8 and S24.** The country gives the pause of a `,` and the hook
  flash. `ATZ`, `AT&F` and `+GCI=` set them.
- **The repeated call attempts.** A call to a number can be
  unsuccessful. A call that the DTE stopped is not counted. After such a
  call, a new call to the number gives `DELAYED` (24) until the
  country's time has passed. After the country's highest number of
  attempts, it gives `BLACKLISTED` (32). With `ATX0` to `ATX3` the
  result is `ERROR`. A successful call, or the end of the country's
  series, clears the number. `AT*D` lists the delayed numbers, and
  `AT*B` and `AT%B` the blacklisted ones. The modem keeps 20 numbers.
- **The time on hook.** A dial after too short a time on hook waits for
  the rest of the country's time. A character from the DTE stops it.
- **S7, S11 and S0.** The country's most time to wait for the answer
  limits S7, and its least DTMF time limits S11. The auto answer waits
  for the country's least time from the first ring: a later `RING`
  answers.
- The times are the times of the line, which `Process` counts.

| Command | Function |
| --- | --- |
| `+GCI?` | The country's T.35 code in hexadecimal (`+GCI:B5`) |
| `+GCI=?` | The codes of all countries |
| `+GCI=<hex>` | Sets the country |
| `+CEER` | The Q.850 cause of the end of the last call and its text (`+CEER: 17 User busy`). `Modem.SetLineCause` gives the cause that the host has from the network (`q850.FromSIP`, `q850.FromReason`), which comes first. `=?` gives `OK` only |
| `ATI7` | The country's name |

### V.8 bis

Package `v8bis` is a port of the messages of `dsp/v8bis.cpp`, and
`pump/v8bis.go` and `pump/v8bisline.go` are ports of
`dsp/dp_v8bis.cpp` and of the signals of `dsp/v8bis.cpp`. With
`AT+A8E=1,1,0,1` (`Registers.V8bis`), a data call in V.34, V.90, V.91,
V.92, K56flex or x2 starts with V.8 bis, then V.8. It does not run on a
leased line, a relayed call or a clear channel.

- The answerer sends MRe after 400 ms of silence. To the CRd of the
  caller it sends its CL, takes the MS and sends ACK(1). Then it starts
  V.8 with ANSam.
- The call progress of the caller listens for the initiating signals.
  To MRe or CRe the caller sends CRd and takes the CL. It then sends an
  MS with the data mode, the best modulation of both, and V.42 and V.42
  bis where both have them. At ACK(1), or at ANSam, it goes on to V.8.
- Nothing heard, a NAK, an invalid frame (NAK(1) back) or a message out
  of turn gives V.8 without V.8 bis.
- With `AT+ASVD=1` (`Registers.ASVD`) the CL and the MS also offer
  V.61's ASVD, and the caller chooses it when both ends have it. ASVD
  has no V.8: after ACK(1) both ends go on to the start-up of V.61 (see
  "V.61").
- With `AT+DSVD=1` (`Registers.DSVD`) the CL and the MS also offer
  V.70's DSVD (V.70 and V.76 on V.34 or V.32 bis). The caller chooses it
  before ASVD when both ends have it. V.8 follows as for data. When the
  pump connects, the link is the multiplexer of V.76 (see "DSVD").
- With V.ARC offered (`+MS=VARC`, `VARCQ`, `VARCP` or `+VARCBIS`), the
  CL has BinModem's V.ARC block in its non-standard field. The CL of
  the far end can have it too. Then the caller's MS selects V.ARC (the
  data mode, transparent, the block and no modulation). V.8 and the
  V.ARC handshake follow. An answerer that does not offer V.ARC refuses
  it with NAK(3).
- With `+A8E=6` (calling) or `+A8E=,5` (answering), the V.8 session
  gives V.251's reports before `CONNECT`. The caller gives `+A8A:1`,
  `+A8M:<JM>` and `+A8J:1`. The answerer gives `+A8M:<CM>` and `+A8J:1`.
  The octets are in hexadecimal, the call function first. There are no
  reports when V.8 did not complete.

### Relayed calls

`pump/relay.go` is a port of `dsp/dp_relay.cpp`. It is for V.150.1's
modem relay: the gateway of the far end ends the modulation, and the
host carries the octets of the call over IP (for example SPRT on a SIP
line). When `Config.Relay` is set, a data call runs the relay pump,
whatever the modulation. The answerer starts it at once. The caller
starts it after call progress hears the answer tone that the gateway
sends.

- The pump sends silence and waits for the relay to come up
  (`RelayLine.State`). Then it connects at the rates of the relay.
- In each block it moves as many characters each way as those rates
  permit. The characters of the DTE wait while the host has no room.
- The call has no error correction: plain characters, as in the C++
  modem.
- No relay within S7, or the end of the relay, ends the call with
  `NO CARRIER`.

### The clear channel and V.110

`pump/clear.go` is a port of `dsp/dp_clear.cpp`, and package `v110` is
a port of `dsp/v110.cpp`. A clear channel is a 64 kbit/s digital
channel with no modulation: the unrestricted digital bearer of an ISDN
B-channel, a SIP call in CLEARMODE (RFC 4040), or a data call of a PBX.
A data call uses it with `+MS=CLEAR` (or `+MS=64`), or when the host
sets `Config.ClearLine`. It has no call progress and no adaptive
answer.

- Each octet of the line carries 8 bits of the link each way, the
  first bit the most significant. Use an A-law line: mu-law has one
  sample for both of its zeros, so 0xFF arrives for 0x7F.
- At 64 kbit/s each end sends HDLC flags until it hears 32 flags of the
  far end in a row. Then it sends 64 more flags, 64 octets of ones, and
  the data. A far end that sends other data after its flags (other ISDN
  equipment) is taken from there.
- `+CBST=<speed>` sets a V.110 user rate (300 to 56000 bit/s). The
  frames carry it at an intermediate rate of 8, 16, 32 or 64 kbit/s. An
  answerer with no rate of its own looks for frames at each intermediate
  rate. It takes the rate from the E bits of the first frames that it
  finds. 56000 bit/s has no frames.
- V.110 ends as 7.1.4/V.110 tells: S OFF, X ON and the D bits 0, until
  the far end answers. 3 s out of frame sync also ends the call.

### The link layers of an ISDN B-channel

`link/lapb.go` is a port of `link/lapb.cpp`, and `link/pppsync.go` is a
port of `link/ppp_sync.cpp`. On a clear channel, `+B2` (or
`Registers.B2`) selects the link layer, with the B2 protocol numbers of
CAPI:

| `+B2` | `link.B2` | Link layer |
|---|---|---|
| 0 (the default of the AT commands) | `B2X75` | X.75 SLP (LAPB) |
| 5 | `B2PPP` | PPP in synchronous HDLC |
| 7 | `B2Modem` (the zero value of `Registers`) | The link of the modem: V.42, MNP or plain characters |
| 9 | `B2V120` | V.120 |

- X.75 uses modulo 8 with SABM, a window of 7 frames and REJ recovery.
  T1 is 1 s, counted in transmitted bits, and N2 is 4 tries. The calling
  end sends its commands at address B (0x01) and the SABM. The called
  end sends its commands at address A (0x03), and sends its own SABM if
  no SABM comes in 4 T1. An error that a retransmission cannot correct
  gives an FRMR.
- V.120 uses the same procedures modulo 128 with SABME, logical link
  256 and the terminal adaption header 0x83.
- PPP sends each frame of the DTE (asynchronous framing, RFC 1662) as
  one synchronous HDLC frame. It gives each frame of the line to the DTE
  in the asynchronous framing again. The link is up at once.
- Asynchronous V.110 (`+CBST=<speed>,0`) always uses the link of the
  modem. Synchronous V.110 (`+CBST=<speed>,1`) uses the link of `+B2`.
- CONNECT shows `X.75`, `V.120` or `PPP` as the protocol. A DISC of
  the remote ends the call 40 ms later, after our UA.
- `S102` (`Registers.ZDES`) and `ATCK<key>` (`Registers.ZKey`) give the
  encryption of a ZyXEL Elite 2864I on X.75 and V.120. The code is in
  `link/zcrypt.go` and `link/lapbzdes.go`. These are ports of
  `link/zcrypt.cpp` and the XID part of `link/lapb.cpp`. S102 bit 0
  offers DES, and bit 1 offers triple DES. Bit 2 uses the ATCK key with
  no PKDS key exchange. Bit 3 releases the link when the remote does not
  agree. When the link is up, each end sends an XID frame with its
  options and its PKDS value. It holds its I frames until the options of
  the remote come. The information of each I frame then goes in 64-bit
  CFB.

### The statistics of a call

`Modem.CallStats` gives the lines of `ATI11` (and `ATI6`), and
`Modem.PEPStats` the lines of `ATI12`, as the C++ modem prints them. The
statistics are of the last call, or of the call that runs now. Before
the first call, the lines are `No Previous Call` and `No PEP Call`.

- The modem keeps the start, the connection and the end of the call. It
  also keeps the rates at the connection and at the end, and the
  received and transmitted power in data mode.
- At the end of the call, the modem keeps the statistics of the pump
  (`pump.StatsReporter`). `pump.Base` gives the SNR, the symbol rate and
  the carrier of each direction, and the retrains and the rate
  renegotiations that each side asked for. The V.34 pump adds the coding
  of each direction (trellis code, non-linear encoder, precoder,
  shaping) and the round trip delay. It also adds the law of a PCM call
  and the modulation that came up (V.90, V.92, V.91, K56flex or x2). It
  adds the levels of the near echo and the far echo that its echo
  canceller takes away. It adds the delay of the far echo (the largest
  tap of the far part) and the normalized mean squared error. It adds
  V.34's INFO bits and the temporary carrier losses in data (20 ms or
  more). Last, it adds the digital loss and the robbed bits that the DIL
  of V.90's analogue modem found. The QAM pumps (V.22, V.26, V.32, V.61,
  V.FC, HST and V.34) add the carrier offset and the timing offset of
  their receiver. The PEP pump adds its line rates, its packets and its
  micro turns. It also adds the bits and the noise of each carrier, its
  round trip delay and the clock of the far side.
- The link gives the characters and the frames of each direction.
- The cause of the end is the first that the modem finds of these:
  - our hang-up (`Hangup`, or `HangupCause` with the cause that the
    host gives, for example `CauseLineDropped`)
  - the release of the remote's link (a protocol failure when the
    remote did not answer our polls)
  - the results of call progress
  - a carrier loss in data mode
  - a handshake that failed.

`Modem.RockwellStats` gives the lines of `AT&V1`: the same call as
Rockwell's controllers report it, each label padded with dots to 28
columns. The rates are in thirds of 8000 bit/s (50667). `Line QUALITY`
is the normalized mean squared error (128 at the square of the minimum
distance of the points). `N/A` is a value that the modem does not
measure (the state numbers of the DSP, its EQM sum, the rate drop).

`Modem.UnimodemDiag` gives the lines of `AT#UD`, as Microsoft's Unimodem
Diagnostics Command Reference Specification (version 1.0) has them: a
line `DIAG <2A4D3263 key=value>` for each key, in hexadecimal. V.58's
codes give the modulation, the error correction, the compression and
the cause of the end. The modem keeps the rates of each direction (16
at most) for the highest rates of `AT&V1`. `ATZ` (`Modem.Reset`) ends a
call and clears the log; after a call that `ATZ` ended, `AT#UD` gives
`60=52`.

### The objects of V.59 (+TMO)

`Modem.TMO` runs `+TMO` (V.250 6.9). It gives V.59's managed objects of
the last call (`v59.go`), as the C++ modem does. Each object has a name
and a tag of four hexadecimal digits. The two high digits are its
high-level object (`V90Diag` 09, `CnxDiag` 2C). The objects 40 to 5F
of a modulation are its common objects (`txDataHistory` 4C: 094C for
V.90, 0C4C for V.34). The objects stay from the start of a call to the
start of the next one, and `ATZ` clears them. An object that does not
apply to the last call is `NULL`.

| Form | Lines |
| --- | --- |
| `+TMO` | The last `+TMO` again (`ERROR` when there was none) |
| `+TMO<level>[N]=?` | The objects as tags (`N`: as names): 0 all, 1 the high-level ones, 2 the mid-level ones, 3 the low-level ones (`initialTxPower`, `txPower`). 4 gives `+TMO: (0,1)` |
| `+TMO<tag>` | Four digits: the object. Two digits: each object of the high-level object. `ALL` after it gives the same |
| `+TMO<name>[ALL]` | An object by its name, or each object of a high-level object (`V90Diag`, or `V90`) |
| `+TMO<high><name>` | The object of that high-level object |

Each object is a line `<tag>{<value>}` or `<name>{<value>}`, as the
request named it. A common object that has only its name is that of
the last call's modulation. The blanks of the command are ignored.

- The values are as V.59 6.2 has them: numbers in decimal, levels with
  their unit (`-14.8dBm0`, `37ms`), `TRUE` and `FALSE`, the codes of
  V.59's tables, octets in hexadecimal separated by `;`, and a BIT
  STRING as the hexadecimal number of its bits.
- The AT terminal gives the settings that the objects show
  (`DiagEnv`): `\N`, `%C`, `+DS`, `+DS44`, `+ES`, `+MS`, `+PCW`, `+PMH`,
  `&H`, `+ICF` and `+IPR`.
- `initialTxPower` is the transmit level in the first second of the
  data mode.
- The pump does not keep V.92's quick connect and holds. Thus
  `sP1Enable`, `lastCallSP1`, `lastMOHaction`, `mOHTimeout` and
  `lastMOHduration` are `NULL`.
- The modem keeps all that the DTE sends: `txErrors` of `DTEDCE` is 0.

### The D-PBX worker

`dmodem-worker` answers each call with V.8 and V.34, with automode on.
Thus a V.34 caller connects at up to 33600 bit/s, and a slower caller
connects with V.32bis, V.22bis or a slower modulation. The argument
after `modem` in the route sets the fastest modulation, with its `+MS`
name (`V34`, `VFC`, `V32B`, `V32`, `V22B`, `V22`, `V21`, `B103`, `B212`), for
example `"args": ["modem", "V22B"]`.

The worker is also a fax machine, as `dmodem-dpbx` is. The application
`fax` answers as a fax machine and receives into a new TIFF file
`<date>-<time>-<caller>-call<id>.tif` in the `-faxdir` folder. The
application `faxsend` sends the TIFF file that its argument names
(several files with `&` between them, the pages of each in turn) on a
call that D-PBX made. With `-header`, each sent black and white page
has a header line: the date, the text of `-header`, the number of
`-ident` and the page number. `-maxbps` and `-noecm` set the fastest
rate and turn off error correction. `-c` sets the country of the
modems (a name of `+GCI=?` or of the ITU's list of tones; the default
is `USA`). Each phase of the fax goes to
D-PBX as a Progress event (`FAX <phase>`). The result goes as a
Statistics event: `fax=1 [send=1] result=<code> pages= rate=
resolution= ecm= remote= file=`. The call then ends with `FAX`, or
`FAX <code>` when the document did not go through. Without `-tcp` or
`-exec`, the worker serves only `fax` and `faxsend`.

## Link layer

The `link` package is a port of the C++ link layer.

| Part | File | Notes |
| --- | --- | --- |
| Bit queue, FCS-16 and FCS-32 | `bits.go` | Tables as in `include/dm_fcs.h` |
| Start-stop characters | `async.go` | Used when the other modem has no error correction |
| HDLC framing | `hdlc.go` | Flags, zero-bit insertion, FCS, aborts |
| V.80 synchronous access | `v80.go` | The transparent and framed sub-modes; see "The synchronous access mode of V.80" |
| V.42 detection | `detect.go` | ODP and ADP (8.10/V.42). The answerer waits 3 × T400, as the C++ modem does when MNP is on. An answerer that can take MNP starts it on SYN DLE STX |
| LAPM | `lapm.go` | SABME, I, RR, RNR, REJ, SREJ, XID, DISC, DM, FRMR; windows up to 15 frames; XID with the V.42bis and V.44 parameters and the 32-bit FCS |
| MNP 2 to 4 | `mnp.go` | Annex A/V.42: LR, LA, LT, LN, LNA, LD. The LRs in start-stop octets; the data phase in octets (framing mode 2) or HDLC frames (mode 3); k up to 8, N401 up to 256; MNP 5, MNP 7 or V.42bis in the LR (parameter 9 and parameter 14) |
| MNP 10 | `mnp10.go` | MNP 10 and MNP 10EC, as the Microcom DeskPorte FAST firmware has them; see "MNP 10" |
| V.76 | `v76.go` | The multiplexer of DSVD; see "DSVD" |
| H.245 | `h245/` | The messages of V.75; see "DSVD" |
| V.42bis | `compress/v42bis.go` | The encoder output is bit-exact with the C++ encoder |
| V.44 | `compress/v44.go` | The encoder output is bit-exact with the C++ encoder. Only with LAPM |
| zstd | `compress/zstd.go` | Zstandard (RFC 8878) as Annex F of V.cvm has it. The encoder output is bit-exact with the C++ encoder. The decoder takes any frame, within the limits of the window agreed and of the block. `ZstdMakeDict` makes the dictionary of V.cvm again from the preset text, the same octets as the C++ modem froze |
| MNP 5 | `compress/mnp5.go` | The encoder output is bit-exact with the C++ encoder |
| Hayes ADC | `compress/hayesadc.go` | Adaptive Data Compression, as the Hayes V-series Smartmodem 9600 firmware has it: an adaptive rank code in 4-bit units, with runs. The encoder output is the same as the output of the firmware for the 43 frames of the firmware's test vectors |
| Hayes XID sets | `hayes.go` | The private sets `AFT` and `HMP` of the Hayes XID, and the selection of the compression that follows; see below |
| MNP 7 | `compress/mnp7.go` | Enhanced Data Compression, as the Microcom QX/12K firmware has it: an adaptive Huffman tree for each previous character, from one pool of 1000 nodes, with runs. The encoder output is bit-exact with the C++ encoder, also when the trees are rescaled and when the pool is full |

The modem gives the link a `link.Config`. `Modem.SetLink` sets it for
the next call. `DefaultConfig` is V.42 with detection and V.42bis
both ways; else MNP with MNP 5 (the originator tries it when the
answerer has no V.42); else plain characters. Only the originator
offers V.42bis in an LR, and only with `MNPV42bis` (S114=1 in the C++
modem). The answerer takes it when `Comp` has it. `MNP7` offers MNP 7
in parameter 9 (0x02) with MNP 5 (0x01). When both sides have MNP 7,
the call uses MNP 7 and not MNP 5, as the QX/12K does. V.42bis comes
before both. `Compression` then gives `MNP7`. The modem
does not start the link layer for V.21, V.23, Bell 103 and Bell 202,
as the C++ modem does.

V.44 is in the user data subfield of the XID (7.4/V.44), as in the C++
modem. `Comp42` and `Comp44` are the directions that V.42bis and V.44
can each have. When both are 0, V.42bis has the directions of `Comp` and
the link does not offer V.44. A command offers the two sets; a response
names one algorithm. When both sides offer V.44, the link uses V.44 and
not V.42bis. Each set has its own P0, and the link agrees each algorithm
only in the directions that the remote offers for it. The V.44 encoder
takes the smaller of our transmit values and the receive values of the
remote. The decoder takes the smaller of our receive values and the
transmit values of the remote. `Compression` then gives `V44`.

zstd (Annex F of V.cvm) is in the private set `ZST` of the XID, as in
the C++ modem: P0 (the directions), the window (log2 of its size) and
the identifier of the dictionary (4 octets). `Zstd` offers it, with
compression and LAPM only. When both sides offer zstd, the link uses
zstd and not V.44 or V.42bis. The window is the smaller of the two. The
dictionary of V.cvm is used only when both sides name it
(`ZstdDict` = `compress.ZstdDictID`); else there is no dictionary. When
the coders cannot start (for example, the dictionary does not fit in
the window), the link uses V.44 or V.42bis. `Compression` then gives
`ZSTD`. A zstd frame does not end on a link reset.

An older V.42 DCE can ignore an XID command that has the private set.
When the first XID command gets no response, the link sends the next
one without zstd, and T401 is two times longer for it. A late response
to the first command is kept until the second command gets its
response, or until N400 ends.

The Hayes private sets (`AFT` and `HMP`) are first in the user data
subfield of the XID, as a Hayes V-series modem sends them. `Hayes` is
the protocol selection of the Hayes S46 (136 LAP-M, 138 LAP-M with
compression, 0 no sets). A command has the sets when `Hayes` is not 0.
A response has them only when the command of the remote had them too.
When both sides sent the HMP set, the link agrees as the Hayes
firmware does. Without the compression bit at both sides, the call has
no compression. With it, the call has V.42bis when the XID agreed
V.42bis (or another algorithm), else Hayes ADC in the two directions.
`Compression` then gives `ADC`. ADC fills each I frame and ends it on
an octet boundary. Its model continues for the whole call, and a link
reset does not start it again.

The V.44 preset dictionary of V.cvm (Annex E): when both DCEs indicate
it in V.cvm, V.44 starts with the preset text in its history, in both
directions.

The AT commands of the link:

| Command | Effect |
| --- | --- |
| `\N0`, `\N1` | No error correction |
| `\N2` | V.42 or MNP required: the call ends without it |
| `\N3` | V.42, else MNP, else plain characters (the default) |
| `\N4` | V.42 required |
| `\N5` | MNP required. The originator sends its LR at once |
| `\V1` | The result shows the protocol: `CONNECT 2400/LAPM/ZSTD`, `CONNECT 2400/MNP/MNP7` |
| `V0`, `X0` | `CONNECT` with `ATV0` is the number of its rate, as the C++ modem has it (11 for 2400, 23 for 33600, 1 for a rate without a number). With `ATX0` it is `CONNECT` alone. A PEP call shows `CONNECT FAST`, as Telebit's modems do |
| `%C0` | No compression |
| `%C1` | MNP 5 and MNP 7 |
| `%C2` | V.42bis both ways |
| `%C3` | V.42bis, and MNP 5 and MNP 7 with MNP (the default) |
| `+ES=a,b,c` | Error control (6.5.1/V.250), as in the C++ modem. The values of a `\N` mode set S103, and `\N` sets `+ES`. `a` 2 is V.42 without the detection phase; `b` 4 is MNP first. `+ES=6` (the caller) and `+ES=,,8` (the answerer) start the synchronous access mode of V.80 |
| `+ESA`, `+ITF` | The settings of the synchronous access mode of V.80 and its transmit buffer; see "The synchronous access mode of V.80" |
| `+DS=d,n,p1,p2` | V.42bis (6.6.1/V.250): the directions (0 none, 1 transmit, 2 receive, 3 both), `n` 1 ends the call without it, and the largest P1 and P2 |
| `+DS44=d,n,c0,p1t,p1r,p2t,p2r,p3t,p3r` | V.44 (6.6.2/V.250): the directions, `n` 1 ends the call without it, and the largest P1, P2 and P3 of each direction. The link takes the smaller of each pair. The default offers V.44 both ways, as the C++ modem does |
| `+DSZ=on,dict` | zstd (the C++ modem's own command): `on` 1 offers it, `dict` 1 offers the dictionary of V.cvm. The default is `1,1`, as in the C++ modem. zstd meets `n` 1 of `+DS44` |
| `+PMH`, `+PMHT`, `+PMHR`, `+PIG`, `+PCW` | V.92 modem-on-hold; see "V.92 modem-on-hold" |
| `&L0`, `&L1`, `&L2` | The switched network (0) or a leased line (1, 2). Loop 3 needs a leased line. On a leased line the connection is permanent: a call that the line ends (not `ATH`, `ATZ` or a key of the DTE) starts again after 2 s in the same role, and with S0 set the idle modem answers with no ring. After `ATH` or `ATZ`, the calls stop until the next command line |
| `+TMO` | V.59's objects of the last call; see "The objects of V.59 (+TMO)" |
| `&V0`, `&W`, `&Y`, `&Z`, `I`, `+G...` | The settings, the stored profile and the identity; see "The settings and the stored profile" |
| `&T`, `S18`, `+T...` | V.54's loop tests and V.250's test commands; see "Loop tests" |
| `&V1`, `#UD` | The statistics of the last call as Rockwell's controllers (`&V1`) and as Unimodem's diagnostics (`#UD`) give them; see "The statistics of a call" |
| `Z` | The factory settings, then the stored profile; a call ends, and the log of the last call is cleared |
| `+MV18S`, `+MV18R`, `+MV18AM`, `+MV18P`, `+MBAUDOT` | The text telephones; see "Text telephones" |
| `+CVM`, `S44`, `S45` | V.cvm; see "V.cvm" |
| `S46` | The Hayes private sets of the XID, with LAPM only: 136 LAP-M, 138 LAP-M with compression (Hayes ADC when no other compression is agreed), 0 none (the default) |
| `+ASVD=n` | 1 offers V.61's ASVD in V.8 bis; see "V.8 bis" and "V.61" |
| `+DSVD=n` | 1 offers V.70's DSVD in V.8 bis; see "V.8 bis" and "DSVD" |
| `+QRK=n` | The quirks of the line's equipment that the pumps work around: a set of bits, or their names with a comma between them (`AT+QRK=fritzbox`). `DMODEM_QUIRKS` gives the value at the start and at `AT&F`; see "V.8" |
| `+VARCZ=n` | The compression of a V.ARC call: 0 none, 1 V.42bis and V.44, 2 LZ as well; see "V.ARC" |
| `+VARCBIS=m,w` | V.ARC offered in V.8 bis and V.8 beside another modulation: `m` 0 none, 1 multicarrier, 2 QAM, 3 PCM; `w` 1 one pair of wires; see "V.ARC" |
| `+VARC=b,c,n` | What a V.ARC/QAM or V.ARC/PCM call asks the far end to send with: the baud (0, or 250 to 128000), the code (0 to 99 percent) and the bits a symbol (0 to 24); 0 leaves each to the modem |
| `-Q`, `)M`, `@M`, `*H`, `:T19`, `-K`, `S113` | MNP 10; see "MNP 10" |

`+MS=m[,a[,min[,max]]]` sets the modulation and its rates:

- `m` is the modulation: `V21`, `V23C`, `B103`, `V22`, `V22B`, `B212`,
  `V32`, `V32B`, `V34`, `VFC`, `HST`, `V90`, `V91`, `V92`, `K56`, `X2`,
  `CONTACTID`, `SMS`, `V18`, `BAUDOT`, `EDT`, `DTMF`, `V21TXT`,
  `V23TXT`, `B103TXT`, `V29FP`, `V26T` or `V26TER`, `V26B` or `V26BIS`.
  The leased line has `V29`, `V33`, `V27TC`, `V26`, `B201`, `B208`,
  `PEP`, `VCVM` or `V_CVM`, and `V61`. The number of the C++ modem also
  works (`34` for V.34, `132` for V.32bis).
- `a` is the automode value (`Config.Automode`). It lets V.32bis fall
  back to V.22bis, V.21 and V.23. It is 1 when not given, and 0 turns
  it off.
- `min` and `max` are the lowest and highest rate in bit/s of V.32bis,
  V.FC, HST, V.26 ter, V.26 bis, V.61 and the leased line. 0 or empty
  is no limit.

An extended command (`+...`) ends at a `;`, before the `+` of the next
one, or at the end of the line, thus `AT+MS=V32B;D123` and
`AT+MS=34+A8E=6`. A `;` or `+` in quotes (`+MV18AM="a;b"`) does not end
it.

The host tells the terminal about a call that comes in in one of two
ways. `Ring` is one ring, for a line that signals each ring as an
event (SIP). `RingPulse` is one pulse of the ring signal, for a line
with its own ring detector, as in the C++ modem. A burst of 4 or more
pulses over 150 ms or more, after a gap of 1.5 s or more, gives one
`RING`. S1 counts the rings, and S0 answers. S1 goes back to 0 when no
ring comes for 8 s.

### The synchronous access mode of V.80

`+ES=6` (the caller) or `+ES=,,8` (the answerer) puts a data call in
the synchronous access mode of V.80 in place of error correction
(`link.Config.Sync`). After `CONNECT`, the DTE sends octets with
in-band commands after an EM (19h), and the modem sends the bits of
the line to the DTE with in-band indications. `link/v80.go` is a port
of `link/v80.cpp`; `sync.go` has the side of the modem.

| Part | What it does |
| --- | --- |
| Transparent sub-mode | The octets of the DTE go out as they are. When the DTE has none, the line gets `<syn1>` (`<syn1>` and `<syn2>` in turn with `<trans_idle>` 2), and the DTE gets `<EM><under>` once. With `<trans_idle>` 1 or 2, the receiver gives nothing until it finds the SYN sequence, then it aligns the octets on it |
| Framed sub-mode | `<EM><flag>` changes to it and ends each frame. The modem adds the zero insertion, the flags and the FCS of `<crc_type>` (none, FCS-16 or FCS-32). The receiver hunts for a flag (`<EM><err>`), then gives each frame with `<EM><flag>` (good) or `<EM><err>` (bad). Seven 1s are `<EM><mark>`. An underrun in a frame sends an abort, or with `<framed_un_ov>` 1 a flag, and the octets until `<EM><resume>` are dropped and counted (`<EM><unum>`) |
| Shielding | EM, 99h and (with `+IFC` DC1/DC3 flow control) DC1 and DC3 go as `<EM><t1>` to `<EM><t20>` both ways |
| `<EM><ecs>` | The online command state: the modem sends `<EM><ecs>`, then `OK`. What the DTE wrote after it is commands. `ATO` goes back to the data mode |
| `<EM><eot>` | The end of the carrier: `<EM><eot>`, then `NO CARRIER`. A carrier that the remote ends also gives `<EM><eot>` before `NO CARRIER`. The disconnect event has `Held`: the line stays off hook until the DTE hangs up |
| `<EM><rate>` | The highest transmit rate for the next training (the receive rate is logged only) |
| `<EM><rtn>`, `<EM><rrn>` | A retrain and a rate renegotiation, as `ATO1` and `ATO3`. A retrain or renegotiation that the DTE did not ask for goes to the DTE as `<EM><rtn>` or `<EM><rrn>`, and the rates after each as `<EM><rate>` |
| `<EM><bnum>` | Every `<report_period>` of `+ITF` (in 10 ms), the octets that wait to go |
| The escape | No `+++`: the mode has `<EM><ecs>` |

`+ESA=<trans_idle>,<framed_idle>,<framed_un_ov>,<hd_auto>,<crc_type>,<nrzi_en>,<syn1>,<syn2>`
has the ranges of the C++ modem: `<hd_auto>` and `<nrzi_en>` are 0
only. `+ITF=<off>,<on>,<report_period>` needs `<off>` above `<on>`.
The Go modem does not limit the octets of the DTE to `<off>`, because
its transmit queue has no limit; so it never sends `<EM><tover>`.
AT#UD key 3 and the V.59 object 3103h show the sub-mode.

### EBCDIC at the DTE (+DEBC)

`+DEBC=<mode>,<data>,<cp>` is the C++ modem's own command. `ebcdic/`
is a port of `core/ebcdic.h`, with the tables of
`core/ebcdic_tables.h` (12 IBM code pages: 37, 273, 275, 277, 278, 280,
284, 285, 297, 500, 871 and 1047). The modem keeps ISO 8859-1 inside.

| Value | What it does |
| --- | --- |
| `<mode>` 0 | ASCII only |
| `<mode>` 1 | The first two octets of each command line tell the character set (the default). EBCDIC "AT", "at" and "A/" are C1h E3h, 81h A3h and C1h 61h in each code page; no ASCII DTE sends them, with or without parity |
| `<mode>` 2 | EBCDIC only |
| `<data>` 1 | The data of a call changes too: the octets of the DTE go to the remote as ISO 8859-1, and those of the remote come back in EBCDIC. With 0 (the default) the data goes as it is |
| `<cp>` | The code page (the default is 37) |

The echo, the information text and the result codes of a command
line are in the character set of that line, though the line changes
`+DEBC`. The escape character S2 is in EBCDIC while the DTE is (`+` is
4Eh). Fax data does not change.

### ZyXEL's security (*G, *H, *V)

`zsec.go` is a port of `core/zyxel_sec.h`, from the U-1496S 5.06B
firmware: type 2 security of an answered call. After `CONNECT` the
answerer sends `PassWord:` to the remote and echoes `*` for each
character. The password has 1 to 8 characters, and S3 ends it. It must
be one of the 10 user passwords, with case. After a wrong password the
remote gets `Error..., try again` and a new prompt. The third wrong
password hangs up (`ATI11` shows "Security check"). The data of the two
sides waits until the password is correct, and the DTE of the answerer
does not see the password.

| Command | What it does |
| --- | --- |
| `*G0` | No security (the default) |
| `*G3` | A correct password lets the data pass |
| `*G4` | A correct password hangs up, and the modem calls the stored number of the slot of the password (`&Zn=`) 2 s later |
| `*G5` | A correct password asks for the number to call back (up to 26 characters, S5 erases one, S3 ends it), then the modem hangs up and calls it 2 s later |
| `*Hn=[<super>,]<password>` | The user password of slot n (0 to 9). An empty password empties the slot |
| `*HS=[<old>,]<password>` | The supervisory password. When it is set, `*V` and the changes to the table need it before a comma |
| `*V[=<super>]` | The table: `*G`, then each slot that has a password or a stored number |
| `*S0`, `*S1` | The secondary channel: with `*S1` V.34 asks for its auxiliary channel in MP (8.3/V.34). The data mode has it when both ends ask: each frame carries 200 bit/s beside the primary channel, and the auxiliary bits are ones |

`*G1` and `*G2` (type 1, ZyXEL to ZyXEL only) give `ERROR`. `*H0` to
`*H2` without `=` are the MNP 10 command. `ATH` and `ATZ` cancel a
call back that waits. The modem gives the call back to the AT terminal
as `EvCallBack`.

### The inactivity timer of a fax call (+FIT)

`+FIT=<time>,<action>` (T.31 8.5.4) is in `at/fit.go`. In the command
state of a fax call, `<time>` seconds without a character from the DTE
hang up with `NO CARRIER`. With `<action>` 0, `+FCLASS=0` follows. The
time starts again at each final result code of the fax engine.

`-SEC` (MNP 10EC of Rockwell) is kept with no effect, as in the C++
modem. `-SEC?` answers without the name.

### The remote feature upgrade of the Courier (+X2UP)

`+X2UP=<mode>,<enable>,<disable>` is the C++ modem's own command.
`link/usr.go` is a port of `link/usr_feature.h`. The modem is the host
of the upgrade that USRobotics did by phone: once LAPM is up, it asks a
USRobotics Courier for its serial number and its six feature records in
UI commands of type 0Ah.

| Value | What it does |
| --- | --- |
| `<mode>` 0 | No exchange (the default) |
| `<mode>` 1 | Read the serial number and the records |
| `<mode>` 2 | Also enable `<enable>` and disable `<disable>` in record 2, then read the records again to see whether the Courier kept the change |
| `<enable>`, `<disable>` | Sums of V.32terbo 4, V.FC 8 and x2 16 (the default `<enable>`). A feature in both gives `ERROR` |

The host waits 1 s after LAPM is up, then asks 3 times for each
answer, 3 s apart. The end goes to the DTE in the data as one line:
`+X2UP: <result>,"<serial>",<before>,<after>`. `<before>` and `<after>`
are record 2 in decimal, as `ATC8` and `ATY14` of the Courier show it.
The results are `NO REPLY` (not a Courier), `QUERIED`, `ALREADY`,
`ENABLED`, `DISABLED`, `CHANGED` and `REFUSED` (the Courier did not keep
the change: S30 locks it). Without records the line has only the
result and the serial number.

A program can start the exchange during a call with
`Modem.UsrFeatureNow` (as `dmodem_x2up` of the C++ library). The end
comes as `EvX2UP`. The modem does not have the side of the Courier: it
passes over the UI frames of a host.

### ETC

ETC (Enhanced Throughput Cellular, of AT&T Paradyne) is as the 3Com
Megahertz PC Cards have it. `etc.go` is a port of `core/etc.h` and of
its parts in `core/modem.cpp`. S116 has the ETC flags of the cards
(`Registers.ETC`).

| S116 | What it does |
| --- | --- |
| Bits 0 to 2 | ETC is on: `CONNECT 14400/LAPM/ETC/V42BIS` with `\V1`, and 82h in key 40 of AT#UD |
| Bit 4 | The landline side: the transmit level is 6.6 dB lower. An answerer with ETC not on listens in the first 10 s for the 1500 Hz tone of an ETC caller (a band-pass, two blocks of 50 ms in a row above -43 dBm0 and above half of all the energy), and the tone turns ETC on |
| Bit 5 | The transmit filter of `AT+EF=n` (sets 0 to 10, 6 taps; the default is 5) on each sample sent, but not on the tones of call progress. Each set has a gain of 1 at 1800 Hz |
| Any bit | V.42 has an information field of 64 octets and a T401 of 3 s |

`AT&F5` is ETC_CELL, the cellular side: S116=238, V.32bis and below,
`\N2`, S10=40 and S7=90. `AT&F6` is ETC_LAND, the landline side:
S116=176 and `\N3`. `AT&F` and `AT&F0` set the factory settings; the
other digits change nothing, as in the C++ modem. The filter takes
about 2.5 µs for a block of 20 ms (`BenchmarkETCFilter`).

### The settings and the stored profile

The settings are in the S-registers, at the numbers of the C++ modem
(`at/settings.go`). A command of one register takes one digit (none is
0). A digit out of range gives `ERROR`, and so does an unknown `&`
command.

| Command | Register | Function |
| --- | --- | --- |
| `E`, `Q`, `V`, `X` | S13, S14, S15, S56 | The echo, no result codes, words or numbers, the set of result codes (0 to 4) |
| `L`, `M` | S30, S29 | The speaker's volume and when it is on (kept) |
| `N` | S31 | The automode of `+MS` |
| `P`, `T` | S16 | Pulse or tone dialling |
| `Y` | S161 | Kept |
| `&A` | S70 | The reports before `CONNECT`: bit 0 `Modulation:`, bit 1 `Protocol:`, bits 0 and 1 `Compression:`, bit 2 `TxRate:` (`ATV1` only). With `ATV0` each is a number, as in the C++ modem |
| `&C`, `&E`, `&H`, `&P` | S60, S62, S71, S28 | Kept |
| `&K` | S104 | As `%C`, in USRobotics' numbers (0 none, 1 and 2 `%C3`, 3 `%C2`) |
| `&L` | S47 | The switched network (0) or a leased line (1, 2) |
| `\A`, `\N`, `\V` | S105, S103, S106 | The MNP block, the error correction, the protocol in `CONNECT` |
| `%C`, `%E` | S104, S39 | The compression, the line quality monitor (kept) |
| `&D`, `&R`, `&S` | none | Accepted (0 to 3), with no effect |
| `&Q` | S103 | USRobotics': 0 and 6 `\N0`, 5, 8 and 9 `\N3` |
| `B0`, `B1` | S31 | V.22 at 1200 bit/s with no automode |
| `S3`, `S4`, `S5` | | 127 at most |

`AT&V` (`&V0`) gives the active settings: the commands of one register,
the S-registers, then `+MS`, `+FCLASS`, `+PMH` and the kept parameters,
in lines of 72 columns at most, as the C++ modem gives them. `S32` has
the number of `+MS` in the C++ modem's numbers (122 for V.22bis).

`ATI` gives the identity: `ATI0` the product, `ATI1` and `ATI2` the
product, the version and the authors, `ATI3` the device and the driver
(`unknown`), `ATI4` S0 to S23, `ATI5` the stored profile, `ATI7` the
country (`USA`: the tones and timings of the Go modem). `+GCAP`,
`+GMI`, `+GMM`, `+GMR`, `+GSN` and `+GOI` give the text with the action
and with `?`. `=?` gives only `OK`.

The kept parameters (`at/kept.go`) keep their values with `?`, `=?`
and `=`. A value left out keeps what it was. A value out of the range
of `=?` gives `ERROR`.

| Command | Default | Function |
| --- | --- | --- |
| `+IFC`, `+ICF`, `+IPR`, `+IDSR`, `+ILSD` | `2,2`, `3,3`, 0, 0, 0 | The DTE interface of V.250 6.2. Kept |
| `+ILRR` | 0 | 1 gives `+ILRR: <rate>` before `CONNECT` when `+IPR` is not 0 |
| `+MR` | 0 | 1 gives `+MCR: <modulation>` and `+MRR: <tx>[,<rx>]` before `CONNECT` |
| `+ER` | 0 | 1 gives `+ER: LAPM`, `ALT` (MNP) or `NONE` |
| `+DR` | 0 | 1 gives `+DR: V42B`, `V44` or `NONE`, with ` RD` or ` TD` when it is in one direction only |
| `+CRC`, `+FPR`, `+FCL`, `+FDD` | 0 | Kept |

The stored profile (`at/nvram.go`) is text: lines of AT commands, then
an `AT&Zn="<number>"` line for each stored number. `Terminal.SetNvram`
gives its store (`Nvram`: `Read` and `Write`) and runs it, as at
power-on.

- `AT&W` makes the profile from the settings that are not the factory
  values, in lines of 63 columns at most, and writes it. With no store
  it gives `OK` and keeps nothing. When the write fails it gives
  `ERROR` and keeps the old profile.
- `AT&Y0` and `AT&Y1` give `OK`: there is one profile. `AT&Y2` and more
  give `ERROR`.
- `AT&Zn=<number>` keeps the number `n` (0 to 9) and writes it at once.
  `AT&Zn?` gives it. `ATDSn` and `ATDS=n` dial it (`ERROR` when it is
  empty).
- `ATZ` sets the factory values, then runs the profile. `AT&F` sets the
  factory values and keeps the stored numbers. A line of the profile
  cannot have `Z`.

A character from the DTE during the handshake stops the call with `NO
CARRIER` (`CauseAnyKey`: "Local hangup" in `ATI11`). A line held after
a `;` does not stop.

### MNP 10

MNP 10 adds to MNP 4 (framing mode 3 only): LMI probes, the size of
the LTs, rate shifts, and the line reports and the transmit level of
the cellular mode (MNP 10EC). It is a port of `link/mnp10.cpp` of the
C++ modem. `Config.MNP10` offers it in the LR: bit 4 of parameter 8,
and parameters 0x0C (the features and the rate masks), 0x0D (the line
quality) and 0xC0. Parameter 0xC0 is the extension of D-Modem: the
modulations that each side can run, the top speed and the lowest speed.
Between two D-Modems the ladder has each modulation that both sides
can run. With another modem it has the rates of the modulation of the
call, from 0x0C.

The LR of the initiator is 38 octets at most, because some modems
refuse a longer LR. The parameters of MNP 10 that do not fit do not go.
When 0x0C does not fit, the LR does not offer MNP 10. `MNP10Long`
(S113 bit 2) sends all of them, and parameter 0x11.

In the data phase:

- Each side sends an LMI probe each second. The acknowledged probes
  make P (the size of the LTs) larger. An LT that goes again makes P
  smaller.
- A side asks for a fall forward when P is full, the error average is
  low and the eye quality is good. It waits for a hold-off first: 30 s
  at the start, two times longer after each failure. A side asks for a
  fallback on many errors.
- The pumps change with a rate renegotiation or a retrain (V.32bis,
  V.34), or with the start-up of a new pump (for example V.22 to
  V.22bis). The silence before a new pump is S10 / 8 + 3 s and 250 ms,
  and 600 ms more for the caller. Each pump has 25 s to connect.
- A shift that fails goes back, or further down. After four failures
  in a row, the link disconnects.
- In the cellular mode, the transmit level climbs on the eye quality of
  the remote.

The link asks the modem for the change of the pumps through the
optional `link.MNP10Owner` interface. The modem then calls
`Link.MNP10ShiftDone`. The rate of the shift is `pump.Runtime.RateCap`,
which the QAM pumps take with `Config.MaxRate` at each training. The
modem sees from `Runtime.RateSets` that a retrain is over.

The AT commands:

| Command | Register | Effect |
| --- | --- | --- |
| `S113=n` | S113 | Bit 0 offers MNP 10, bit 1 offers parameter 0xC0, bit 2 sends the long LR. The default is 3 |
| `-Qn` | S108 | The lowest speed of a fallback: 0 neither 2400 nor 1200, 1 not 1200, 2 any (the default) |
| `)Mn` | S109 | 1 to 3 offers the cellular mode |
| `@Mn` | S110 | The start of the cellular transmit level: 0 is 8 dB down, 1 is 20 dB down, 10 to 35 is n - 10 dB down |
| `*Hn` | S111 | The call that we dial starts at V.22 (1) or at V.32bis 4800 bit/s (2), and MNP 10 climbs from there |
| `:T19n` | S112 | 1 (the default) ends a call at 1200 bit/s after 120 s without a frame |
| `-Kn` | S107 | The change from V.42 to MNP 10 in the XID (`link.Config.MNP10Upgrade`), as a Microcom modem does: with `-K1` and MNP 10 at both ends, the XID of V.42 has a parameter "MNPI" with the parameters of MNP's LR. When both XIDs have it and agree on MNP 10, the call changes from LAPM to MNP 10 in HDLC frames: the initiator sends the LA that confirms the LRs, and the data phase follows |

The dial modifiers are for one call: `K` sets `)M1`, `J` sets `*H1`,
and `O` sets MNP required (`\N5`), `)M1`, `@M18` and `*H1`. Call
progress skips these letters. The top speed of MNP 10 is the highest
rate of `+MS`.

## Pumps

Each pump embeds `pump.Base`. `Base` has the sample loop, the counters,
the time limits (S7 and S10), and the steps to connect and to hand over
to another pump. A pump adds only `sample` (one sample in, one sample
out) and `inData`.

A pump registers its modulations in an `init` function with
`pump.Register`. To add a modulation, add a file with a new pump type,
register it, and add a case to `TestGoToGo` and to
`internal/interop`.

### Short drops of the line signal

Over VoIP, a lost packet gives 20 to 40 ms of silence in the received
signal. The carrier detector does not see a drop this short. Without a
hold, the decision directed loops (the carrier loop, the timing loop and
the normalized LMS equalizer) adapt on the silence and lose their
solution. Then the data is wrong for seconds, or until a retrain.

`dsp.DropHold` finds the drop. It follows the power of the received
signal in two averages: 2 ms (now) and 100 ms (the line level). The
receiver holds when the 2 ms power is more than 10 dB below the line
level, and for 30 ms after the signal comes back. A drop longer than
60 ms is not a lost packet: the line level is then the new power, and
the receiver adapts to it.

There are two forms. `dsp.DropHold` (V.22bis) takes the power of the
matched filter in data. Its line level does not follow a drop of 20 dB
or more. `dsp.LevelDropHold` (the QAM receivers) takes the line
samples. Its line level follows the line also before data. In data, it
follows only while the power is from 10 dB below to 3 dB above it. Thus
the end of a burst of noise is not a drop.

The pumps run the hold only in data mode:

| Receiver | What holds |
| --- | --- |
| V.22bis, V.22, Bell 212A | The AGC, the timing loop, the carrier loop and the equalizer |
| V.32, V.32bis, V.FC, HST's forward channel, the fax receivers (V.17, V.29, V.27ter) | `dsp.QamRx.Hold`: the AGC, the timing corrections, the carrier loop and the equalizer. The clock offset and the decisions go on. The pump does not add the errors of the drop to its mean square error, so that no retrain starts |
| V.34, V.90 | The decoder gets each symbol, also in a silence: a missing symbol puts the framing of the data off for the rest of the call. The level check of the receiver stops the adaptation |

This is the Go port of D-Modem PR 365 (V.34) and PR 366 (V.22bis), and
of the shared hold of the C++ datapumps.

### V.32, V.32bis, V.32terbo and ZyX

`pump/v32.go` is a port of `dp_v32.cpp`. It has:

- The start-up of both sides: ANS, AA, AC, CA, CC, the round trip
  delay, S, S-bar, TRN, R1, R2, R3, E and B1.
- All rates: 14400, 12000, 9600 and 7200 bit/s with the trellis code;
  9600 bit/s without it (V.32); 4800 bit/s.
- V.32terbo (`+MS=V32T` or `+MS=232`): 16800 and 19200 bit/s with the
  same trellis code. B13 and B14 of the rate words offer them. Their
  256 and 512 points go through the non-linear encoder of the Agere
  modem (`dsp/v32ttables.go`). V.8 has no code for V.32terbo: only
  `+MS` selects it. A V.32bis modem ignores the two bits and answers at
  14400 bit/s or less. 19200 takes a training SNR of 29.5 dB, 16800
  26.5 dB.
- ZyXEL's ZyX modes (`+MS=ZYX` or `+MS=234`): 19200, 16800, 14400,
  12000, 9600 and 7200 bit/s, without 4800. AA, AC and CC are at 2400
  baud. From S on, both sides use 2742.857 baud (2400 x 8/7) on a
  1828.571 Hz carrier (12800/7), with a roll off of 0.20. The caller
  multiplies its round trip delay by 8/7. ZyX 19200 sends 7 bits a
  symbol through the trellis code. ZyX 16800 to 7200 send a frame of 8
  symbols: the first bits of the frame select a row of the ring table,
  which gives each symbol its ring (`dsp/zyx.go`, `dsp/zyxtables.go`).
  The inner rings come more frequently, so the framed rates are about
  3 dB better than the V.32bis rates with the same bits a symbol. The
  rate words use the bits of V.32terbo. The training SNRs are 26.5,
  26, 23, 19.5 and 18 dB for 19200 to 9600.
- ZyXEL's peer markers (S115=1, for `+MS=V32B` and `+MS=ZYX`). After
  CC, the caller sends A and C in turn every 2 symbols (lines at 1200
  and 2400 Hz) for 192 symbols. An answerer that hears this marker for
  24 symbols sends its own marker (A and C every 4 symbols: 1500 and
  2100 Hz), and both sides go to ZyX. If the caller receives R1 first,
  or the answerer hears no marker, the call stays V.32bis. The
  statistics and `CONNECT` then show the modulation that came up. With
  S115=0, `+MS=ZYX` goes to ZyX at once and sends no marker.
- The choice of rate from the training SNR, as the C++ modem does it.
- The echo canceller (128 taps, NLMS). It trains on our TRN while the
  remote is silent. If it takes away less than 6 dB, it stays off.
- B1 as known data: the receiver finds the remote's trellis state and
  trains on B1.
- Retrains (5.5/V.32), by either side, and a retrain when the
  receiver loses its equalization for 2 s.
- The rate renegotiation of V.32bis (8/V.32bis), by either side.
- The automode fallback to V.22bis, V.21 and V.23 with
  `Config.Automode` (`Runtime.V32Automode`): the answerer after 3 s
  without AA, the caller on V.22's unscrambled ones or an FSK mark.

- The far echo canceller: the canceller of V.34 (`dsp.EchoV34`) after
  ours, on what ours leaves. It trains with ours on our TRN, finds the
  delay of the far echo (the hybrid at the other end of the network)
  and takes the echo away. If it takes away less than 3 dB, it stays
  off. `DSP_V32_FAR=0` turns it off for tests. With a far echo, our
  near canceller is judged on what both cancellers left. The C++ modem
  judges it on its own output, which still holds the far echo: there
  it can go off with the near echo still on the line.

The receiver blocks of `dsp` (`QamRx`, `Viterbi`, `EchoCanceller`,
`ToneTrk`) also serve the fax modulations.

### V.wb on a bare pair

`vwb` is a port of `dp_vwb.cpp`: a DMT modem for a copper pair with no
telephone exchange in the path, at 48000, 96000 or 192000 samples a
second. It has:

- The start-up: a probe of all tones, the echo measurement, the
  equalizer training on known symbols, and the exchange of the bit
  loading of each side (a message with a CRC-32).
- The bit loading: up to 12 bits on each tone (QAM with Gray code),
  from the SNR of each tone, with a margin. The pilot tone (15) gives
  the clock. QPSK carries the messages.
- Data in Reed-Solomon codewords, scrambled. The rate on each side
  comes from the loading of the other side.
- The clock recovery from the pilot (up to 100 ppm), and a retrain
  when the codewords fail.

`pump/vwb.go` is the pump. `dmodem.Config.SampleRate` above 9600 Hz
makes a wideband line: V.wb is the only modulation, and the call starts
at once with no call progress, as on a leased line. LAPM and V.42bis
run on top. The clock of the modem stays in units of 1/8000 s, so the
timers of the modem do not change with the sample rate.

On a pair of 0.5 km, V.wb at 96000 Hz connects at 148656 bit/s in
5 s. At 1 km it gives about 127000 bit/s, at 3 km about 100000 bit/s
and at 5 km about 71000 bit/s. The rates of the Go modem agree with
the C++ modem on the same line model. Both modems together with the
line use about 9% of one processor core.

A source of all zeros with no link layer makes the same point on each
tone, and the peaks clip. The C++ modem has the same behavior. LAPM and
MNP send flags when idle, so this does not occur in a call.

## Fax modulations

`fax/modems.go` and `fax/rx.go` are a port of `dsp/fax_modems.cpp`.
They are half-duplex: a `Tx` sends one signal (the training, the data
and the turn-off), and an `Rx` receives one.

- The transmitter sends the training segments of each recommendation,
  with their lengths, scramblers and seeds. The caller gives the data
  bits, and `BitEnd` at the end.
- The receiver finds the pseudo random part of the training: it
  compares the phase steps with a local copy. This gives the symbol
  count to the data, the absolute carrier phase and known symbols for
  the equalizer.
- The V.17 short train uses the equalizer, gain and clock offset of the
  long train before it (`Rx.Save`, `Memory`).
- The carrier detector goes on 6 dB over the noise floor and off 12 dB
  under the signal. V.17 has its OFF time of 30 to 50 ms.
- `ModFromCode` gives the modulation of a T.31 class 1 code.

The fax modulations of V.26 and V.33 (leased lines) are not ported.

## Page coding

`fax/t4` is a port of `dsp/t4.cpp`. A `Page` is a bitmap, 1 for
black. The coders work on the changing elements of the rows, as T.4
4.2 does.

- `EncodeMH`, `EncodeMR` and `EncodeMMR` code a page, with the minimum
  line time, EOL alignment, RTC, and the uncompressed mode where it is
  shorter.
- `Rx` takes a page bit by bit, as it comes on the line. A bad row is
  the row above again, and `BadRows` counts it.
- `Decode` reads a page from a buffer, with the compressions of TIFF.
- `MMREncode` and `MMRDecode` code rows without a page, for T.88.

The search for b1 and b2 starts at the change of the previous step,
because a0 only moves right. This makes MR and MMR some 2.5 times
faster than a search from the start of the row.

## JBIG

`fax/jbig` is a port of `dsp/jbig.cpp`: T.82 bi-level image coding,
with the profile of T.85 for fax pages.

- `Encoder` and `Decoder` are the QM arithmetic coder.
- `EncodeImage` and `DecodeImage` code an image of one or more
  bit-planes as a BIE. Sequential coding has stripes of L0 lines, the
  two or three line template, TPBON and moves of the AT pixel.
  Progressive coding adds differential layers with TPDON and DPON, in
  each order of T.82 Table 11.
- The decoder takes ATMOVE, NEWLEN, COMMENT, ABORT, SDRST and a
  private DP table. It refuses a progressive header that would need
  too much memory or a shift past 63 bits.
- `EncodePage` and `DecodePage` code a fax page as a T.85 BIE.
- `Reduce` halves an image with the resolution reduction of Table 17.

The coders keep the context of the template as windows of the three
lines, which move one pixel on. This is some 25% faster than a context
made again for each pixel: an A4 page of 4 million pixels codes in
about 50 ms.

## JPEG and T.42

`fax/t42` is a port of `dsp/jpeg.cpp`.

- `Encode` and `Decode` code an image as a T.81 JPEG: baseline 8-bit
  or 12-bit sequential with Huffman coding, one or three components,
  4:1:1 chroma, restart intervals and DNL. The encoder writes the
  G3FAX segments of T.42 (the colour space, the gamut and the
  illuminant). The decoder stops at a damaged scan and gives the
  rows that it decoded.
- `FromRGB`, `ToRGB`, `FromGrey` and `ToGrey` change samples between
  sRGB and the CIELAB or sYCC of an image. The CIELAB range, the
  illuminant (D50, D65 and the others, or a colour temperature) and
  the bit depth come from the G3FAX segments.

An A4 colour page codes in about 150 ms and decodes in about 180 ms.

## JBIG2

`fax/jbig2` is a port of `dsp/jbig2.cpp` (T.88, with the extended
template of Amendment 2 and the colour extension of Amendment 3).

- The decoder reads the sequential, random-access and embedded
  organisations, pages of unknown height, and all segment types. It
  also reads the streams of the T.88 sample software (Annex K), which do
  not follow the Recommendation in some places. It stops at damaged data
  and never uses more pels than a limit.
- The encoder codes a page with symbol coding or generic regions, with
  Huffman and MMR or with arithmetic coding. It can match symbols that
  are almost the same (lossy), refine them (lossless), code halftone
  areas, colour the page and use a dictionary that pages share.
- `Recode` decodes a stream and codes it again with the encoder's
  coders. For the streams of the encoder, of Annex H and of the C++
  corpus, the result is the same octets.
- The Go encoder makes the same octets as the C++ encoder.
  `TestCppEncoder` compares them in 18 sets of options.

The port found a fault in the MQ decoder of the C++ modem: at a marker
it added 1 bits to its inverted C register, so the last decisions of a
block could be wrong (about 1 block in 1000). The Huffman text regions
with refinement have many short blocks, so a page could decode wrong.
Both modems now add nothing at a marker (Figure E.19). Two runs of 0 at
the start of the export flags (the T.88 sample software) export all the
symbols, as before.

The refinement encoder compares each symbol only with the symbols that
can match: a symbol whose count of black pels is too different is not
compared. This makes a page with refinement 4 times faster, with the
same octets.

## T.44 and T.45

`fax/t44` is a port of the modes 1 to 3 of `dsp/t44.cpp`. A page has
a mask (MH or T.85) that tells the text pels, a foreground layer for
the colour of the text and a background layer for the rest. The image
layers are JPEG, in CIELAB or in ITU-YCC.

- The encoder finds the mask from the lightness of the pels. A stripe
  of text on white is the mask alone. A stripe of picture alone is the
  background at full resolution. In mode 3 each colour of text (at
  most 4) has its own mask and a colour, and no foreground JPEG.
- `Options.BW` gives MRCbw (T.4 H.5.5): the mask alone, from the pels
  darker than the middle grey.
- `Worth` tells if a page has enough text to code in T.44.
- The decoder reads all segments of modes 1 to 4, with the 4-octet
  optional length, other CIELAB gamuts and illuminants, and the shared
  data of a document. It stops at damaged data and gives the stripes
  that it decoded. It never gives more rows than the limit.
- In mode 4 the masks are JBIG2 (`fax/jbig2`, T.88 profile 2:
  Huffman coded symbols). With 2 stripes or more, the symbols of the
  page go in one dictionary in the shared data, and each stripe uses
  it. The text colours go as T.45 colour tags (in CIELAB or YCC) on
  the symbol instances, so the stripe has no foreground JPEG. A
  stripe with no text only, or with refinement, has a JPEG foreground.
- `Options.JBIG2` sets the lossy coding of the masks: `JBIG2Match`
  (similar symbols are one symbol), `JBIG2Refine` (refinement of the
  similar symbols) and `JBIG2Halftone` (halftone regions).

`fax/t45` encodes and decodes the run-length colour values of T.45.

## T.43

`fax/t43` is a port of `dsp/t43.cpp`. An image is RGB, CMY, CMYK, a
palette of 8 or 12 bits or grey. Each bit of each component is a
JBIG bit-plane. The coder uses gray code for the planes, as T.43
says. `ToSRGB` gives the image as sRGB or grey samples.

## The fax procedure

`fax/t30.go` and `fax/t30ecm.go` are a port of `dsp/t30.cpp`. A
`Machine` sends or receives one fax call on 8000 Hz samples:
`Process` takes a block of samples from the line and gives the block
to send. `Config` sets the direction, the station identity, the rates
and modulations, ECM, the page source (`NextPage`) and the page sink
(`PageReceived`). `Status` gives the result and the settings of the
call.

- Phase B: the receiver sends DIS (with CSI). The sender selects the
  rate, the coding and the resolution. JPEG, T.43, T.85 and MMR are only
  with ECM, then MR, then MH. The sender then sends DCS (with TSI) and
  TCF. A bad TCF gives FTT, and the sender tries the next rate down.
- Phase C without ECM: the page on the fast modulation. The receiver
  counts the bad rows: more than 5% gives RTN, and the sender sends
  the page again at the next rate down.
- Phase C with ECM: the page goes in blocks of up to 256 frames of 256
  octets. The receiver answers PPS with PPR, with a map of the frames
  that are missing. After the fourth PPR for a block, the sender sends
  CTC and goes on at the next rate down, or EOR at the lowest rate.
  The receiver decodes MH and MR blocks on a copy of the page, and asks
  for the frames of a bad row again. MMR, T.85, JPEG and T.43 pages are
  decoded at the end of the page. A T.85 page goes A4 wide, and its BIE
  goes in the frames as it is.
- Phase D: MPS, EOM and EOP, with MCF, RTP, RTN and the repeats of T.30
  5.3. Phase E: DCN.

`NoT85`, `NoMMR` and `MHOnly` limit the coding. The timers T1, T2, T4 and T5
are as in T.30.

### Colour and grey pages

`fax/t30colour.go` is a port of the colour parts of `dsp/t30.cpp`. A
`t4.Page` with samples (`Comps` 3 for sRGB, 1 for grey, in `Pix`) is a
colour or grey page. `SetPix` puts samples on a page and dithers them
into its rows. A remote that takes only black and white gets the
dithered rows.

- With ECM, the DIS offers JPEG (bit 68) in colour (69), 12 bits (71)
  and without subsampling (73). It also offers other illuminants (74)
  and gamuts (75), T.43 (36, plane interleave 37) and sYCC JPEG (127).
- The sender sends a page in T.43 when it has few colours or few grey
  levels, else in JPEG. Few is a palette of at most 4096 colours, or at
  most 16 grey levels. A colour page goes in grey when the remote has no
  colour. The page goes at 200 by 200 pels an inch. A page in another
  coding than the last goes after EOM, with a new DCS.
- JPEG pages are 8-bit CIELAB, or 12-bit CIELAB (`JPEGBits` 12) or
  sYCC (`JPEGYCC`) when the remote takes them.
- The receiver decodes the page to sRGB or grey samples, A4 wide.
- `NoColour` and `NoT43` limit the coding. `Status` gives `JPEG`,
  `JPEGBits`, `JPEGYCC` and `T43`.

### T.44 pages

`fax/t30mrc.go` sends and receives pages in T.44 (mixed raster
content) with ECM, as `dsp/t30.cpp` does.

- The DIS offers T.44 up to mode 4 (bits 80, 88, 92 to 95), MRCbw
  (bit 115) and image layers in YCC (bit 119). For mode 4 it also
  offers T.45 (bit 116), SharedDataMemory level 1 (bit 118) and T.89
  profiles 2 and 3 (bit 124).
- The sender sends a colour or grey page in T.44 when all of these are
  true: the remote takes it, the page has too many colours for T.43, and
  `t44.Worth` finds enough text. The mask is in T.85 when the remote has
  it, else MH. The mode is the highest that both machines have.
- With `MRCBW`, a black and white page goes in MRCbw (the mask alone).
  A page at standard resolution goes at fine, each row two times.
- With `MRCYCC`, the image layers go in YCC when the remote takes it.
- The receiver keeps the shared data of a document until EOP or EOM.
- Mode 4 needs three items in the DIS of the remote: T.45 (bit 116, not
  for MRCbw), a SharedDataMemory level (bits 117 and 118) and T.89
  profile 2 (bits 124 to 126). Else the mode is 3. `MRCJBIG2` gives the
  lossy JBIG2 coding of the masks (`t44.JBIG2Match` and others).
- `NoMRC` and `MRCMax` limit the coding. `Status` gives `MRC`,
  `MRCMode` and `MRCYCC`.

### Binary files

With `BFT` and ECM, the DIS offers binary files (bit 53, T.434). A
`t4.Page` with `File` (the octets of a BINARY-DATA message) is a
binary file. The file goes in the ECM frames as it is, with a short
last frame, after EOM and a DCS with bit 53. The receiver gives each
whole message to `PageReceived` as the `File` of a page: a file can
take more than one page, and a page can hold more than one file. A
file that the remote cannot take (no BFT, or no ECM) is left out.
`Status` gives `BFT`, `Files` and `FilesLeftOut`.

`fax/t434` encodes and decodes the BINARY-DATA message. The encoder
writes the protocol version, the file name, the time of the last
change, the size, the media type and the contents. The decoder takes
these in any order, with definite and indefinite lengths and strings
in pieces, and skips the other attributes.

`fax/hdlc.go` sends and receives HDLC frames: flags, bit stuffing and
the FCS of `link.FCS16`.

### Polling, addresses and non-standard frames

`fax/t30poll.go` has these parts of `dsp/t30.cpp`:

- Polling (T.30 5.3.6.1.4). An answering machine with `Polled` sets
  DIS bit 9. A calling machine with a host gets the DIS, then calls
  `Poll` in place of the DCS: it sends CIG and DTC and receives the
  document. The polled machine takes the DTC as the DIS and sends.
  After EOM the poller sends a DIS again. Its X bit makes the DIS the
  same octet as a DTC, so a polled machine in CNG takes it as the DIS.
- V.34 polling. A calling machine with `V34Poll` says in V.8 that it
  polls, not that it sends. The polled machine then sends on the
  primary channel, and `Poll` sends the DTC on the control channel.
- The subaddress, selective polling and password frames. With the
  DCS, the sender sends SUB (`Sub`) and SID (`Pwd`) when the DIS has
  bits 49 and 50. With the DTC, the poller sends SEP (`Sep`) and PWD
  (`Pwd`) when the DIS has bits 47 and 50. `TakeSub`, `TakeSep` and
  `TakePwd` set those bits in our DIS or DTC, and `Status` gives what
  came.
- The non-standard frames. `NSF` (or `SetNSF`) goes as NSF with the
  DIS, NSC with the DTC and NSS with the DCS, 90 octets at most.
  `Status` gives the remote's NSF, NSC and NSS.

### Procedure interrupts

T.30 5.3.6.1.6 and .7, and A.6 with ECM. A host calls `Interrupt`
(PIP, or PIN with `pin`) before the next post-page command or
response:

- Sending: the next command is PRI-MPS, PRI-EOM or PRI-EOP (with ECM,
  the PPS of the page's last block has it). A PIP or PIN to it stops
  both machines.
- Receiving: the next response is PIP or PIN. A sender with
  `Interrupts` answers with its PRI-Q, and both machines stop. A sender
  without it goes on as after MCF or RTN, or ends the call. A DCN after
  our PIP or PIN gives `Status.Interrupt` 3.

A receiver with `Interrupts` waits for its host after a PRI-Q
(`EvPost` 3 to 5, `WaitResponse`, T3 at most). `HoldPost` makes it
wait so after each good page too. At `Resume` it answers PIP or PIN if
the host called `Interrupt`, else MCF or RTN. A stopped machine sends
`EvInterrupt` and waits with no time limit (`WaitResume`). `Restart`
starts phase B again: `answer` sends our DIS and receives, else the
machine waits for the remote's DIS and sends.

### The recording length and double-sided pages

- `RecLength` sets the lengths that our DIS offers (bits 19 and 20):
  unlimited, A4, or A4 and B4. The sender's DCS takes the longest that
  the DIS offers. `Status.Length` and `Status.RemoteLength` give them.
- `Duplex` offers double-sided pages (bits 113 and 114): 1 the
  alternate mode, 2 the continuous mode too. The sender puts its mode
  in the DCS when the DIS has it. `Status.Duplex` gives the mode of the
  call.

### Fax over T.38

The `t38` package is a port of `dsp/t38.cpp`:

- `IFP.Encode` and `Decode`: the IFP packets in the basic aligned PER
  of Annex A, in the encoding of the 1998 version (T38FaxVersion 0)
  and of the 2002 version (1 to 3). `Reverse` changes the bit order of
  HDLC data between T.30 and T.38.
- `UDPTLTx` and `UDPTLRx`: UDPTL with no error recovery, with the
  packets before for redundancy, or with the parity FEC of Annex C. The
  receiver gives each packet once, in order. It makes lost packets again
  from the redundancy or the FEC. It finds the order of the FEC messages
  of the far end (Annex C, or spandsp and Asterisk).
- `TPKTEncode` and `TPKTRx`: TPKT on TCP (7.1.3). `RTPTx` and `RTPRx`:
  RTP (9.2).
- `LocalTCF`, `UDPECAnswer` and `UDPECTx`: the SDP values
  T38FaxRateManagement and T38FaxUdpEC (Annex D).

With `Config.T38` the fax machine (`fax/t30t38.go`) runs on IFP
packets, as a T.38 terminal. `Config.T38Tx` takes its packets,
`Machine.T38Rx` takes the packets that come, `Machine.T38Lost` tells of
a lost packet, and `Machine.T38Time` lets time go by in place of
`Process`. `Machine.SetT38` changes a call from audio to T.38 (or back)
after a re-INVITE.

- Each transmission is a no-signal indicator and 75 ms, the indicator
  of the modulation and the time of its training (V.21: one second of
  flags), then its data, paced as the modulation sends it. HDLC frames
  go without their FCS. The last data has the end of the signal.
- The receiver takes a sig-end or a no-signal as the end of the
  carrier: the end of the TCF, of the page or of the ECM block.
- A lost packet spoils the HDLC frame that it was in: ECM asks for the
  frame again with PPR, and the timers repeat a V.21 message.
- `Config.T38LocalTCF` is method 1 (localTCF): no TCF goes over T.38,
  and the receiver sends CFR at once after the DCS.
- An ECM block has HDLC data only: T.4 data that comes in an ECM block
  is late (the end of a TCF that the redundancy made again after a
  burst of lost packets). It does not end the block. The C++ machine
  ends the block on it.

V.34 half-duplex over T.38 (T.38 clause 10, `fax/t38v34.go`) is a port
of `T38V34` of `dsp/t38.cpp`. With `Config.T38V34`, ECM and a
T38FaxVersion of 3 or more, the machine runs as on V.34 half-duplex on
the audio. But its modem sends IFP packets. The packets carry the ANSam
indicator in place of CED, V.8's CM and JM, and the rate of the primary
channel. They also carry the HDLC frames of the control channel and of
the primary channel. A remote without it sends CED or V.21 when we
call, or no CM in 6 s when we answer. Then the call goes on with V.21
and the fax modulations.

#### The T.38 gateway

`fax.Gateway` (`fax/t38gw.go`) is a port of `dsp/t38_gateway.cpp`. It
connects a fax machine on the audio of one call leg to a T.38 end on
the other leg. It is not a fax machine: the two ends do T.30 between
them.

- `Gateway.Audio(in, out)` takes the audio from the fax machine and
  gives the audio to it. The time goes by with the samples.
  `GatewayConfig.T38Tx` takes each IFP packet when it is due.
- `Gateway.T38Rx` takes each IFP packet from the T.38 end.
  `Gateway.T38Lost` tells that UDPTL lost a packet.
- From the audio to T.38: the V.21 receiver is always on. Four flags
  give the V.21 preamble indicator. Each good frame goes as HDLC data
  with FCS-OK. After a DCS from the audio, a fast receiver runs at the
  rate of the DCS. Its bits go as T.4 data in parts of 20 ms, or as
  HDLC frames with ECM. CNG and CED give their indicators.
- From T.38 to the audio: an indicator starts the transmitter of its
  modulation, or a tone. V.21 frames go to the audio while their
  octets come. ECM frames wait until they are complete, and flags go
  out in the meantime. T.4 data waits until 100 ms of bits are there;
  zeros go out before them. A late bit gives a zero and counts in
  `GatewayStatus.Underruns`.
- The gateway reads the frames that go through it. In the DIS and the
  DTC it removes the V.8 bit (no V.34 over T.38). With
  `GatewayConfig.NoECM` it removes ECM, and with `GatewayConfig.MaxBps`
  it removes the faster modems. From the DCS it knows the rate, ECM
  and the direction of the pages. `GatewayStatus` tells the rate, the
  pages that the receiver confirmed (MCF), the idents and the end of
  the call (DCN).
- While a signal goes to the audio, the receivers get silence (T.30 is
  half duplex).

Known problem (also in the C++ machine): when a relay between the
machines numbers the packets again (Asterisk's UDPTL on each side), a
lost packet leaves no gap in the sequence numbers. An ECM frame that
lost some of its data then comes with FCS-OK. The receiver finds a
short frame in the middle of a block, and a bad MH or MR row, but not
an MMR page with wrong data.

### V.34 fax (T.30 Annex F)

`Config.V34` (with `Config.ECM`) offers half-duplex V.34 in V.8.
`Config.V34MaxBps` limits the rate of the primary channel. The port is
of the half-duplex parts of `dsp/t30.cpp`, in `fax/t30hdx.go`.

- The modem (`pump.V34Hdx`) has the line from the start. The answerer
  sends ANSam in place of CED. The caller sends CM in place of CNG, and
  listens for a DIS on V.21 at the same time.
- When V.8 finds no V.34 fax at the other end, the machine removes the
  modem. The call goes on with V.21 and the fax modulations: the
  answerer sends its DIS, and the caller waits for the DIS.
- Once the control channel is up, all messages go on it as HDLC frames.
  The answerer sends its DIS with bit 6 (V.8 capabilities) set.
- The DCS has no rate bits and there is no TCF: the CFR follows the
  DCS at once. The rate is the modem's. Without ECM the call ends.
- The source (the sender, or the polled machine) sends each ECM block
  on the primary channel (`Primary`). When the block's bits are out,
  the control channel comes back and the PPS follows. The recipient
  ends the block when the primary channel stops.
- After the fourth PPR for a block the sender sends EOR, not CTC: the
  V.34 rate is not the rate of a DCS.
- `Status.V34` tells that the pages went on V.34, and `Status.Bps` is
  the rate of the primary channel.

## V.34 data mode

`v34` is a port of the data mode of `dsp/v34_data.cpp` (section 9 of
V.34). It works on symbols, not on line samples. The pump that sends
and receives the symbols comes later in phase 5.

- `Params.Init` gives the parameters of one direction from the symbol
  rate and the data rate (Table 10/V.34): the frame sizes, the rings,
  the switching pattern and the point spacing at the power of the
  training signals. `SetPrecoder` and `SetNonlinear` add the options
  from the remote's MP sequence.
- `DataTx.Symbol` gives the next symbol. Each 8 symbols are a mapping
  frame: scrambled bits, the auxiliary channel bit, the shell mapper,
  the differential encoder, the trellis code, the superframe sync
  (the inversions of Y0), the precoder and the non-linear encoder.
- `DataRx.Symbol` takes an equalized symbol and gives the tentative
  decision for the equalizer. The Viterbi decoder is 32 4D symbols
  behind. The receiver undoes the precoder with its own copy. The pump
  undoes the non-linear encoder before the receiver.
- `MP.Build` and `MP.Parse` make and read the MP frames, with their
  CRC. Bit 34 asks for V.FC's data mode (D-Modem's own).
- `Params.VFCInit` gives V.FC's data mode: frames of 8 symbols, some
  of them one bit short, the shell mapper of V.34, and V.32's 8 state
  code or a 32 state code. The C++ modem took it from the firmware of
  a Courier V.Everything.

The Viterbi decoder adds, compares and selects one group of states at
a time, as the C++ decoder does. When two paths have the same metric,
it keeps the same path as the C++ decoder.

## V.8

`pump/v8.go` and `pump/v34.go` are a port of the V.8 part of
`dsp/dp_v34.cpp`. The pump has the IDs `V8` and `V34` (`+MS=V34`). It
runs at 9600 Hz, as the C++ pump does, with a resampler of 6/5 and 5/6
between it and the 8000 Hz line.

- The answerer sends 200 ms of silence and then ANSam: 2100 Hz with a
  15 Hz amplitude modulation of 20% and a phase reversal each 450 ms.
  It waits 5 s for CM. When it hears V.32's AA tone (1800 Hz) for
  200 ms, the caller does not do V.8: it falls back.
- The caller waits for the answer tone, measures its amplitude
  modulation for 500 ms, and sends CM 1000 ms after the start of the
  tone. It sends CJ when it receives the same JM two times.
- CM and JM go on V.21 (channel 1 and channel 2) with the octet
  sequences of V.8. The pump makes the call function, the modulation
  octets and the protocol octets from its options, and finds the
  common modulation in the remote's octets, as the C++ pump does.
- At the end, the pump hands over to the modulation that both sides
  have: V.34 when both modems have it, else V.32bis or a slower
  modulation with automode on. Without V.8 on the other side, the pump falls
  back to V.32bis (automode) or to Bell 212A after a 2225 Hz tone.

The frequency of our ANSam (`ansamHz` in `pump/quirks.go`, as
`ansam_hz()` of the C++ pump):

1. `DSP_V8_ANSAM_HZ`, from 2085 Hz to 2115 Hz (V.25's tolerance). The
   pump does not use a value out of that range.
2. 2090 Hz with the quirk `fritzbox` (`AT+QRK`, `DMODEM_QUIRKS`,
   `Registers.Quirks`). An AVM FRITZ!Box replaces ANSam from 2094 Hz to
   2106 Hz with a plain 2100 Hz tone, on calls between an analogue or
   ISDN port and VoIP.
3. 2100 Hz, as V.8 specifies.

`DMODEM_QUIRKS` and `AT+QRK` accept names (any case) or numbers.
A comma, a space or a `+` separates them in `DMODEM_QUIRKS`. In
`AT+QRK`, a name that is not a quirk gives `ERROR`.

A fax call offers V.34 half-duplex in CM (see "Half-duplex V.34 for fax").
x2 has its own paths in phase 2 (see x2). K56flex
runs V.8bis before V.8 (see K56flex). Go has no call progress, so the caller detects
the 2100 Hz tone itself.

## V.34 phase 2

`pump/v34p2.go` and `pump/v34cc.go` are a port of phase 2 of
`dsp/dp_v34.cpp` (11.2/V.34). Phase 2 starts 75 ms after CJ.

- The control channel is DPSK at 600 baud: the caller sends on
  1200 Hz, the answerer on 2400 Hz. The receiver is non-coherent. It
  has a filter of one symbol at each of the 16 sampling phases, and it
  looks for the INFO frames at each phase.
- Each modem sends INFO0, then its tone (A or B). The tone reversals
  give the round trip delay.
- Each modem sends L1 (160 ms, 6 dB up) and L2, and analyses the
  remote's L2 (`v34.Probe`). The analysis gives the signal to noise
  ratio at each symbol rate, the data rate that it permits, and the best
  pre-emphasis. The analysis takes away a frequency offset, a hum under
  the band and a slow phase jitter, as the C++ analysis does.
- The caller sends INFO1c: the rates that it can receive at each
  symbol rate. The answerer chooses the symbol rates and sends INFO1a.
- The recovery of a lost INFO0 (11.2.2/V.34) and of a lost INFO1c
  (INFOMARKS) are ported.
- An L1 before the answer to our B-bar: after phase 2's INFO0 recovery,
  a USR 5637 sends tone A for about 290 ms and then L1. It sends no
  A-bar and does not wait for our B-bar. Our caller takes L1 also in its
  tone B and B-bar once the INFO0s are in (`l1EarlyState`). It is then
  silent, and it measures no round trip from a reversal. It measures the
  probe on L1 (30 to 150 ms), because our tone B cuts the remote's L2
  short. It sends tone B 155 ms after the start of L1. After its own L1,
  it calculates the round trip from the remote's tone A, which comes 465
  ms after our L1. `v34Pump.earlyL1` makes our answerer send such an L1
  for the tests, as `DSP_V34_EARLY_L1` of the C++ pump does.

## V.34 phases 3 and 4 and the data mode

`pump/v34p3.go` is a port of the phase 3 and 4 states of
`dsp/dp_v34.cpp` (11.3 and 11.4/V.34). `v34/tx.go` and `v34/rx.go` are
a port of the primary channel of `dsp/v34_modem.cpp`.

- The answerer waits 125 ms, then sends S, S-bar, PP, TRN (5120
  symbols) and J until the caller's S. The caller's receiver trains on
  this signal: it finds the start of PP, solves the equalizer by least
  squares on PP, and then adapts it on TRN.
- The caller then sends the same sequence, and J until the answerer's
  S of phase 4. J tells the remote to send TRN on 4 or on 16 points.
- In phase 4, each modem sends TRN, then MP. The mse of the training can
  lower the rate that the probing gave. The highest rate of `+MS` and
  the rate of an MNP 10 shift also limit it. MP gives the highest data
  rate in each direction and the trellis code (64 states). It also gives
  the precoder's taps when the precoder gains 1 dB or more.
- Each modem acknowledges the remote's MP, sends E, and starts the
  data mode at the fastest rate that both MP sequences allow.
- In data mode, the pump ends the call (`Error`) in three cases: the
  remote's signal stops for 30 ms, the mse stays high for 1 s, or the
  remote starts a renegotiation.

### The echo canceller

`dsp.EchoV34` is a port of V34Echo. It has a near part (256 taps,
27 ms) and a far part (256 taps). Each modem trains its canceller while
it sends its own phase 3 sequences, because the remote is silent then.
After the training, the canceller keeps its taps. If it took less than
6 dB away (a 4-wire line), it turns off.

- The far part: while the canceller trains, a search correlates the
  received signal with our signal at each delay past the near part.
  The far part covers the strongest echo that it finds.
- The far echo can roll in phase when the network has a frequency
  offset. A second order loop follows the roll during the training,
  and the phase goes on at that rate in the data.
- The caller does not train while its receiver still decodes the
  remote's J. Phase 3's TRN can go on for longer while a far echo that
  was found late trains.
- For the V.90 analogue modem, the canceller also keeps the samples of
  its training (2 s at most). At the end of the training, `LsSolve`
  solves the least squares problem of the near part, and its taps
  replace those of NLMS when they take more away.

The first search (1504 samples into our sequences) falls on PP, which
repeats each 48 symbols. The search can then take that period (about
290 samples at 3429 baud) for a far echo, and a real far echo that comes
later is not found. The C++ canceller does the same: both log "far
echo at 289 samples" on the same line. The port keeps this behaviour.

### Retrains and rate renegotiation

`pump/v34rt.go` is a port of V34Retrain of `dsp/dp_v34.cpp` (11.5 and
11.6/V.34).

- A retrain: the modem sends silence for 70 ms, then phase 2 again
  from tone A or B. The INFO0 frames stand. The modems probe the line
  again and train phases 3 and 4. The link layer goes on: there is no
  new `Connect`.
- The other modem retrains when it hears tone A or B in the data, or
  when the data signal stops for 30 ms. The detector ignores the echo of
  our own tone and 1800 Hz.
- A retrain that does not end in 15 s starts again, two times. Then the
  call ends. Four retrains in a row for a lost INFO1c end the call too.
- A rate renegotiation: S, S-bar, TRN, then MP with the new rate that
  the modem can receive, MP', E and the data. The equalizers stay as
  they are. The modem that receives the remote's S in the data answers
  with its own renegotiation.
- The data mode asks for a change from the mse:
  - a lower rate when the mse is high for 300 ms
  - a retrain in its place when the line got much worse, or when the
    rate is already the lowest
  - a higher rate when the mse leaves room for 10 s
  - a retrain on errors for 1 s.
- `hooks.V34RetrainMs`, `hooks.V34RenegMs` and `hooks.V34RenegTo` start
  a retrain or a renegotiation in a test, as `DSP_V34_RETRAIN` and
  `DSP_V34_RENEG` do in the C++ modem.

### Retrains and renegotiations on request

`ATO1` goes back online with a retrain, and `ATO3` with a rate
renegotiation, as in the C++ modem (V.250, and Rockwell's `O3`).
`Modem.LinkReq` does the same. The modem sets `Runtime.LinkReq`, and the
pump starts the change at its next block of the data mode:

- V.32bis and V.61: a retrain or a rate renegotiation. V.32 has no
  renegotiation: it retrains.
- V.34: a retrain, or a renegotiation to the rate that the mse of the
  data mode allows, within the highest rate.
- V.90 and V.92: a retrain; the renegotiation of the digital modem
  (V.90), of the PCM upstream (V.92), or of the analogue modem.

For other modulations the request has no effect, and the call goes on.
`ATO2` gives `ERROR`.

### The cleardown

When the local side hangs up in data mode, the pump ends the call with
a cleardown (11.7/V.34), as the C++ pump does:

- `Pump.Hangup` returns the most time in ms that the pump may still
  need (0 for the other pumps). The modem keeps the call up for that
  time. The pump returns `Error` when the cleardown is done.
- 50 ms after the hang-up (the link's last frames go first), the pump
  sends S, S-bar, then MP with no rates until the remote's MP, then
  MP'. It ends when the remote's MP' is in and whole MP' sequences of
  its own went out, or when the remote's signal stops for 30 ms.
- The remote's MP with no rates is its cleardown: the pump answers it.
- When the remote's link releases (V.42's DISC), the modem tells the
  pump that the call ends, as on a hang-up. The DISC usually reaches
  the other modem before the cleardown starts: it then starts its own,
  and the two meet.

Modem-on-hold (V.92) is in the V.92 sections below.

### Half-duplex V.34 for fax

`pump.NewV34Hdx` makes the half-duplex V.34 modem of a fax machine
(clause 12/V.34, T.30 Annex F). It is a port of the half-duplex parts
of `dsp/dp_v34.cpp` and of `dsp/v34_cc.cpp`. The fax machine (the
host, `pump.HdxHost`) gives and takes the bits of the two channels and
gets the events.

1. V.8 with a fax call's CM: the call function says if the caller
   sends the document or polls. The modem that sends is the source;
   the other is the recipient. Both must offer V.34 half-duplex.
2. Phase 2 one way: the source sends L1 and L2. The recipient chooses
   the symbol rate and the carrier from them and sends INFOh.
3. Phase 3: the source sends S, S-bar, PP and TRN (the length that
   INFOh asks for, about 1.5 s). The recipient trains on them.
4. The control channel (`v34.CcTx`, `v34.CcRx`): 1200 bit/s both ways,
   600 symbols/s, the caller on 1200 Hz, the answerer on 2400 Hz with a
   guard tone. PPh, ALT and the MPh sequences agree on the rate of the
   primary channel; E starts the data. The modem returns `Connect`.
5. When the host calls `Primary`, the source stops the control channel
   and sends S, S-bar, PP, B1 and the host's bits on the primary
   channel until `GetBit` returns -1. Then both modems go back to the
   control channel with Sh, S-bar h, ALT and E.

The transmitter sends one MPh at least before E. The remote's MPh can
come before our MPh starts, and the remote waits for our MPh.

At the start of the signal, the control channel's receiver sets the
phases of its loops (`CcRx.acquire`). The timing loop does not move
from a point half a symbol from the correct phase. The carrier loop
does not move from a point between two constellation points, because no
decision there is good enough to adapt on. Line noise moves the loops
from these points. On digital silence (samples of exactly 0, as G.711
can give), the loops can stay there, and the start-up fails.

- Symbols 9 to 16 of the signal: if the power between the symbol
  instants is higher than the power at the symbol instants, the timing
  moves half a symbol.
- Symbols 17 to 24: the symbols to the fourth power give the carrier's
  phase error. An error of more than 22.5 degrees is corrected at once.
- If the signal stops before it has its level, or a signal that is 4
  times stronger comes before PPh or Sh, the receiver starts again. The
  first signal was the end of another signal, or noise.

The C++ modem has the same change (D-Modem pull request 360).

## V.FC

`pump/vfc.go` and `pump/vfctab.go` are a port of `dsp/dp_vfc.cpp`:
Rockwell's V.FC, as the DSP of a USRobotics Courier V.Everything sends
it. The pump has the ID `VFC` (`+MS=VFC`). It has its own start-up, in
four phases:

1. The answerer sends ANS (2100 Hz). The caller sends 800 Hz for
   300 ms, 1.43 s after ANS started. The answerer stops ANS when it
   hears the tone.
2. Both sides send at 800 baud, full duplex, with differential QPSK:
   reversals, a probe, then 40-bit messages. The type 0 message has the
   symbol rates of the side. Each side sends until it has the last
   message of the other side.
3. Both sides use the highest symbol rate that the two have (2400 to
   3429 baud). The answerer trains the receiver of the caller (S,
   S-bar, a 2-phase and a 4-phase training, ones, zeros). Then the
   caller trains the receiver of the answerer.
4. Both sides send at the same time: a short training, a table, the
   rate mask (the data rates that the side allows) and the final rate
   word. Each side sends at the highest rate in both masks. Then the
   data starts, in the data mode of `v34/vfc.go`.

The receiver finds the known training by the correlation of the last
24 symbols with the 2-phase part. It then turns its carrier phase to the
match and trains its equalizer on the known symbols. After the
training, it decides on each symbol and decodes the differential,
scrambled bits, to find the zeros (phase 3) and the words (phase 4).

The data rates go from 14400 to 26400 bit/s. The pump does not offer
28800 bit/s: the equalized signal is about 30 dB above the noise, which
is not sufficient for that rate, as in the C++ modem. `+MS=VFC,a,min,max`
sets a lower limit, which the other side reads in the rate mask.

The Viterbi decoder of the data mode reads the next state of the trellis
code from a table of 256 entries. This cut the time of one second of
data, both sides, from 16.6 ms to 10.5 ms.

## HST

`pump/hst.go` is a port of `dsp/dp_hst.cpp`: the USRobotics HST
modulation of the Courier. The pump has the ID `HST` (`+MS=HST`). It
is asymmetric:

- The forward channel goes from the answerer to the caller: 2400 baud
  on 1800 Hz, at 4800 to 16800 bit/s. 4800 bit/s is differential QPSK.
  7200 to 14400 bit/s use the points of V.32bis with its 8-state
  trellis code. 16800 bit/s uses its own 256 points
  (`dsp.HSTPoints16800`, from `dsp/qam_tables.cpp`).
- The back channel goes from the caller to the answerer: 8-PSK at
  200 baud on 350 Hz. Every second symbol is silent, thus it carries
  300 bit/s.

The start-up is the one of the C++ modem when it has no error
correction (`\N0`):

1. The answerer sends ANS, then trains the caller at 4800 bit/s.
2. The caller starts its back channel. After 1200 symbols, it asks for
   the rate that its signal to noise ratio allows (and not more than
   `+MS` permits). The request is the 16-bit word
   `0x7e | r<<8 | (^r&0xf)<<12`.
3. The answerer uses the lower of that rate and its own limit, and
   sends the training at that rate.
4. The caller compares the symbols after the training with the training
   of each rate. The rate with the smallest error is the rate of the
   answerer.

In step 4, a symbol is "off" the 4800 bit/s training in two cases. Its
decision is not the expected point. Or its distance from that point is
more than 10 times the measured noise power (minimum 1.0). Some 9600
bit/s points decide to the same 4800 bit/s point. Without the distance
test, a C++ caller found the change of a Go answerer about 13 symbols
late. It then selected 4800 bit/s. The C++ modem has the same change
(D-Modem pull request 362).

The C++ modem reads past the end of the 4 points of 4800 bit/s when it
starts its Viterbi decoder. The Go pump starts the decoder only at
7200 bit/s and higher.

### The start-up of a Courier

With `+MS=HST` and V.42 (the default), the Go modem starts HST as a
Courier does, and as the C++ modem does:

1. The call starts with V.22bis. The link starts LAPM.
2. Both XIDs have HST in their user data subfield: "HST" (PI 0xff), its
   capability (PI 0xc0: the options, then the forward rates that `+MS`
   permits, bit 2 for 4800 bit/s up to bit 7 for 16800 bit/s), and a
   PI 0xf1 of 6 (`link.Config.HST`).
3. When both sides offer HST, the start rate is the first rate in both
   offers, in this order: 9600, 7200, 4800, 12000, 14400, 16800 bit/s.
4. The caller sends a DM with the 16-bit FCS in place of the SABME. When
   the DM is out (the caller) or received (the answerer), the link tells
   the modem (`link.Owner.HST`). 50 ms later, the HST pump replaces
   V.22bis. Both sides know the rate (`Runtime.HSTStart`), thus the pump
   sends no rate request.
5. When the HST pump connects, the link of HST starts (`link/hst.go`).

The link of HST uses HDLC frames without an address. The first octet
is the type: data, data with an acknowledgement, short data, RR, REJ,
the ask to turn the channels around, and its grant. Go back N with a
window of 8. The caller, on the back channel, asks to turn the channels
when its DTE has data. The answerer grants it when its frames are out
and its DTE has nothing more, or after 32 frames. Then the link tells
the pump (`link.Owner.HSTTurn`, `Runtime.HSTTurns`), and the two sides
change channels and train again. When nothing comes after a grant, the
side that granted turns the channels back. The link has no compression,
and `CONNECT` shows `HST HST NONE`.

The C++ modem showed `V42bis` in `CONNECT` on the link of HST, because
the XID before it agreed V.42bis. The C++ modem now shows `NONE` too
(D-Modem pull request 362).

## V.90 digital modem

`v34/v90.go` is a port of `dsp/v90.cpp`: the PCM transmitter of the
V.90 digital modem. From phase 3 on, the digital modem sends G.711
codewords at 8000 Hz. The transmitter gives their linear values, thus
the encoder of the network gives the same codewords back. A codeword
has the name of its Ucode (Table 1/V.90): 0 is the smallest magnitude,
127 the largest.

| Part | What it sends |
| --- | --- |
| `V90Tx` phase 3 | Sd and Sd-bar, TRN1d (UINFO with the signs of scrambled ones), Jd and Jd' (bits in the signs of UINFO), and the DIL that the Ja of the analogue modem asks for (`V90DilDesc`) |
| `V90Tx` phase 4 | Ri and Ri-bar, then the encoder |
| `V90Encoder` | The data mode encoder of 5.4/V.90: the modulus encoder, the mappers, the sign coding and the spectral shaper with its look-ahead, on the constellations of the CP of the analogue modem (`V90Cp`) |
| `V90Tx` V.92 | QTS, QTS-bar and ANSpcm of the short phase 1, Jp, SCR, Rd and Rf |

`V90MPBuild` makes the MP of the digital modem (Table 16/V.90).

The spectral shaper decides the signs of a shaping frame from the
frames that follow it (the look-ahead, 0 to 3 frames). It tries each
rule sequence, as the C++ modem does. With shaping frames of 2 symbols
and a look-ahead of 3, one second of the downstream takes 2.7 ms
(`BenchmarkV90Enc`), with no allocations.

### The digital modem in the V.34 pump

`pump/v90.go` is a port of the P3D and P4D states of `dsp/dp_v34.cpp`.
`AT+MS=V90` makes the V.34 pump offer V.90 as the digital modem in
V.8. The pump is then the server end on a digital line: the network
must give its G.711 codewords without change (D-PBX does this).

1. V.8: the CM or JM of an analogue modem has V.90. We call or answer.
2. Phase 2: the pump takes the part of the V.34 caller, also when it
   answers. Its INFO0 is INFO0d (Table 7/V.90): the powers and the law
   of the network. The INFO1a of the analogue modem has symbol rate 6
   downstream (PCM) and the Ucode of the 2 point training (UINFO).
3. Phase 3: the V.34 receiver finds the Ja of the analogue modem (its
   DIL descriptor) in place of J. 50 ms later, the pump sends Sd,
   Sd-bar and TRN1d (1 s), then Jd until the S of the analogue
   modem, then Jd' and the DIL until its second S-bar.
4. Phase 4: Ri until CPt. Then the encoder runs on the constellations of
   CPt: TRN2d, our MP (the upstream rate from the mse of the training,
   and the precoder) until a CP with its acknowledgement. Then Ed, B1d
   and the data on the constellations of CP. The upstream data mode
   starts at the E of the analogue modem.
5. When the analogue modem asks for silence after Ed (CPs), the pump
   sends Rt and MP again after its next CP.

`v34.SyncFrames` finds the Ja and CP frames in the received bits: they
start with the sync of MP and their headers give their lengths.
`v34.PcmFrames` makes the data frames of the encoder in the order of
phase 4. Its host gives the sequence and the data, so V.92 can use it
too.

The PCM codewords go out at 8000 Hz as they are. The 9600 Hz side of
the pump sends silence. The echo canceller takes the PCM output,
changed to 9600 Hz, as its reference.

In data mode, the tone A of the analogue modem starts a retrain, and
its S a rate renegotiation: Rd, TRN2d, MP and E again (9.6/V.90). The
pump starts its own renegotiation when the upstream errors increase,
or when the upstream has a margin. There is no cleardown in V.90.

### V.92 modem-on-hold

`AT+MS=V92` is `AT+MS=V90` with V.92 in INFO0d (`pump/moh.go`, a port of
`V34Moh`). When the INFO0a of the analogue modem has V.92 too, `CONNECT`
shows `V92`. Modem-on-hold (9.10/V.92) works both ways:

1. The modem that asks starts a retrain with its tone, then sends MHreq
   on the control channel.
2. The other modem answers with MHack and its T1 (Table 33/V.92), or
   with MHnack. The Go modem grants 60 s (code 5) by default.
3. The held modem sends ANSam. The modem that asked comes back with V.8
   as the call modem, within T1. Then phases 2 to 4 run again, and the
   data goes on without a new `CONNECT`.
4. After an MHnack, the modem that asked sends MHfrr (phase 1 again) or
   MHcda (the call ends).

Modem-on-hold also works during the PCM upstream data mode.

| Command | Effect |
| --- | --- |
| `+PMH=n` | 0: we grant a hold (the default). 1: we answer MHnack |
| `+PMHT=n` | The T1 code that we grant (0 to 13, Table 33/V.92; the default is 5, 60 s). `Registers.MohT1` gets it at the call |
| `+PMHR[=s]` | In the online command state of a V.92 call: asks the remote to go on hold for `s` seconds (1 to 960; 10 when not given). `Modem.RequestHold` does the same. Else `ERROR` |
| `+PIG=n`, `+PCW=n` | Kept for `?`, with no effect, as in the C++ modem |

### V.92 PCM upstream

The digital modem receives PCM upstream (Clause 8/V.92) from the
analogue modem (`v34/v92*.go`, a port of `V92Up` in `dsp/v92.cpp`, and
`pump/v92.go`, the `v92upPart` mixin of the pump):

1. INFO1d offers PCM upstream. INFO0d offers the short phase 2 when the
   call is not a retrain. With the short phase 2, the pump goes from
   tone B to INFO1a without the probing.
2. When INFO1a asks for PCM upstream, the pump stops the 9600 Hz side.
   All of phase 3 and the data mode run at 8000 Hz, sample for sample.
3. Phase 3 and phase 4 (Figure 9/V.92): Ru, two TRN1u, Ja with the
   upstream rate mask, CPt, TRN2u, the CPd of the Go modem, CPu, SUVu
   and CPus. The echo canceller trains while the Go modem sends and the
   other modem is silent.
4. CPd has the precoder (8.4.1/V.92), and with INFO1a's sections, the
   prefilter (8.4.2/V.92). The design of the Go modem finds the
   prefilter, then the fastest rate that has a margin through the
   channel and the codec of the network. It simulates the echo of its
   own signal as noise.
5. In the data mode, the receiver decodes the trellis code (16, 32 or 64
   states), the modulus encoder and the slip of the network's clock.

The Go modem also starts and follows these changes in the data mode:

- Renegotiation (Rt from the remote, or the Go modem's own when the
  errors increase or there is a margin). A new CPd sets the new rates.
- Fast parameter exchange (8.6/V.92): a new CPd without a new
  training.
- A retrain of the remote (tone A), then a new phase 2.

When the design fails before the data mode, the Go modem retries once
without the prefilter. If that also fails, it retrains without PCM
upstream (V.90).

### V.92 quick connect

The digital modem answers the quick connect of the analogue modem
(9.2.4/V.92, `pump/qc.go`, a port of `V34Qc`):

1. The analogue modem sends QC1a in place of CM, during our ANSam.
2. The Go modem sends QCA1d on V.21's channel 2, then 75 ms of silence.
3. The Go modem sends QTS, QTS-bar and ANSpcm at -12 dBm0. The start of
   QTS sets the data frame alignment of all the PCM signals that
   follow in the call (Sd, and the PCM upstream).
4. The analogue modem sends TONEq when it hears ANSpcm. The Go modem
   stops ANSpcm. When TONEq ends, both modems wait 75 ms and start
   phase 2.

If the analogue modem sends CM after QCA1d, or there is no TONEq in
2 s, the Go modem goes back to V.8. With `hooks.V92NoQC`, the Go modem
does not answer QC1a, and the analogue modem continues with CM.

After the quick connect, the Go modem sends its INFO0d again only when
the INFO0a of the analogue modem comes more than 30 ms after the end of
ours. Then the analogue modem came to phase 2 late and did not receive
ours. The C++ modem has the same rule since D-Modem PR 369. Before it,
the C++ modem always sent INFO0d again. That hid the reversal of the
analogue modem in the frame, and phase 2 did not continue.

## V.91

V.91 connects two digital modems on a digital line with PCM in both
directions, at up to 62666 bit/s each way. Here the line is a G.711 call
between two D-Modems. `v34.V91` is a port of `dsp/v91.cpp`, and
`pump/v91.go` runs it in the V.34 pump (the `V91_RUN` state of
`dsp/dp_v34.cpp`).

### When V.91 runs

| Setting | V.91 in V.8 |
| --- | --- |
| `+MS=V91` (`pump.V91`) | Offered when we call and when we answer |
| `+MS=V90` or `+MS=V92`, S117 0 | Offered only when we answer, as the C++ modem on a digital line. A V.91 caller then gets V.91, a V.90 caller V.90 |
| `+MS=V90` or `+MS=V92`, S117 1 or 2 | Not offered |

V.8 agrees on V.91 when both modems offer it. 75 ms after CJ, both
modems start V.91 on the 8000 Hz line samples. The 9600 Hz side of the
pump stops. `CONNECT` shows `V91`.

### The start-up

Both modems send the same sequence (8.2.1/V.91), and both ask for the
default DIL (Table 5/V.91):

1. Ez: 24 times -Ucode 66.
2. INFO: 62 bits in the signs of Ucode 66, coded differentially, again
   and again. INFO' (bit 28) when the INFO of the remote is in.
3. Eu: 12 zeros. The default DIL follows. If the remote asks for its
   own DIL, J comes first (the DIL descriptor of V.90), then PHIL and
   Em.
4. The DIL (8.4.1/V.90), then scrambled ones until the receiver has
   analysed the DIL of the remote.
5. CP: our constellations (Table 4/V.91), CP' when the CP of the remote
   is in, then Es (12 scrambled zeros) and B1 (two data frames of ones).
6. The data mode: the V.90 encoder with no shaping and 6 sign bits. With
   the control channel (INFO bit 27), each 64th frame has 6 bits of the
   control channel sequence (Table 3/V.91) in its signs.

The receiver records the value of each code and sign of the DIL in each
of the 6 data frame intervals. A code is in the constellation when
three conditions are true. Both of its signs arrive with the same value
each time. The two values are different. No other code arrives with
these values. Robbed bits, a pad, or a conversion between A-law and
mu-law then take codes out of the constellation. The receiver decodes
each symbol as the code with the nearest DIL value. We never ask for or
grant the transparent mode.

### Failures and retrains

| Event | Result |
| --- | --- |
| No INFO' in 1.5 s, or no B1 in 10 s (8.3/V.91) | V.34 from phase 2 on: the caller sends INFO0c, the answerer INFO0a |
| J with a bad CRC, or a DIL with too few codes (less than 15 bits) | V.34 from phase 2 on |
| A remote that wants the transparent mode only | The call ends |
| More than 400 symbols off the constellation in 1 s, or 6 ms on one value (the signal of the remote is gone) | A retrain: INFO again, the receiver starts again |
| The INFO of the remote in the data mode | We retrain too |
| No data mode 10 s after the start of a retrain | The call ends |

`hooks.V91` has the switches for the tests: no offer, the control
channel, a limit for K, a retrain of one side in the data mode, and a
side that sends nothing. The C++ modem also runs V.91 on a 4-wire leased
circuit without V.8 (`AT&L2`). `V91.Init` has this mode, but the Go
modem has no leased line.

## K56flex

K56flex is Rockwell's PCM modem from before V.90. `AT+MS=K56`
(`pump.K56`) offers it. The answerer is the digital modem (the server),
the caller the analogue modem (the client). Both also offer V.90 in
V.8, for a remote without K56flex (with automode off, the caller does
not offer the analogue end of V.90). `pump/k56v8bis.go` and
`pump/k56.go` are a port of `dsp/v34_k56.h`. The blocks are in `v34`:
`k56flex.go` (the data mode), `k56train.go` (the digital modem's
training) and `k56rx.go` (the analogue modem's PCM receiver).

### The start-up

1. V.8bis, before V.8. The digital modem sends CRe (1375 + 2002 Hz,
   then 400 Hz). The analogue modem sends CRd (1529 + 2225 Hz, then
   1900 Hz). The digital modem sends its CL, the analogue modem its MS,
   and the digital modem ACK(1). The messages are HDLC frames on V.21.
   The CL and the MS have K56flex's block in their non-standard field.
2. V.8 for V.34 alone, then phase 2 of V.34. The analogue modem marks
   K56flex in the frequency offset field of INFO1c (1, and bit 3 for
   A-law). The digital modem marks it in INFO1a (1, and bit 2 for
   A-law) when the law is its own. Else both modems continue with
   V.34. The analogue modem sends at 3200 baud.
3. Phase 3. The digital modem sends its PCM training: silence, R,
   TRN1A, TRN1B, TRN1C, Js, then silence. The analogue modem's
   receiver finds R and its reversal, solves its equalizer on TRN1A,
   finds the pad and the robbed bits of the network from TRN1B, and
   reads Js. Then it sends S, S-bar, PP, TRN and a J of 24 bits. The
   third octet of this J has the pad and the robbed bits.
4. Phase 4. The digital modem sends R, TRN2A, MARK and TRN2B. The
   analogue modem sends J', TRN and its MP (the most it can receive).
   The digital modem sends MP and MP', on the grid of TRN1B, then E.
5. The data: K56flex frames of 8 codes down (32000 to 56000 bit/s),
   V.34 up.

### In the data mode

| Event | What the modems do |
| --- | --- |
| The analogue modem's S | A renegotiation: the digital modem sends R, then phase 4 again (TRN2A of 2048 symbols). MP, MP' and E have 1 bit a symbol |
| The digital modem's R | A renegotiation: the analogue modem sends S, S-bar and TRN, then its MP after 4096 symbols of TRN2A |
| The data's error over the limit of the rate (each 500 ms, as SM56) | The analogue modem renegotiates one rate down after 4 checks, up after 17 checks, and retrains after 3 checks over 4 times the limit or after 6 renegotiations down |
| Tone A or tone B | A retrain: phase 2, then phases 3 and 4 again |
| No PCM signal for the carrier loss time (S10) | The analogue modem ends the call |

`hooks.K56` has the switches for the tests: no K56flex, no analogue
modem, and MRe in place of CRe. It also has an analogue modem that does
not know its law, and the highest downstream rate. Last, it has the
digital modem's Js, the robbed bits of the caller's J, and a
renegotiation of one side in the data mode.

## x2

x2 is U.S. Robotics' PCM modem from before V.90. `AT+MS=X2`
(`pump.X2`) offers it. The answerer is the digital modem (the server),
the caller the analogue modem (the client). `pump/x2.go` is a port of
`dsp/v34_x2.h` and of the x2 parts of `dsp/dp_v34.cpp`. The blocks are
in `v34`: `x2.go` (the rate records, the mapper and the server's
training), `x2tables.go` (the rate tables), `x2rx.go` (the client's
PCM receiver) and `x2s.go` (symmetric x2).

### The start-up

1. V.8 for V.34. The client's CM has the x2 mark. The server turns its
   JM's carrier over at each repeat.
2. Phase 2 of V.34. Each INFO0 has the power reduction, a difference of
   6 and CME. The client finds the server's INFO0 and starts x2.
3. After L1, the server waits for the client's marker frame (7 bits,
   0x4d), which the client sends 170 ms after the server's L1.
4. The server sends its PCM training (the segments of `X2Train`) and
   the client's receiver solves its equalizer, finds the pad and reads
   the J words. The client sends V.34 at 3200 baud (S, PP, TRN, J, MP).
   The client's MP has an x2 record: the rates that it can receive.
5. The server sends its record and the start. The client sends E.
6. The data: x2 frames down (up to 54666 bit/s), V.34 up.

### Symmetric x2

When both INFO0 frames have bit 6 of the rates and bit 2 of the
difference, two digital modems use symmetric x2. The answerer sends
tone A for 400 ms. Then each modem sends and receives the G.711 octets
direct at 64000 bit/s (`X2Sym`). If the modems do not get sync, they go
back to phase 2 of V.34.

### In the data mode

| Event | What the modems do |
| --- | --- |
| The client's renegotiation (after 12.7 s, and after a high error) | The client sends its marker and its record. The server changes the downstream rate after the records and 681 ones |
| The server's marker | The server changes the rate from its side: marker, records, the next rate, then 681 ones |

`hooks.X2` has the switches for the tests: no x2, no client, no
symmetric x2 and no hunt for the source. It also has the mask of
symmetric x2, the server's marker time, the highest downstream rate, and
the client's renegotiation time and rate.

## V.90 analogue modem

The Go modem can also be the analogue modem (the client end) of V.90.
On a D-PBX line, it can then call a V.90 server or answer one.

### Which end of V.90

`AT+MS=V90` or `AT+MS=V92` makes the V.34 pump offer both ends of
V.90 in V.8. S117 (`Registers.PcmEnd`, `pump.Config.PcmEnd`) limits
this, as in the C++ modem:

| S117 | The ends that we offer |
| --- | --- |
| 0 | Both. V.8 chooses: when the other modem also offers both, the caller is the analogue modem |
| 1 | The digital modem only |
| 2 | The analogue modem only |

### The PCM receiver

`v34/v90a.go` and `v34/pcmeq.go` are a port of `dsp/v90a.cpp` and
`dsp/pcm_eq.h`: the PCM receiver of the analogue modem.

| Part | What it does |
| --- | --- |
| `reversalSums` | Finds Sd (period 6 at 8000 Hz) and its reversal, Sd-bar |
| `pcmInterp` | Gives two samples for each PCM symbol (16000 Hz) |
| `pcmEq` | The T/2 equaliser: least squares on TRN1d (`dsp.LsqSolve`), then NLMS, with the timing loop on its error |
| `V90Rx` phase 3 | TRN1d, Jd and Jd', and the DIL with its analysis: the level of each Ucode in each frame interval, the pad, robbed bits and the noise |
| `V90Rx` phase 4 | Ri and Ri-bar, TRN2d (the noise and each interval's gain), MP and MP', Ed, B1d; the data mode decoder (the decisions, the modulus decoder, the signs); Rd for a renegotiation |
| `V90ADesignCPT`, `V90ADesignCP` | The constellations of CPt and CP from the measured levels, the noise and the power limit of INFO0d (Table 15/V.90) |

### The analogue modem in the V.34 pump

`pump/v90a.go` is a port of the P3V, P4V and V90A states of
`dsp/dp_v34.cpp`. From phase 2 on the analogue modem takes the part of
the V.34 answerer, also when it calls.

1. Phase 2: our INFO0a, and the INFO0d of the digital modem: the law of
   the network and the most power. The INFO1d of the digital modem
   gives the upstream symbol rate (3000, 3200 or 3429 baud). Our INFO1a
   asks for the PCM downstream and gives UINFO: the loudest Ucode in
   the power of INFO0d, 68 at least.
2. Phase 3: S, S-bar, PP, TRN and Ja (our DIL descriptor: each Ucode
   36 times) until Sd-bar. Then silence while TRN1d trains the PCM
   receiver. S when Jd is in, S-bar after Jd', silence while the DIL
   comes, then S and S-bar.
3. Phase 4: CPt until Ri-bar, ones until TRN2d gives the noise, then
   CP, and CP' when MP is in. E when MP' or Ed is in. The data mode
   starts when B1d is in and our E is out.
4. Data mode: V.34's data encoder upstream, as the MP of the digital
   modem asks for it. The PCM receiver gives the downstream bits.

The PCM receiver takes the line samples at 8000 Hz. The echo
canceller also runs at 8000 Hz on them, with our 8000 Hz output as
its reference. It trains while we send S to Ja, and then the least
squares solution of its near part (`EchoV34.LsSolve`) replaces the
NLMS taps when it takes more away. The 9600 Hz side of the pump has
only the detector of the tone B of the digital modem (a retrain).

In the data mode:

- The Rd of the digital modem starts its rate renegotiation: S,
  S-bar, then CP again on its TRN2d (9.6.2/V.90).
- We start our own renegotiation in two cases. The error of the
  downstream is 2.5 times the noise of the CP for 1 s. Or the error is
  less than half of it for 20 s, and a faster CP is available.
  `hooks.V90ARenegMs` starts one for the tests.
- The PCM signal gone for the carrier loss time (S10) ends the call.

When phase 3 or 4 fails, the pump retrains. After a failure with no
constellations or rates, or after two retrains, the next INFO1a asks
for V.34. After four retrains the call ends.

### V.92 PCM upstream as the analogue modem

`v34/v92atx.go` (a port of `dsp/v92a.cpp`) and `pump/v92a.go` (the P3U
and P4U states of `dsp/dp_v34.cpp`) send PCM upstream (Clause 8/V.92)
to the digital modem. `AT+MS=V92` turns it on, as in the C++ modem.

1. Phase 2: our INFO0a has the V.92 bit. When INFO0d also has it and
   INFO1d offers PCM upstream (bit 70, Table 17/V.92), our INFO1a asks
   for it (Table 18/V.92).
2. Phase 3 (Figure 9/V.92): Ru, Ru-bar, TRN1u, Ja with our upstream rate
   mask, Su, Su-bar, TRN1u again, then CPt and E1u. The PCM receiver
   trains on the downstream at the same time, as in V.90.
3. Phase 4: TRN2u, then the SUVu and CPu sequences that the digital
   modem asks for, E2u and B1u.
4. Data mode: the modulus encoder, the trellis code, the precoder and
   the prefilter of the CPd that the digital modem sent.

The `V92ATx` transmitter makes PAM at 8000 Hz, with the level LU of
3000. Its samples go to the line directly, not through the 9600 Hz
converter. The converter output adds to them, because the end of
INFO1a is still in its filter when phase 3 starts. Its clock follows
the clock that the PCM receiver finds in the downstream.

In the data mode:

- The Rd of the digital modem starts its rate renegotiation, and its
  Rf starts a fast parameter exchange (8.6/V.92).
- We start our own renegotiation when the downstream errors increase.
  We start a fast parameter exchange when the downstream has a margin: a
  new CPu from the data mode error, with no training. `hooks.V92A`
  starts one for the tests.

`CONNECT` then shows `V92`, and the log tells `V.92 connect`.

Known problem (also in the C++ modem): the line between the two modems
can have a G.711 codec. Then the digital modem gets about 130 decisions
in each 1024 data frames near the middle between two points. It also
gets a few bit errors, about 1 in 50000 on a clean line. LAPM sends
again what was lost. The interop tests send linear samples, so they do
not show this. `TestGoToGoV92UpChange` has the codec in its line. When
the digital modem does not offer PCM upstream, or when PCM upstream
fails, the call continues as V.90. `hooks.V92A.NoUp` turns PCM upstream
off (the C++ modem's `DSP_V92A_UP=0`).

### V.92 short phase 2, modem-on-hold and quick connect as the analogue modem

Short phase 2 (9.2/V.92): our INFO0a asks for it when PCM upstream is
on and the call is not a retrain. When INFO0d also has it, we do not
send tone B. We wait for the reversal of tone A after INFO0d, then send
tone B for 40 ms and reverse it. 10 ms after that reversal we send
INFO1a. The log tells `V.92 short phase 2`. Without the reversal in
2.5 s, the pump retrains. The C++ modem's `DSP_V92_SHORT2=0` turns the
short phase 2 off on its side.

Modem-on-hold (Clause 10/V.92): the analogue modem can hold the digital
modem, or be held, in the data mode of V.90 or V.92, as the digital
modem can. The AT commands and the hooks are the same.

Quick connect as the caller (Clause 7/V.92): when `hooks.V92A.QC` is
on, the Go analogue modem sends QC1a in place of CI at the start of V.8.
When the digital modem answers with QCA1d, the pump waits for TONEq,
the end of ANSpcm and the gap, and starts phase 2 at once (with or
without PCM upstream). Without QCA1d, the call continues with V.8. The
C++ modem sends QC1a only on analogue lines or with `DSP_V92A_QC`.

## Loop tests

The Go modem has V.54's loop 2 (the remote digital loop) in a call
without error correction. `v54.LoopTest` is a port of `core/v54.h`. It
sits between the bits of the link and the bits of the pump
(`bitPort` in `loop.go`). Modem A asks for the loop; modem B sends
back what it receives.

- V.32bis and the other pumps carry V.54's patterns in the data (PREP,
  ACK and TERM, scrambled with 1 + x^-4 + x^-7).
- V.22 and V.22bis have their own signals (7.1 of each), which the
  pump sends and finds: A's unscrambled ones, B's scrambled reversals,
  and A's 77 ms without a line signal at the end. The modem and the
  pump share `pump.Runtime.Loop2`.
- The self-test sends V.52's 511-bit pattern in place of the DTE's
  data and counts the bit errors that come back.

Loop 3 (the local analogue loop) runs the pump of a 4-wire leased line
on its own signal. The line stays silent. It needs `AT&L1` and a leased
line modulation, else `AT&T1`, `AT&T8` and `+TAL=1` give `ERROR`. The
modem starts loop 3 from the command state, without a call, and with
no error correction. `&T0` ends the test and the call.

| Command | Effect |
| --- | --- |
| `&T0` | The test ends. A sends TERM, then `OK` (after the bit errors of the self-test, as three digits) |
| `&T1` | Loop 3: `CONNECT` when the pump is up, and the DTE's data goes round the loop |
| `&T8` | `&T1` with the self-test: `OK` when the pump is up |
| `&T3` | Loop 2 here, on the far end's data (online command state) |
| `&T4`, `&T5` | The far end may (4) or may not (5) ask for loop 2 here. `ATZ` sets 5 |
| `&T6` | Loop 2 at the far end: `CONNECT` when it loops, and the DTE's data goes round the loop; `ERROR` when it does not loop |
| `&T7` | `&T6` with the self-test: `OK` when the far end loops |
| `S18` | The time limit of a test in seconds (0: none) |
| `+TRDL`, `+TLDL`, `+TERDL` | Loop 2 at the far end (`OK`, not `CONNECT`), loop 2 here, and the grant |
| `+TAL=n[,band]` | Loop 3 (`OK`, not `CONNECT`), or its end. The leased line has no bands |
| `+TTER`, `+TNUM` | V.250's error rate test on A's loop (bit and block errors), and its counts |
| `+TDLS`, `+TRDLS`, `+TALS` | The status of the loops |
| `+TSELF`, `+TRES` | The test parts check themselves, and the result (1 pass, 2 fail) |
| `+TE140`, `+TE141`, `+TEPDL`, `+TEPAL`, `+TMODE`, `+TADR` | 0 only |

The `Modem` methods are `LoopRemote`, `LoopLocal2`, `LoopLocal3`, `LoopEnd`,
`SetLoopGrant`, `BerStart` and `LoopStatus`. A result comes as an
`EvTest` event.

## Contact ID

Contact ID (SIA DC-05) is the DTMF format in which alarm panels report
events to the receiver of a central station. `AT+MS=CONTACTID`
(`pump.ContactID`) selects it. `pump/contactid.go` is a port of
`dsp/dp_contactid.cpp`. The DTMF generator and detector are in
`dsp/dtmf.go`.

- The answerer is the receiver. It sends its handshake (1400 Hz, a
  pause, 2300 Hz), then listens for messages of 16 DTMF digits. It
  sends the kissoff (1400 Hz for 900 ms) for each good message, and the
  DTE gets the message as a line of 16 digits.
- The caller is the panel. Each line from the DTE is a message of 16
  digits, or of 15 digits and the panel adds the checksum. The DTE gets
  `ACK` for each kissoff, `NAK` after four sends without a kissoff, and
  `ERROR` for a line that is no message.
- The link has no error correction: the lines go as 8N1 characters.

## Fixed-line SMS

Fixed-line SMS (ETSI ES 201 912, protocol 1) sends short messages
between a telephone and a service centre in a usual call.
`AT+MS=SMS` (`pump.SMS`) selects it. `pump/sms.go` is a port of
`dsp/dp_sms.cpp`, and package `sms` is a port of `dsp/sms_pdu.cpp`.

- The line is the forward channel of V.23 (1200 bit/s FSK, 1300 Hz and
  2100 Hz) in the two directions, half duplex. Each message has a
  type, a length, a payload of 176 octets at most and a checksum.
- The answerer is the service centre. It sends `SMS_EST`, and then
  `SMS_ACK` with a report for each message. The DTE gets each message
  as `+SUBMIT: "<number>"` or `+CMT: "<number>",,"<time>"` and a line
  of text.
- The caller sends a message for each line from the DTE:
  `<number>,<text>` (a submission), `<<number>,<text>` (a delivery) or
  `:<hex>` (a TPDU as it is). The DTE gets `OK`, `+CMS ERROR: <cause>`
  or `ERROR`. When the DTE has no line for 3 s, the caller sends
  `SMS_REL` and the call ends.
- The text is GSM's 7-bit alphabet when each character has a place in
  it, else UCS2.
- The link has no error correction: the lines go as 8N1 characters.

## V.29 FastPOS

V.29 FastPOS is Hypercom's half duplex V.29 for point of sale terminals
and their hosts. `AT+MS=V29FP` (`pump.V29FP`) selects it.
`fax/v29fp.go` is a port of `dsp/dp_v29fp.cpp`. The pump is in package
`fax`, because it uses the V.29 transmitter and receiver of fax.

- The rate is the highest rate of `+MS`: 9600, 7200 or 4800 bit/s. V.29
  has no rate signal, so the two ends must have the same setting.
- The answerer (the host) sends the 2225 Hz answer tone, then connects.
  The caller (the terminal) connects at once.
- Each side sends in turn, one burst at a time. A burst starts when the
  line is quiet for 25 ms and the link has data (a 0 that is not part
  of an HDLC flag). It ends after 32 idle bits.
- The receiver starts again after each burst. The far end's data goes
  to the link until 64 ones in a row (its shutdown).
- The call stays up when the line is quiet. The DTE ends it.

## V.26 ter and V.26 bis

`pump/v26.go` and `pump/v26bis.go` are ports of `dsp/dp_v26.cpp` and
`dsp/dp_v26bis.cpp`. Both use 1200 baud differential PSK on an 1800 Hz
carrier. `pump/qamcore.go` has the part of the receiver that they share
(`qamRxCore`: the QAM receiver, its carrier detector, and one sample
through them).

V.26 ter (`AT+MS=V26T`, `pump.V26ter`) sends 2400 or 1200 bit/s in the
two directions at the same time. An echo canceller keeps the directions
apart.

- At 2400 bit/s, each symbol has two bits (a phase change of 0, 90, 180
  or 270 degrees). At 1200 bit/s, each symbol has one bit (0 or 180
  degrees). The caller scrambles with GPC and the answerer with GPA.
- The two modems send their rate patterns (6.1.3). The rate is the
  highest rate of the two patterns. `+MS`'s `max` below 2400 offers
  1200 only, and `min` above 1200 offers 2400 only.
- Each echo canceller learns for 1 s on its own scrambled ones while the
  far end is quiet.
- The data goes to the link after the start-up's ones. There is no
  retrain: a bad line ends the call (S10).

V.26 bis (`AT+MS=V26B`, `pump.V26bis`) sends 2400 or 1200 bit/s from
the answerer, and the 75 bit/s backward channel (FSK, 390 and 450 Hz)
from the caller. It works one way only, as V.23 does.

- The answerer's `+MS` `max` sets the rate: 1200 when it is below 2400,
  else 2400. The caller finds the rate from the synchronizing signal.
- The data is not scrambled. At 2400 bit/s each phase change is 45,
  135, 225 or 315 degrees; at 1200 bit/s it is 90 or 270 degrees.
- The answerer connects when its synchronizing signal has gone for 1 s
  and the caller's mark has come for 150 ms. The caller connects 340 ms
  after it finds the signal. It sends the mark for 1.5 s more, then the
  link's data.
- The link has no error correction.

## The 4-wire leased line

`fax/fourwire.go` is a port of `dsp/dp_4wire.cpp`. On a 4-wire circuit
each direction has its own pair, so the two modems send at the same
time in the same band. There is no echo canceller. The pumps use the
fax modulations, with a continuous carrier.

| `+MS` | `pump` | Rates in bit/s |
| --- | --- | --- |
| `V29` | `V29` | 9600, 7200, 4800 |
| `V33` | `V33` | 14400, 12000 |
| `V27TC` | `V27ter` | 4800, 2400 |
| `V26` | `V26` | 2400 (the data is not scrambled) |
| `B201` | `Bell201` | 2400 (V.26's alternative B) |
| `B208` | `Bell208` | 4800 (V.27ter's 4800 bit/s signal) |

- The caller and the answerer are the same. Each pump starts at once:
  there is no answer tone and no call progress.
- The transmitter sends at the highest rate of `+MS` in the family.
- V.29 and V.27ter have no rate signal. The receiver tries each rate
  at the same time and keeps the one that fits the training best. V.33
  sends its rate in segment 3. A modem that sends faster than the far
  end comes down to the far end's rate.
- A modem that does not get the far end's synchronizing signal 1.2 s
  after its own sends its signal again.
- In data, a receiver that loses its equalization for 0.3 s sends a
  synchronizing signal and expects one back. Two losses in 20 s at its
  own rate take it to the next rate down (not below the lowest rate of
  `+MS`).
- A receiver that finds the far end's synchronizing signal in the data
  (or loses the carrier) searches again, and sends its own signal
  back.
- The fax receivers have the leased line's carrier detectors (5.2/V.29
  and 5.2/V.33): `Rx.SetDetector`. V.33's receiver checks the rate
  signal against its reference: `Rx.SetBridge`.

## PEP

`pep` is a port of `dsp/pep.cpp`, and `pump/pep.go` of
`dsp/dp_pep.cpp` (`AT+MS=PEP`, `pump.PEP`). PEP is Telebit's
Packetized Ensemble Protocol. Telebit did not publish it, so the C++
modem fills in the unknown parts with its own choices. Thus PEP talks to
another D-Modem (C++ or Go), not to a TrailBlazer.

- The ensemble: a 1024 point FFT at 8000 Hz, 511 carriers 7.8125 Hz
  apart. A carrier has 0, 2, 4, 5 or 6 bits in Telebit's
  constellations.
- The start-up: each end sends its tones and its comb of all carriers,
  and measures the line's noise in silence. The phase epochs tell the
  other end which carriers can carry 2 bits. Then each end sends the
  other the bits and the power of each carrier in its direction
  (Hughes-Hartogs's allocation), in packets on the 2 bit carriers.
- Packets: one an epoch, with a CRC-16 each, in a sliding window of 64
  with selective retransmission.
- The modems take turns of 1 to 10 packets. When there is little data,
  a turn is a micro turn: short epochs on fewer carriers.
- The pump connects at the rate of each direction when both ends send
  all they can (`DuplexRate`). It gives the link's octets to PEP at
  that rate, and it removes the idle (long runs of ones, and repeated
  HDLC flags).
- The caller does not do V.42's detection phase on PEP: it starts LAPM
  at once. PEP's turns put the round trip past T400. The C++ modem
  does the same, and also on a leased line.
- Automode (`AT+MS=PEP,1`): the caller hands a modem that is not PEP's
  to V.8 (an answer tone with V.8's modulation) or to V.32bis's
  automode chain. The answerer hands the call to V.8 when no PEP caller
  replies 2 s after its comb.
- The pump runs at 8000 Hz or 9600 Hz (resampled each way).
- The test settings of the C++ modem: `DSP_PEP_MAXBITS`,
  `DSP_PEP_TURN` and `DSP_PEP_ANS` (the T2000's answer tone before
  PEP). `DSP_PEP_BANDS` and `DSP_PEP_MASKS` add log lines.

## V.cvm

`vcvm` is a port of `dsp/vcvm_*.cpp`, and `pump/vcvm.go` of
`dsp/dp_vcvm.cpp` (`AT+MS=VCVM`, `pump.VCVM`). V.cvm is the modem for a
call through the speech codec of a mobile network (AMR, AMR-WB). Its
signals are made to go through a codec that keeps the shape of speech
but not the waveform. The Go modem connects with the C++ modem in both
directions.

- V.8: `+MS=VCVM` starts the V.34 pump with V.cvm offered. CM and JM
  carry the information field of V.cvm (Annex A) as extension octets.
  V.22 and V.21 are the fallback; V.34 and V.32bis are not offered. When
  both ends have the field, V.8 hands the call to the V.cvm pump
  (`Runtime.VCVMPeer` has the field of the remote).
- The signal sets: the combs of tones with DQPSK or 8-DPSK steps and
  amplitude rings, and the parametric mode. The combs are N200, N300 and
  N400 at 8000 Hz, and W200, W300 and W400 at 16000 Hz, with the 20 ms
  and 22.5 ms symbols. The parametric mode is P20 and P10: the lag of a
  pitch pulse.
- The start-up (phase 2 and phase 3): INFO0, the probing, INFO1 and the
  MP exchange. In the probing, L1 is the combs, L2 the 22.5 ms comb, and
  L3 the parametric mode. The messages go in P20 when both ends have the
  parametric mode, else in V.21. Each receiver measures the probing of
  the other end and asks for the loading (the comb, the bits of each
  tone, the code rate) that it can receive.
- The data mode (phase 4): the octets go through a scrambler and a
  Reed-Solomon code RS(32,k) at rate 1/2, 3/4 or 7/8. Then they go
  through an interleaver of 4 codewords (1 in the parametric mode). The
  receiver marks the octets of the least reliable decisions as erasures.
- Renegotiations and retrains (9.5): a tone whose phase error grows, or
  codewords that fail, cause a renegotiation; no codeword for 2 s causes
  a retrain. In the parametric mode a retrain comes after 30 s and each
  60 s, none while c-bar is under 0.85.
- The pump runs the modem at 8000 Hz on a line of 8000 Hz or 9600 Hz
  (`at8k` converts, as for PEP). CONNECT gives the coded rate with
  `/CVM` (12.2 c), for example `CONNECT 3500/CVM`.
- The link: LAPM with no detection phase (11.1). INFO0 indicates the
  preset dictionary of V.44 (Annex E) and zstd (Annex F). The link
  starts V.44 with the preset when both DCEs have it. It offers zstd
  only when both DCEs indicate it, and with the dictionary only when
  both have the preset.
- `+CVM=<modes>,<rate>,<report>` (Table 12-1) sets three values. The
  modes are the modes that the DTE permits: 1 robust, 2 narrowband, 4
  wideband, 8 8-DPSK, 16 the amplitude rings, 32 parametric, and 63 all.
  The rate is the rate of the signal interface, 8000 or 16000 (the pump
  uses 8000). The last value is the report. `+CVM?` during a connection
  also gives its figures: the raw and coded rates each way, the symbol
  in ms and the tones each way. It also gives the code rate, the
  renegotiations and the erasures. `S44` (the tones received on) and
  `S45` (the renegotiations) are read only.
- Not ported: the tests of the C++ modem through the AMR codecs, which
  need the AMR libraries. The Go tests use a line with a delay, a gain
  and a clock difference.

## V.ARC

`varc` is a port of `dsp/varc.cpp` and `dsp/varc_hello.cpp`, and
`pump/varc.go` of `dsp/dp_varc.cpp` (`AT+MS=VARC`, `VARCQ`, `VARCP`;
`pump.VARC`, `VARCQ`, `VARCP`). V.ARC is the wideband mode of BinModem,
which D-Modem wrote from its own specification
(`docs/varc-spec-details.md` of the C++ modem). On a SIP call at
8000 Hz, V.ARC/G.711 sends the G.711 codewords of the call as the data.
The Go modem connects with the C++ modem in both directions, in mu-law
and in A-law.

- V.8: a V.ARC mode starts the V.34 pump with V.ARC's block (3.2) in the
  CM, beside the other modulations. The JM has the block when the CM had
  it. When both ends have the block, V.8 agrees on V.ARC before V.34,
  and hands the call to the V.ARC pump (`Runtime.VARCOn`). The caller
  waits 8 s for a JM, as a CM and a JM with the block take 0.8 s a copy.
- The pump keeps the line quiet to 0.4 s after V.8 (3.3), then does the
  handshake (4): DBPSK at 300 baud with a root raised cosine pulse, the
  caller at 1200 Hz and the answerer at 2400 Hz, and the probe tones
  under it. The caller sends CL with its capabilities. The answerer
  sends MS with its capabilities and the selected mode. The caller
  sends ACK, or NAK when its own agreement differs. The receiver reads
  the bits at eight phases of the symbol, each with its own HDLC
  receiver.
- V.ARC/G.711 (7.1 to 7.4): superframes of a sync word of 48 codewords
  and a block of 952 codewords, 8 a second. The block is Reed-Solomon
  codewords (the field of 0x11D), interleaved one column at a time and
  scrambled (5). Silence in a block is a hole: its codewords are
  erasures. The receiver asks for the full code (48 check octets, 48640
  bit/s) at the start and after a hole. After 40 clean blocks it asks
  for the light code. The light code has 16 check octets in mu-law
  (56832 bit/s), and none in A-law (60928 bit/s).
- The link layer (6): the tables under marks 1 to 3, RESET, REPORT each
  second, the selective repeat of the stream in DATA and ACK frames, and
  the recovery: no frame for 2.5 s, or nearly all codewords failed for
  1 s, starts the link again from mark 0. CONNECT comes when each end
  sends with a table that the other asked for. The stream goes to and
  from the DTE as start-stop characters, with no V.42 (V.ARC's link
  layer corrects the errors itself).
- V.ARC/L16 (7.6) is in `varc` with its tests. The Go modem has no line
  of 16-bit linear samples, so the pump does not use it.
- V.ARC/DMT (9): 512 tones in a symbol of 1024 samples and a cyclic
  prefix, at 8000 Hz. The tones near the band edges and the pilots carry
  no data. Each end measures the noise of each tone on a starting table,
  then proposes its loading (the bits and the gain of each tone) in a
  table. The pump goes on as V.ARC/DMT in two cases (7.5). The handshake
  selects DMT and not the direct mode. Or the path changes the codewords
  of V.ARC/G.711: no sync word in 4 s, or the channel not loaded in 10
  s. The handshake's carrier stays. An end that reads nothing of the
  far end for 15 s or more sends SLOWED. The far end then sends each
  sample of the mode as 2, 4 or 8 samples (`Faster` and `Slower`, with a
  Kaiser filter). ATO1 sends AGAIN, and both ends train again on the
  same link. A modulated mode that is not loaded in 120 s ends the call.
- V.ARC/PCM locked (10): when both ends select PCM (`+MS=VARCP`) on a
  G.711 line, each sample is one codeword of the sender's law. The sync
  word is in the signs. The starting table is one bit a sample (the
  sign), and it steps through the 128 sizes, so that the receiver
  learns what each codeword arrives as. After 8 blocks, the receiver
  selects the largest set of codewords that arrive apart (2 to 128, a
  power of 2) and asks for it. A clean path gives 7 bits a sample and
  53312 bit/s. A path that changes the law, or that robs a bit, gives
  a smaller set. When PCM locked cannot start (no sync word in 4 s, or
  not loaded in 10 s), the call goes on as the PCM waveform (10.6).
- V.ARC/QAM and V.ARC/PCM as waveforms (11; `varc/sc.go`): one carrier
  (QAM, 10500 Hz as built) or none (PCM, levels on one axis), built for
  48000 Hz at 16000 baud and run at 8000 Hz: QAM at 2667 baud, PCM at
  5333 baud (each sample of the mode is two of the line: `Twice` and
  `Half`). A superframe is a sync word of 128 known symbols, then 16
  groups of 248 data symbols. The pulse is a root raised cosine with a
  Kaiser window. PCM inverts each block of 8 levels when that brings the
  running sum nearer to 0, and the first sign of the block tells it. The
  receiver finds the sync word and puts its matched filter on the peak
  between two samples. It trains an equaliser of 97 taps and measures
  the noise. Then it asks for the table that carries the most. A table
  can use a plain grid with a Reed-Solomon code. It can use the trellis
  code (11.6; `trellis.go`, on the shell mapper of `shell.go`, with a
  Viterbi decoder). For QAM on a good line, it can use the low-density
  parity check code (11.10; `ldpc.go`, with a layered min-sum decoder).
  When the line stays better for 3 superframes, it asks for a higher
  table.
- The fits of V.ARC/QAM (11.8): on a narrow line, each end measures the
  far end's probe tones in the handshake. It asks for a fit (1 to 3), a
  baud and a carrier as parts of the line's rate. Fit 1 at 8000 Hz is
  3700 baud on a 2000 Hz carrier, with a rolloff of 0.05. The mode then
  runs at its own rate (3 samples a symbol), and a resampler (a Kaiser
  windowed sinc in a table of 256 phases: `Fitted` and `Unfitted`) puts
  it on the line's rate. An end that reads nothing on a fit asks for the
  next fit, then for no fit, with SLOWED. A far end that asks for a baud
  in its capabilities gets the speed nearest to it.
- The compression of the stream (6.7, 12): each end offers its methods
  in SQUEEZE frames. Each direction changes to the best method that both
  ends have (LZ, then V.44, then V.42bis). The change starts at an octet
  of the stream that both ends know. The data that the DTE writes while
  an end waits for the far end to agree is held, then coded. V.ARC's LZ
  (12.2) is matches in the last 256 KiB of the stream and a range coder,
  in blocks that the far end reads as each arrives. `AT+VARCZ`
  (`Registers.VARCZ`) sets the methods: 0 none, 1 V.42bis and V.44 as
  `%C`, `+DS` and `+DS44` allow them, 2 (the default) LZ as well. A far
  end that never answers gets the stream as it is, and is asked for 30 s
  at most. When the far end's coded stream cannot be read, the call
  ends.
- The other ways to offer V.ARC: `AT+VARCBIS=<mode>,<wires>`
  (`Registers.VARCBis`, `VARCBisWires`) offers a mode of V.ARC in V.8
  bis and V.8 when `+MS` names another modulation, for example V.34.
  When both ends have V.ARC's block, V.8 agrees on V.ARC before V.34.
  V.8 bis (`+A8E=,,,1`) offers V.ARC too (see "V.8 bis"). `+MS=VARC2W`,
  `VARCQ2W` and `VARCP2W` (`Registers.MSTwoWire`), or `<wires>` 1, set
  the bit of one pair of wires in the block. The agreement does not use
  it; the log of V.8 tells it.
- `AT+VARC=<baud>,<code>,<bits>` (`Registers.VARCAsk`) tells what a
  V.ARC/QAM or V.ARC/PCM call asks the far end to send with. The baud
  goes in the capabilities of the handshake, and each end uses the speed
  with the nearest baud. The code is the percentage of each codeword
  that is data. The bits are the bits a symbol, and the receiver asks
  for a table with these. 0 leaves each to the modem. A baud asked for
  stops PCM locked, and the receiver does not ask for a slower speed.
- The parts of the C++ modem for a sound card at 48000 Hz are not
  ported, because the Go modem runs on a SIP call at 8000 Hz. These
  parts are the survey of the band, the echo canceller and the clock of
  the far end.
- Two V.ARC/G.711 ends cost about 0.33 us a codeword each way
  (`BenchmarkG711Stations`): under 3 ms of one core for a second of a
  call. Two V.ARC/PCM locked ends cost about 0.3 us
  (`BenchmarkLockedStations`). The single-carrier receiver costs about
  0.24 us a sample at 8000 Hz (`BenchmarkSCReceiver`): about 2 ms of
  one core for a second of a call. A block of the trellis code takes
  about 4.6 ms to decode (`BenchmarkTrellisDecode`, 992 symbols), and a
  codeword of the low-density code about 1.4 ms
  (`BenchmarkLDPCDecode`). LZ codes and decodes text at about
  14 MB/s together (`BenchmarkLZ`), more than 1000 times the fastest
  line.

## V.61

`pump/v61.go` is a port of `dsp/dp_v61.cpp`, and `dsp/v61audio.go` of
`dsp/v61_audio.cpp` (`AT+MS=V61`, `pump.V61`). V.61 is analogue
simultaneous voice plus data (ASVD): speech and data go together on
one call. The Go modem connects with the C++ modem in both directions,
with data alone and with voice plus data.

- The line: QAM at 3000 symbols/s on an 1800 Hz carrier, or 2800
  symbols/s on 1680 Hz, in both directions. An echo canceller (256 taps)
  keeps the two directions apart. It trains on our TRN.
- Data alone: uncoded QAM of 4 to 64 points (4800 to 14400 bit/s) with
  the differential quadrant code of V.32. The choice of rate comes from
  the training SNR, as the C++ modem does it.
- Voice plus data: data at 4800 bit/s on four points 2.5 dB down
  (Figure 6). The speech is the analogue offset of each point (5.5).
  `dsp.V61AudioTx` moves the speech down by the audio carrier (1600 Hz,
  or 1493.3 Hz at 2800 symbols/s) and filters it to the symbol rate.
  `dsp.V61AudioRx` does the reverse.
- The frames: 70 symbols each. The control segment (from symbol 56, or
  60 at 2800 symbols/s) gives the kind of the next frame (speech or data
  alone) and its gains (Table 6). The receiver checks the bits that come
  twice. It does not check the bits marked * (Note 4). When the near end
  is silent for three frames and the far end permits it (rate word 3),
  the frames carry data alone at the full rate.
- The start-up (clause 9): ANS, then S or AA, which select the symbol
  rate, then DCBA. Then G and F with their phase reversals, which give
  the round trip delay. Then S, S-bar, TRN, the rate signal, E and B1.
  The rate signal is R1, R2 and R3: rate word 1 with the rates, word 2
  with the voice, word 3 with silence detection. An R2 or an R3 without
  a rate clears the call (9.1, 9.2).
- Retrains (clause 10): G from the caller, F from the answerer, by
  either side. A retrain also comes when the receiver loses its
  equalization for 2 s, or when the control segments fail for 1 s.
- The rate renegotiation (clause 11), by either side: the preamble, R4
  and R5, E and B1 of 24 symbols.
- The voice path: `Config.Voice` (`pump.VoicePath`) gives the
  microphone's speech and takes the far end's speech, 16 bit samples at
  8000 Hz. Without a voice path the call offers data alone. With one,
  and when the far end also has one, CONNECT gives 4800 and the voice
  channel opens (`VoiceState(true)`).
- `AT+ASVD=1` with `AT+A8E=1,1,0,1` offers ASVD in V.8 bis at the
  start of a data call in V.34 (see "V.8 bis"). When both ends choose
  it, the call goes on in V.61.
- The retrain and renegotiation requests of the DTE (`Modem.LinkReq`:
  V.80's `<EM><rtn>` and `<EM><rrn>`, `ATO1`, `ATO3`) also go to V.61.

## G.729

The package `g729` is a port of `link/g729a*.cpp` and `link/g729b.cpp`.
It is G.729 Annex A, the speech coder of the voice channel of DSVD
(V.70), with the silence compression of Annex B. It gives the same bits
and the same samples as the C++ codec, and as the test vectors of the
Recommendation.

- A frame is 10 ms: 80 samples at 8000 Hz to 80 bits (10 octets), and
  back. `Pack` and `Unpack` use the order of RFC 3551 and H.245.
- G.729 is bit exact. `ops.go` has the basic operators of ITU-T (16 and
  32 bit, saturated) with the overflow flag. Each `Encoder` and
  `Decoder` has its own flag, so that many calls can run at the same
  time.
- `Encoder.Encode` gives the 11 parameters of a frame. With
  `SetDTX(true)`, the voice activity detector of Annex B finds the
  frames with no speech. For those the encoder gives a SID frame (4
  parameters, 2 octets) when the noise changes, and nothing at other
  times.
- `Decoder.Decode` gives the speech of a frame, through the postfilter
  and the high-pass filter. It conceals a lost frame (`Erase`).
  `DecodeType` and `DecodeOctets` also take SID frames and frames not
  sent, and make comfort noise.
- The test vectors of the Recommendation are not in the repository
  (ITU-T does not permit it). `docs/specs/fetch_g729.sh` of D-Modem gets
  them. Set `DMODEM_G729_VECTORS` to their directory to run
  `TestVectors` and `TestVectorsAnnexB`. `TestGolden` always runs. It
  compares the Go codec with the C++ codec (`testdata/g729.txt`, from
  `tools/golden/g729_golden.cpp`).

## DSVD

`link/v76.go` is a port of `link/v76.cpp`, and `link/h245` of
`link/h245.cpp`. DSVD (V.70) is digital simultaneous voice and data:
a data channel and a voice channel share the HDLC link of a V.34 or
V.32 bis call. The Go modem connects with the C++ modem in both
directions, with the data channel alone and with voice both ways.

- V.8 bis chooses DSVD (`AT+DSVD=1` and `AT+A8E=1,1,0,1` at both
  ends; see "V.8 bis"). After V.8 and the start-up of the modulation,
  `Link.StartV76` starts the multiplexer in place of V.42's detection
  phase. CONNECT gives the protocol `V.76`.
- V.76 shares the link among data link connections (DLCs). The DLCI in
  the address octet tells the DLC of a frame. The initiator is the
  answerer (6.1.4/V.70). Its commands have C/R 1, and its DLCIs count
  up from 0. The DLCIs of the responder count down from 63.
- V.75 opens a DLC with a SABME. Its information field has the
  OpenLogicalChannel of H.245. A UA with OpenLogicalChannelAck accepts
  it. A DM with OpenLogicalChannelReject refuses it. The DISC that
  closes a DLC has CloseLogicalChannel. The messages are aligned PER,
  after the octet 133 (FI of V.75).
- The data channel: the initiator opens it on DLCI 0 after 384 bits of
  flags. It is LAPM in error recovery mode with the defaults of V.76 (k
  15, N401 128, the 16-bit FCS), without XID and without compression.
  The DTE characters go on it as on V.42. `Up` comes when it is open.
- The voice channel: G.729 Annex A in UNERM (UI frames), one 10 ms
  frame in each UI frame, with the audio header of V.75 (clause 9) both
  ways. The initiator opens it on DLCI 1 together with the data
  channel. With `Config.VoiceWaits`, it waits for the one of the
  responder. The responder opens one on DLCI 63 when the initiator
  opens none in 1 s. When the two opens cross, the responder takes the
  one of the initiator (6.2.2/V.70).
- A voice frame goes every 10 ms of line bits, before the frames of the
  data channel. In silence the encoder sends a SID frame of Annex B
  when the noise changes, and nothing at other times, so the data
  channel gets the line. The far end makes comfort noise every 10 ms
  until speech comes again. The sequence number in the audio header
  shows lost frames. The decoder conceals up to three of them.
- The voice path is `Config.Voice` (`pump.VoicePath`), as for V.61.
  `Modem.CloseVoice` closes the voice channel while the data channel
  goes on. Its DISC goes again until a UA or DM comes (7.3/V.76). The
  hang-up closes the voice channel, then the data channel.
- The multiplexer refuses a second data or voice channel, a channel of
  another kind, and parameters that it cannot take (ERM for voice,
  UNERM for data, a 32-bit FCS). It answers a TerminalCapabilitySet
  (XID) with TerminalCapabilitySetReject, and the defaults stay. A
  DISC on a DLC that is not open gets a DM. A SABME or DISC with a
  two-octet address gets a DM at that address.
- Tests: `link/v76_test.go` has the tests of `link/test/link_test.cpp`
  (V76, V76Refused, V76Voice, V76VoiceResponderOpens,
  V76VoiceSilence, V76VoiceHeader, V76VoiceResponderDlci,
  V76VoiceDiscAgain, V76TwoOctetAddress). `TestDSVD` runs a call
  between two Go modems. `TestPeerDSVD` runs calls with the C++ modem,
  each side calling, with and without voice.
- `BenchmarkV76Voice`: 1 s of a call at 28800 bit/s with voice and
  data both ways takes 25 ms (G.729 is 90 % of it). The multiplexer
  makes no allocations while the channels are open.

## The voice mode

`AT+FCLASS=8` selects the voice mode (V.253), a port of the voice part
of `core/modem.cpp` and `core/at.cpp`. The `+V` commands other than
`+VCID` and `+VRID` work in voice mode only. A new class stops the
engine.

| Command | What it does |
| --- | --- |
| `+VLS=1`, `+VLS=0` | Takes the line (the engine starts; its `OK` comes from the engine) or leaves it. `+VLS?` gives the device, `+VLS=?` the devices and their events |
| `+VSM` | The format and rate of the samples (see `voice`). `+VSM=?` lists the formats |
| `+VTX`, `+VRX`, `+VTR` | The streams of the engine |
| `+VTS` | Plays a string: DTMF digits, `{s,d}`, `[f1,f2,d]`. A pause of 50 ms goes between two digits. `OK` comes after the last element |
| `+VGT`, `+VGR`, `+VIT`, `+VSD`, `+VEM`, `+VNH` | Kept for `?` |
| `+VTD` | The time of an element that gives none (10 ms) |
| `+VRA`, `+VRN` | The timers of a voice dial (100 ms, s) |
| `+VIP` | The defaults again |
| `ATD` | A voice dial (V.253 9.1.1). With the line taken, the digits as DTMF (S11) |
| `ATH` | `+VLS=0`, and the data mode again (V.253 9.1.2) |

A voice dial takes the line as the caller. On an analogue line
(`DialSettings.Analog`), the modem waits 2 s for the dial tone and
dials the number in DTMF. The result is:

- `BUSY` on a busy cadence.
- `OK` on an answer tone (the far end is a modem or a fax machine).
- On a line that does not tell of the answer (`Registers.LineAnswers`
  false): `OK` when `+VRN` goes with no ring of a ringing tone, or
  when `+VRA` goes after the last ring ended.
- On a line that tells of the answer: `OK` at `Modem.LineAnswered`.
- `NO ANSWER` after S7.

`Modem.LineDropped` tells that the line ended the call. The modem
sends `<DLE>l`. `+VRX` ends with `<DLE><ETX>` and `OK`. `+VTX` and
`+VTR` end when the DTE ends them. `+VTS` gives `ERROR`. A voice dial
gives `ERROR`.

The DTE's octets go to the engine while a command of the engine runs.
The octets after its end wait, and run as commands after its result.
In voice mode, the caller ID reports are packets (`<DLE>X` to
`<DLE>.`).

With `+FAA=1`, a calling tone in the voice command state (no stream,
tone string or dial runs) changes the call:

- The `CNG` of a fax machine gives `FAX`. The modem goes to class 1
  and answers the call as a fax answerer.
- The calling tone of a data modem (V.25) gives data mode. The modem
  answers the call with an adaptive answer, which gives `DATA`, then
  `CONNECT`.

Without `+FAA`, the DTE sees `<DLE>c` or `<DLE>e`. It can set a new
class and answer with `ATA` on the same call.

### The # dialect

The `#` voice dialect of Rockwell and USRobotics came before V.253.
Unimodem/V, the vgetty drivers for these modems and the voice programs
of their time use it. `#CLS=8` selects the voice mode with this
dialect. The engine is the same.

| Command | What it does |
| --- | --- |
| `#CLS` | The `+FCLASS` of the dialect: `=0`, `=1`, `=2`, `=8`. `#CLS=?` gives `0,1,2,8` |
| `#VLS` | `=0` or `=4`: the line, which `ATA` or `ATD` takes. `#VLS=?` gives `0,4` (a Go line has no handset) |
| `#VBS` | The bits of a sample: `8` (`+VSM` 1), `16` (129), `4` (133, G.726) after `#VSM=129` |
| `#VSR` | The rate, where the format runs at it |
| `#VSM` | `=129[,8000]`: the ADPCM of USRobotics |
| `#VTD`, `#VSD`, `#VSS`, `#VSP`, `#BDR`, `#VSK`, `#TL`, `#RG` | Kept for `?`, in all modes. `#VTD`, `#TL` and `#RG` are in hexadecimal. `#VSP` also sets the silence period of `+VSD` |
| `#VTX`, `#VRX`, `#VTS`, `#VGT`, `#VGR`, `#VRA`, `#VRN`, `#VIT`, `#VIP` | As the `+V` commands of the same names. The settings work in all modes and use the old forms (`+VGT=0-128`, `+VGT=128`). The times of `#VTS` are in 100 ms |

When `#CLS=8` set the voice mode, the `OK` of a line taken (`ATA`, the
answer of `ATD`) is `VCON` (90 with `ATV0`).

A line of commands has one header of information text (CR LF, with
`ATV1` only), before its first line of text. Each line of text ends
with CR LF.

Not yet in Go: the handset devices (`+VLS=14` and `15`, `#VLS=1`), the
local phone events (`<DLE>h`, `<DLE>H`) and the hook flash of `+VTS`
(`!`: `ERROR` on a Go line). A Go line has none of them.

## The voice engine

`voice.Engine` is the engine of the voice mode (V.253), a port of
`Voice` in `dsp/dsp_glue.cpp`. The modem gives it the samples of the
line and the octets of the DTE. `Settings` has the values of the `+V`
commands that it reads.

| Command | What the engine does |
| --- | --- |
| `CmdRx` (`+VRX`) | `CONNECT`, then the samples of the line to the DTE. Any octet from the DTE ends it with `<DLE><ETX>` and `OK` |
| `CmdTx` (`+VTX`) | `CONNECT`, then the DTE's samples to the line. `<DLE><ETX>`, `<DLE>!` or `<DLE><CAN>` ends it with `OK`. With no samples, the line is silent |
| `CmdDuplex` (`+VTR`) | Both. `<DLE>^` ends it, with `<DLE><ETX>` to the DTE |
| `CmdBeep`, `CmdDTMF` (`+VTS`) | A tone of one or two frequencies, or a DTMF digit, for `ToneTime` in 10 ms, then `OK` |
| `CmdCommand`, `CmdAbort` | Back to the command state, with `OK` |

The samples go in the format and at the rate of `+VSM`, with
`<DLE>` doubled. The engine resamples between the rate of the DTE and
the rate of the line by linear interpolation.

In all states, the engine reports these events (V.253 7.5):

| Event | Report |
| --- | --- |
| A DTMF digit | `<DLE><digit>` when it comes on and each 70 ms while it lasts, `<DLE>~` when it goes. The audio to the DTE is silent from the report on (7.6, method 2) |
| A ring of a ringing tone (E.180) | `<DLE>r` |
| A busy or congestion cadence | `<DLE>b` |
| An answer tone of 2100 Hz or 2225 Hz | `<DLE>a` or `<DLE>f` |
| A fax machine's CNG, the V.25 calling tone | `<DLE>c` or `<DLE>e`, 4 s apart at least |

`dsp.CallToneDetect` finds the call progress tones, and `Engine.Tones`
gives what it heard. With caller ID on, the engine finds the CPE
alerting signal of Type II caller ID (2130 Hz and 2750 Hz, 60 ms or
more). It sends DTMF A for 60 ms, and then listens for the message for 1
s. The report is a packet (`<DLE>X` to `<DLE>.`). The audio to the DTE
is silent meanwhile.

## Caller ID

`AT+VCID=n` (or Rockwell's `AT#CID=n`) sets caller ID: 0 off, 1 the
fields, 2 the message in hex. `AT&F` sets 0. `AT&V` shows `#CID=n`.

While the modem is idle and caller ID is on, the receiver of package
`cid` listens to the samples of `Process`. It finds these signals at
the same time:

| Signal | Standard | Messages |
| --- | --- | --- |
| Bell 202 FSK, 1200 and 2200 Hz | GR-30 | SDMF 0x04 and 0x06, MDMF 0x80, 0x82, 0x86 and 0x89 |
| V.23 FSK, 1300 and 2100 Hz | EN 300 659-2 | as Bell 202 |
| DTMF | EN 300 659-1 Annex B | A or D and the number, or B or D and the reason (00 not available, 01 or 10 private), then C, # or 0.5 s with no digit |

A message with a bad checksum is dropped. The report has these lines
with `+VCID=1`: `DATE`, `TIME`, `NMBR`, `NAME`, `MWI` and `MSGS`. With
`+VCID=2`, and for advice of charge (0x86) and SMS (0x89), it is one
line `MESG = <hex>`. The report comes after an empty line. The event
`EvCallerID` gives it to the terminal.

The C++ modem listens on the samples of an idle line, and starts the
line in the snooping hook state after the first ring and after a line
reversal. A Go line gives its samples to `Process` all the time, so
the one receiver covers all of these cases.

A line that knows the caller (SIP) calls `Modem.CallerID(date,
number, name)`: a nil field is withheld (`P`), an empty field is not
known (`O`). The report comes after the first `RING` only.
`Modem.CallerIDEnd` forgets the caller when the rings stop.

`AT+VRID` (V.253 9.1.3) gives the last message again, in any mode and
with caller ID off too: `+VRID=0` (or no value) the fields, `+VRID=1`
the message in hex.

`cid.Signal` makes the FSK signal of a message, as a sender puts it on
the line. A PBX can use it to send caller ID to a telephone.

The voice engine has Type II caller ID on a call (see above).

## Text telephones

The text telephone pumps are a port of `dsp/dp_text.cpp`
(`pump/text.go`, `pump/textcode.go`, `pump/textdetect.go`). Each mode
of V.18 is a pump. The call is up when the pump starts, and it stays up
when the remote sends nothing (clause 4/V.18).

| `+MS` | `pump` | Mode |
| --- | --- | --- |
| `V18` | `V18` | The automoding of V.18: it finds the mode of the remote, or the own mode of V.18 with another V.18 modem |
| `BAUDOT` | `Baudot` | The 5-bit code of the TTYs (Annex A): 45.45 bit/s on 1400 and 1800 Hz, or the rate and tones of `+MBAUDOT` (telex, RTTY) |
| `EDT` | `EDT` | EDT (Annex C): channel 1 of V.21 at 110 bit/s |
| `DTMF` | `DTMFText` | DTMF (Annex B): one to four digits for each character |
| `V21TXT` | `V21Text` | The V.21 text telephones (Annex F) |
| `V23TXT` | `V23Text` | Minitel and Prestel on V.23 (Annex E): the caller sends at 75 bit/s |
| `B103TXT` | `B103Text` | Bell 103 (Annex D) |

- The 5-bit mode, EDT and DTMF are half duplex. They send a signal only
  while characters go out, and the receiver is deaf meanwhile.
- The V.21, V.23 and Bell 103 modes and the own mode of V.18 are full
  duplex FSK on a continuous carrier.
- The automoding caller sends CI and XCI in their cycle and listens.
  When it hears an answer tone, it sends TXP. The automoding answerer
  listens for 3 s, then it sends probes in each mode, with the answer
  message (`+MV18AM`). It answers CI or XCI with the answer tone and
  TXP with three TXPs (the own mode of V.18).
- The 5-bit detector finds the rate of the remote (45.45 or 50 bit/s)
  from the edges of its characters.
- `pump.Runtime.TextMode` and `Event.TextMode` give the mode found.
  With `+MV18R=1`, the terminal sends `+MV18R: <n>` before `CONNECT`.
- The link has no error correction: the characters go as 8N1.

| Command | Effect |
| --- | --- |
| `+MV18S=<mode>,<dflt_ans_mode>,<fbk_time_enable>,<ans_msg_enable>,<probing_en>` | The mode (1 automoding, 2 5-bit, 3 DTMF, 4 EDT, 5 V.21, 6 V.23, 7 Bell 103) selects the pump as `+MS` does; 0 goes back to V.92 when `+MS` has a text pump. `ans_msg_enable` sends the answer message when the answerer connects; `probing_en` 0 stops the probes |
| `+MV18R=<0\|1>` | 1: the mode found comes before `CONNECT` |
| `+MV18AM="<message>"` | The answer message, 63 characters at most (32 to 126) |
| `+MV18P=<2-7>` | Kept, with no effect |
| `+MBAUDOT=<rate>,<mark>,<space>,<code>` | The 5-bit mode: 45 (45.45), 50, 75 or 100 bit/s, the tones in Hz, 0 the figures of the US TTY or 1 those of ITA2 |

## Fax class 1

`fax/class1.go` is a port of the audio part of `dsp/fax_class1.cpp`,
and `fax/class1t38.go` is a port of its T.38 part.
Fax software on the DTE (for example HylaFAX or efax) runs T.30 itself
and uses the modem for the modulations and the HDLC frames (T.31).

| Command | What it does |
| --- | --- |
| `+FCLASS=1` | The next call is a fax call in class 1. `+FCLASS=0` is data |
| `+FTH=3` | Sends HDLC frames on V.21. `CONNECT` asks for each frame; a frame with the final bit, or an empty frame, ends it with `OK` |
| `+FRH=3` | Receives one HDLC frame, with its two FCS octets: `CONNECT`, the frame, then `OK`, or `ERROR` for a bad FCS |
| `+FTM=<mod>` | Sends data on a fast modulation: 24, 48 (V.27ter), 72, 96 (V.29), 73, 74, 97, 98, 121, 122, 145, 146 (V.17; the even codes have the short training) |
| `+FRM=<mod>` | Receives data on a fast modulation: `CONNECT` once trained, `NO CARRIER` at its end |
| `+FTS=<t>`, `+FRS=<t>` | Waits `t` times 10 ms: with the transmitter off, or for silence on the line |
| `+FAR=<n>` | 1: V.21 flags during `+FRM` give `+FRH:3` and the frame, not `+FCERROR` |
| `+FAA=<n>` | 1: adaptive answer in data mode and in class 1. See below |

The data from and to the DTE has its DLE characters doubled, and ends
with DLE ETX. After `ATD` the modem works as if `+FRH=3` came. After
`ATA` it sends CED, then works as if `+FTH=3` came. A different signal
gives `+FCERROR`. While a command runs, each byte from the DTE goes to
the command; the bytes after its DLE ETX are commands again. Any byte
other than XON and XOFF stops `+FRH`, `+FRM` and `+FRS`. When the DTE
sends nothing for 5 s in `+FTH` or `+FTM`, the command stops with
`ERROR`.

### Adaptive answer

`adapt.go` is a port of `fax_found` and its callers in
`core/modem.cpp`. With `+FAA=1` in data mode or in class 1, `ATA`
answers as a data modem. Class 6 always answers so, as the ZyXEL modems
do. A leased line does not.

These signals show a fax caller:

- Its CNG (1100 Hz) in a burst of 0.36 to 0.8 s. `dsp.CngDetect`, a
  port of `CngDetect` in `dsp/dsp_util.cpp`, finds the bursts in blocks
  of 20 ms.
- A burst of 0.2 to 0.36 s that ends in the first 1.5 s of our answer
  tone. Some fax machines stop the CNG when they hear the answer tone.
- The CM of a fax call in V.8.
- No signal for all of the automode chain (to the end of Bell 103).
- `Modem.T38Start` during the data answer.

Then the fax engine answers. In class 1 the modem sends `FAX` (88 with
`ATV0`) and the class becomes 1. The CED is shorter by the answer tone
that the data pump sent (`Class1.AnswerTone`, a port of
`FAX_answer_tone`). Then `CONNECT` for the implied `+FTH=3` comes. In
class 6 the class 6 engine answers, with no `FAX`.

A data caller gets `DATA` (89 with `ATV0`), then `CONNECT`. In class 6
only `CONNECT` comes, and class 6 stays for the next call.

### Class 1 over T.38

`Modem.T38Start` puts a fax call on T.38, also in the middle of the
call or before the class 1 engine starts. `Modem.T38Rx` takes each IFP
packet from the far end, and `Modem.T38Lost` tells that UDPTL lost a
packet. `Modem.T38Stop` puts the call back on the audio. The engine
itself has the same methods (`Class1.T38Start` and the others).

- The DTE gives the same commands and gets the same results. The
  signals go as IFP packets in their time: the samples of `Process`
  still give the time, but the audio is not used.
- `+FTH`: the frames go as HDLC data while the DTE gives them, at
  300 bit/s, each with FCS-OK. `CONNECT` asks for the next frame as on
  the audio.
- `+FTM`: data that starts with two HDLC flags is ECM. The engine takes
  the HDLC frames out of the bits of the DTE and sends them as frames.
  Other data goes as T.4 data at the rate of the modulation.
- `+FRH`: the V.21 frames go to the DTE with an FCS that the engine
  makes. A frame that lost a packet gets a bad FCS (`ERROR`).
- `+FRM`: the first data gives `CONNECT`. T.4 data goes to the DTE as
  it comes. ECM frames go to the DTE as HDLC bits: flags, the frame
  with its FCS and the stuffed zeros, and a flag.
- With local TCF (T.38 method 1) no TCF goes over T.38. The `+FTM`
  after a DCS of the DTE takes its time but sends nothing. The `+FRM`
  after a DCS from the far end gets 1.5 s of zeros from the engine.

### Class 1.0

`fax/class1v34.go` is a port of the class 1.0 part of
`dsp/fax_class1.cpp`: T.31 with V.34 half-duplex (T.30 Annex F).

- `AT+FCLASS=1.0` sets class 1.0. `+F34=<maxp>,<minp>,<prefc>` sets
  the rates of the primary channel (1 to 14 times 2400 bit/s, `maxp`
  0: no V.34) and of the control channel. `+F34?` and `+F34=?` give
  the values and the ranges. ATZ sets `14,1,0,14,1`.
- The V.34 modem has the line from the start of the call: V.8 (CM and
  ANSam) in place of CNG and CED. `Class1.V34` starts it.
- When the control channel is up, the DTE gets `+F34:<rate>,1` and
  `CONNECT`. Then each frame goes to the DTE with its FCS and DLE ETX,
  and DLE codes tell the channel: DLE 0x6B and the primary rate, DLE
  0x6D and the control rate.
- The DTE sends its frames (no FCS) each to DLE ETX. DLE 0x6B sends
  the frames that follow on the primary channel, DLE 0x6D goes back to
  the control channel. DLE EOT ends the call (`OK`).
- A remote without V.8 gets class 1. Calling, its V.21 flags remove
  the modem and `+FRH` gets the frames. Answering, the ANSam was the
  CED and `+FTH` follows.
- Not on T.38, and not after an adaptive answer (class 1 then).

## Fax class 2 and class 2.0

`fax/class2.go` is a port of `dsp/fax_class2.cpp` for class 2 (the
draft of SP-2388) and class 2.0 (T.32). The modem runs T.30. The DTE
gives the settings, starts each page, sends or takes the page data and
gives the command after the page. `at/fax2.go` has the AT commands.

`+FCLASS=2` and `+FCLASS=2.0` select the engine. The names of the
commands and the reports are those of the class: for example `+FCS`
in class 2.0 is `+FDCS` in class 2, and `+FHS` is `+FHNG`.

| Command | What it does |
| --- | --- |
| `+FLI="<id>"` | The local ID (TSI or CSI), 20 characters at most. Class 2: `+FLID` |
| `+FIS=<vr>,<br>,<wd>,<ln>,<df>,<ec>,<bf>,<st>` | The settings of the session (T.32 Table 21). Class 2: `+FDIS` |
| `+FCC=...` | The capabilities. Class 2: `+FDCC` |
| `+FCS?` | The settings of the session now (after the DCS). Class 2: `+FDCS?` |
| `+FCR=<0\|1>` | 1: the modem can receive |
| `+FBO=<n>` | The order of the bits in the page data. 0: the first bit of an octet is its lowest. Class 2: `+FBOR` |
| `+FNR=<r>,<t>,<i>,<n>` | Which reports go to the DTE: the remote's settings, the IDs, the NSF |
| `+FPS=<n>` | The page status that the receiver gives: 1 good, 2 bad, 3 good with a retrain. Class 2: `+FPTS` |
| `+FDT` | Sends a page: `CONNECT` when the modem is ready, then the page data that ends with DLE ETX, then `OK` |
| `+FET=<0\|1\|2>` | The command after the page: 0 MPS (more pages), 1 EOM (another document), 2 EOP (the end) |
| `+FDR` | Receives: the session reports, `CONNECT`, then DC2 from the DTE, the page data with DLE ETX, `+FPS` and `+FET`, then `OK` |
| `+FKS` | Ends the call. Class 2: `+FK` |
| `+FHS?` | The hangup status of the last call (T.32 Table 23). Class 2: `+FHNG` as a report |
| `+FMI?`, `+FMM?`, `+FMR?` | The maker, the model and the revision. Class 2: `+FMFR?`, `+FMDL?`, `+FREV?` |

The other settings of T.32 (`+FCQ`, `+FCT`, `+FRY`, `+FMS`, `+FND`,
`+FBU`, `+FEA`, `+FFC` and others) keep their values and give them
back. `+FFC` checks the page data against the settings of the session.

The DTE sends the page as MH, MR or MMR with EOLs, as the session
settings tell. The modem sends the page as it comes. With ECM it puts
the page in frames and sends them in blocks. Between the steps of the
call T.30 waits for the DTE (the host mode); when the DTE gives no
command for 30 s, the call ends with a DCN. When the call ends and the
DTE has no command under way, the modem hangs up with `FAX END`, which
the AT layer does not report as `NO CARRIER`.

Polling, the addresses and the non-standard frames:

| Command | What it does |
| --- | --- |
| `+FLP=<0\|1>` | 1: answering, we have a document to be polled. After a DTC, `ATA` gives `+FCO`, `+FPI` (the CIG), `+FTC` (the DTC) and `OK`, and the DTE sends the pages with `+FDT`. Class 2: `+FSPL` |
| `+FPI="<id>"` | Our CIG when we poll. Class 2: `+FCIG` |
| `+FSA`, `+FPA`, `+FPW` | Our SUB (with the DCS), SEP (with the DTC) and password (PWD with the DTC, SID with the DCS), 20 characters at most |
| `+FAP=<sub>,<sep>,<pwd>` | 1: we take the remote's SUB, SEP or password, and report them (`+FSA:`, `+FPA:`, `+FPW:`) |
| `+FNS="<hex>"` | Our NSF, NSC or NSS: each command adds octets, `""` clears them, 90 octets at most |
| `+FSP=<0\|1>` | Calling, 1 lets `+FDR` poll (else `+FDR` gives ERROR). With V.34, V.8 then says that we poll, and the polled side sends on the primary channel |

A calling DTE that gets `+FPO` (class 2: `+FPOLL`) with the DIS can
poll: its `+FDR` sends the CIG and the DTC, and the pages come as when
it receives. With `+FNR`'s nsr bit, class 2.0 reports the remote's
non-standard frames as `+FNF:`, `+FNS:` and `+FNC:` with the octets in
hexadecimal.

Procedure interrupts (class 2.0, T.32 8.3.3.8 and 8.3.4.8):

- `+FIE=1` takes the remote's interrupts. The response to each good
  page then waits for the DTE's next `+FDR` (T3 at most).
- The sender's `<DLE>!` in the page data asks for an interrupt: its
  `+FET` sends the PRI-Q. The receiver's DTE sees `+FET:3` to `+FET:5`
  for a PRI-Q, and the modem sets `+FPS=5`.
- `+FPS=5` (PIP) or `+FPS=4` (PIN) before `+FDR` sends that response.
- When both sides agree, the command gives `+FVO`. On the sender `OK`
  follows after PIP, `ERROR` after PIN. Then `ATA` starts phase B
  again with our DIS, and `ATD` waits for the remote's DIS.
- A DCN after our PIP or PIN gives the hangup status A3.

`+FIS`'s ln sets the lengths that the DIS offers, and `+FCS` gives the
session's length. With `+FFC`'s lnc at 1, a page whose format code says
that it is longer than the session's length gives the hangup status 46.
With lnc at 2 or 3, the modem divides a longer page into partial pages
of the session's length (297 mm or 364 mm) and sends each one after
MPS.

### The packet protocol (`+FPP=1`)

With `+FPP=1` in class 2 or 2.0 (T.32 clause 9, `at/pp.go`), all that
the modem sends to the DTE goes in packets:

1. The modem sends a length octet (1 to 254). The DTE answers `<ACK>`.
2. The modem sends the body and `<ETB>`. The DTE answers `<ACK>`, and
   the modem sends the next packet. `<NAK>` asks for the body again.
3. When a body has 254 octets and the next packet has the same length,
   the body ends with `<SOH>`. The next body then follows the `<ACK>`
   with no length octet.

- No packet has the length of `<DC1>`, `<DC3>` or `<CAN>`.
- A single `<DC1>`, `<DC3>` or `<CAN>` of the fax engine goes as it is.
- `<ENQ>` cuts short the part of a body that the DTE has not read. The
  modem sends the end at once, and the DTE then sends `<NAK>`.
- With no answer for 3 s, the modem sends the length octet or the end
  again.
- The page's `<SOH>` and `<ETB>` octets go as `<DLE>A` and `<DLE>W`.
- The modem gives no echo. A change of `+FCLASS` sets `+FPP=0`.

The C++ modem makes the fax engine wait when 4096 octets wait for
packets. The Go modem keeps all of them.

### Class 6 (ZyXEL)

`+FCLASS=6` selects ZyXEL's own fax mode (`fax/class6.go`). The class 2
engine runs T.30, and the DTE gives no `+F` commands. The DTE sends and
gets the pages as T.4 MH with EOLs, the first bit of an octet in the
lowest bit, with no `<DLE>` codes.

| Command | Function |
| --- | --- |
| `#F` | A fax call. All class 6 calls are fax calls, thus it has no effect |
| `#B0`, `#B1` | Reception: the pages at once, or each page after a DC2 from the DTE |
| `#B2` | The next call polls (calling) |
| `#UD` | The statistics of the last call as Unimodem's diagnostics (`Modem.UnimodemDiag`) |
| `#B3` | The ring cadence meter, when idle: two lines, then `OFF` and `ON` with the time of each gap and burst of the ring signal (`RingPulse`), in 10 ms steps. There is no `RING` meanwhile. A character from the DTE stops it, with `OK` |
| `#V0`, `#V1` | Normal or fine resolution |
| `#T`, `#R`, `#L`, `#C` | Kept, with no effect |
| `#P<id>` | The local identity: the rest of the line or a quoted string, 25 characters at most |

- **Send.** After the DIS, the modem sends the DCS at once: V.17 at
  14400 bit/s at most, no ECM, the resolution of `#V`. When the CFR
  comes, the modem gives `CONNECT FAX/S1440V1T0R0L2C7P<id>`, with the
  CSI of the remote in 20 characters. Each RTC in the DTE's data ends a
  page. More data after an RTC gives MPS. When the DTE sends no data for
  2 s, the modem sends EOP. No data for 30 s ends the call.
- **Receive.** With `#B0`, `CONNECT FAX/...`, then each page when it is
  complete. With `#B1`, `CONNECT FAX` and `ZyXEL`, then after a DC2 the
  parameters (35 characters), and each page after a DC2.
- **Poll.** With `#B2`, the modem sends its CIG (`#P`) and a DTC after
  the DIS, and receives as above. A remote with no document to be
  polled gives `NO CARRIER`.
- **End.** `DISCONNECT0P<id>` when the document went through, else
  `DISCONNECT1P<id>`. The modem gives no `CONNECT` result after
  `CONNECT FAX`.

The DTE gives and takes the pages of class 6 as T.4 data, not as TIFF
files.

V.8 is not part of V.32bis: a V.32bis call starts with AA and AC
after the answer tone. V.8 comes with V.34.

## Tests

| Test | What it checks |
| --- | --- |
| `go test ./...` | All unit tests |
| `dsp`, `g711` golden tests | The Go blocks against the vectors of the C++ blocks in `testdata/golden.txt`. The oscillator, the scrambler and G.711 are bit-exact. The filters and the pulse agree to 1e-6 |
| `dsp` `TestGoldenQam` | The QAM blocks against the C++ blocks: the trellis encoder and the Viterbi decoder are bit-exact; the QAM receiver (a transmitter, a channel with echoes and noise, 1500 symbols with decisions, the jitter predictor) agrees to 1e-7; the echo canceller to 1e-5; the tone tracker gives the same reversals |
| `fax` `TestGoldenFax` | The fax transmitters against the C++ ones: V.27ter, V.29, V.17 (long and short train) and V.21 agree to 1e-3 for 4000 samples. The receivers give the same bits as the C++ receivers on the same signal with noise, through the end of the data (the junk at the end of the signal changes with the drop hold) |
| `fax/t4` `TestGoldenT4` | MH, MR and MMR, with fill, alignment and the uncompressed mode, at A4 and A3 widths: the bits are the same as the C++ coders give, and each coding decodes back to the same page |
| `fax/t4` `TestRxErrors`, `TestMMRRows` | A page with bit errors to the receiver; MMR rows without a page |
| `fax/jbig` `TestCoderSequence`, `TestArtificialImage`, `TestProgressiveArtificialImage`, `TestSequentialStats` | The test data of T.82 clause 7: the coder gives the SCD of 7.1; the artificial image gives the byte counts of Tables 29 and 32 and the counts of Table 30 for each layer, and decodes back |
| `fax/jbig` `TestTables`, `TestResolutionReduction` | Tables 17 to 22: the samples and hits that T.82 gives, and each DP hit is what the resolution reduction makes |
| `fax/jbig` `TestRoundTrip`, `TestProgressiveRoundTrip`, `TestMarkersAndLimits`, `TestProgressiveMarkersAndLimits`, `TestStripeReset`, `TestProgressiveHeaderLimits` | Pages and images of more planes come back in each option and order; NEWLEN, comments, ABORT, a cut, a cap on the lines, SDRST and a private DP table; random data and bad headers end without a crash |
| `fax/t42` `Test*` | Ports of `dsp/test/jpeg_test.cpp`: the data structure, round trips in each option, restarts and DNL, damaged data, CIELAB and 12-bit CIELAB, the G3FAX segments, the gamut, the illuminants, sYCC and the default CIELAB conversions |
| `fax/t43` `Test*` | Ports of `dsp/test/t43_test.cpp`: the BCIE header of 7.2.2, gray code, round trips of each image type, palette and colour images, damaged data, and the JBIG bit-planes |
| `fax` `TestColourPages` | Two Go fax machines send a smooth colour page, a page of four colours and a grey page: in JPEG and T.43, in JPEG only, in 12-bit and sYCC JPEG, and dithered to a receiver without colour or ECM. The samples arrive close to the ones sent |
| `fax` `TestMRCPages` | Two Go fax machines send pages of text over a picture in T.44: in colour and grey, in modes 1 to 4 (mode 4 with lossless and lossy JBIG2 masks), with the image layers in YCC, black and white pages in MRCbw, and JPEG to a receiver without T.44. The samples arrive close to the ones sent, and the black and white rows exact |
| `fax` `TestBinaryFiles` | A binary file between two pages: it arrives as it went to a receiver with BFT, and the sender leaves it out for a receiver without BFT or ECM |
| `fax/t434` `Test*`, `FuzzDecode` | Ports of `dsp/test/t434_test.cpp`: the octets of a small file, all attributes there and back, the ways of other coders, the length as the octets come, and damaged messages |
| `fax/t44` `Test*`, `FuzzDecode` | Ports of the mode 1 to 4 tests of `dsp/test/t44_test.cpp`: the SOP header, mode 4 colour tags, JBIG2 foregrounds, hand-written mode 4 pages, the scope of the shared data, lossy JBIG2, round trips with each mask coder, stripes of text and of picture, modes 2 and 3, MRCbw, YCC, other gamuts, the optional length, and damaged pages |
| `fax/t45` `Test*` | Ports of `dsp/test/t45_test.cpp`: the octets of each run length, and round trips |
| `fax/jbig2` `Test*`, `FuzzDecode` | Ports of `dsp/test/jbig2_test.cpp`, with the same test pages (a port of `std::mt19937`): Annex H, the MQ coder of H.2 and random MQ blocks, the Huffman tables, the symbol ID table, encoder round trips with each option, the organisations, shared dictionaries, lossy symbols and refinement, halftone, TPGR, the extended template, colour, the sample software, recoding, and damaged data |
| `fax/jbig2` `TestCorpus`, `TestCppEncoder` | Each stream of the C++ JBIG2 corpus decodes to its pages and recodes to the same octets. The Go encoder makes the same octets as the C++ encoder (`dmodem-jbig2peer`) |
| `fax` `TestGoToGo` | Two Go fax machines through G.711 with noise: three pages at V.17, V.29 and V.27ter, in MH, MR, MMR and T.85, with and without ECM. With much noise, ECM asks for frames again and goes down in rate, and the pages arrive the same, bit for bit. The V.34 cases send the pages on half-duplex V.34, at the full rate, at a rate limit and with much noise; with V.34 on one side only, the call goes on at V.17 |
| `t38` `Test*` | Ports of the transport tests of `dsp/test/t38_test.cpp`, with the same octets: the indicators and the HDLC data in each version, UDPTL with redundancy, FEC (Figure C.3, a lost packet, a burst, the order of spandsp and Asterisk, a FEC message longer than a packet), TPKT, RTP and the SDP values. `FuzzReceivers` gives any octets to the decoders |
| `fax` `TestGateway` | Ports of `dsp/test/t38_gateway_test.cpp`: a Go fax machine on the audio (G.711), the gateway and a Go fax machine on T.38, in both directions. With and without ECM, at V.17, V.29 and V.27ter, with lost packets, and with a gateway that removes ECM or the faster modems. CNG or CED is the first indicator. The gateway status agrees with the machines. `FuzzGateway` gives the gateway any IFP packets |
| `fax` `TestT38Pair`, `TestT38RateManagement` | Ports of the T38Pair tests of `dsp/test/t38_test.cpp`: two Go machines over T.38 in each version, with UDPTL, RTP and TPKT, with lost packets that the redundancy or the FEC makes up, and ECM with bursts of lost packets (PPR, then CTC at a lower rate). With local TCF no TCF goes. The pages arrive bit for bit |
| `fax` `TestLoop` | Each fax modulation at half the level with noise, and the V.17 short train after a long train |
| `pump.TestGoToGo` | Two Go pumps through G.711, with and without noise, in each modulation. The V.34 case runs V.8 and connects at 33600 bit/s |
| `v34` `TestGoldenCc` | The control channel of half-duplex V.34 against the C++ one: the caller's and the answerer's transmitters through a script of all segments, into the other side's receiver with noise, and on digital silence with a delay that starts the receiver at the wrong timing and carrier phases. The samples agree to 1e-3; the receiver's events, its MPh and its data bits are the same |
| `pump.TestV34Hdx` | Half-duplex V.34 between two Go modems through G.711 with noise and with an added delay, the caller sending and polling: the control channel both ways, 20000 bits on the primary channel, then the control channel again |
| `pump.TestV34HdxSilence` | Half-duplex V.34 between two Go modems on digital silence (no noise), at each line delay of 0 to 13 samples, the caller sending and polling: the control channel must come up |
| `pump.TestV34EarlyL1` | The answerer sends L1 after 290 ms of tone A with no A-bar, on a line with no delay and with 125 ms each way: the caller takes the early L1 with no retrain, and the round trip is within 12 ms of the one of a normal phase 2 |
| `pump.TestParseQuirks`, `pump.TestAnsamFreq`, `at.TestQuirks` | The names and numbers of the quirks; the frequency of our ANSam with `DSP_V8_ANSAM_HZ` and the `fritzbox` quirk (the median phase step of 10 ms blocks); `AT+QRK` with numbers and names, `?`, `=?`, a bad value or name, `AT&F` and `DMODEM_QUIRKS` |
| `pump.TestV34Phase2` | V.8 and phase 2 of V.34 between two Go pumps through G.711, with and without noise: both must choose the same symbol rates, and the rates must fit the line |
| `pump.TestV34Retrain` | V.34 calls between two Go pumps in which the caller or the answerer retrains, or renegotiates to 26400 bit/s, during the data mode. The other side must follow, there is no second `Connect`, and data sent after the change must arrive |
| `pump.TestV34Cleardown` | The caller or the answerer of a V.34 call between two Go pumps hangs up in data mode: both pumps must end the call with the cleardown |
| `pump.TestV34Echo` | A V.34 call between two Go pumps on a 2-wire line: a near echo (33600 bit/s), and a weak far echo 300 ms late. Data both ways must arrive |
| `dsp` `TestGoldenEchoV34` | The V.34 echo canceller against the C++ canceller: a near and a far echo with noise, the far echo search, then no adaptation. It agrees to 1e-5 |
| `pump.TestV34` | A whole V.34 call between two Go pumps through G.711: 33600 bit/s on a clean line, and with white noise (rms 30 in sample units). Data both ways must arrive without errors |
| `v34` `TestProbe`, `TestInfo` | The analysis of L2 on a clean line, with white noise at 40, 30 and 20 dB, with a hum under the band and with a frequency offset; each INFO frame made and read back |
| `dsp` `TestGoldenResampler` | The 6/5 and 5/6 resamplers against the C++ resampler, to 1e-6 |
| `pump.TestV32` | Two V.32 pumps on a 2-wire line with a near echo, a delay and noise: each rate, noise from 40 dB to 17 dB (the rate goes down from 14400 to 9600 bit/s), rate limits, V.32 with and without the trellis code, V.32terbo at 19200, 16800 (27 dB) and 14400 (23 dB). Data both ways must arrive without errors, and the echo canceller must be on |
| `pump.TestV32FarEcho` | V.32bis on a line with a near echo and a far echo of -15 dB, 200 ms late: both far cancellers find the far echo, the near cancellers stay on, and data goes both ways at 14400 bit/s |
| `internal/interop` `TestPeerV32FarEcho` | The same line between the Go modem and the C++ modem, in both directions: 14400 bit/s on both sides, the far canceller of the Go modem on, and the data whole |
| `pump.TestV32Renegotiate` | A rate renegotiation (to 9600 bit/s) and a retrain, started by each side, with data before and after |
| `dsp.TestZyxFrame` | Each framed rate of ZyX decodes the frames that it encodes, its symbols use only the bits of the rate, and a row of rings past the rows of the rate does not decode |
| `pump.TestZyX` | Two ZyX pumps: 19200 on a clean line and at 40 dB, 16800, 14400 and 12000 with more noise, the rate limits 16800, 9600 and 7200 (framed rates), and the peer markers (S115=1): both sides with them (ZyX, also from `+MS=V32B`), and only one side with them (V.32bis at 14400). Data both ways must arrive without errors |
| `vwb` `TestShortPair`, `TestRateFallsWithLength`, `TestInterferers`, `TestOtherRates` | Two V.wb modems on a model of a copper pair (a port of the C++ line model): the rates at 0.5, 1, 3 and 5 km, with interferers, and at 48000 and 192000 Hz. Data both ways must arrive without errors |
| `vwb` `TestClockOffset`, `TestRetrainAfterDropout` | A clock offset of 100 ppm for 120 s with no errors, and one retrain after the line drops out. With the race detector or `-short`, the long runs are shorter |
| `at` `TestLeasedAgain` | The permanent connection of `&L1` between two terminals: S0 answers with no ring, both calls start again after the line is cut for 3 s, and `ATH` stops them |
| `fax` `TestT38V34` | A document over V.34 half-duplex on T.38 between two machines: both with it (33600 bit/s, also with lost packets), and with only one side that offers it (V.17) |
| `internal/interop` `TestFaxT38GoToCpp`, `TestFaxT38CppToGo` (V.34 cases) | Three pages over V.34 half-duplex on T.38 between the Go machine and the C++ machine, in both directions, also with lost packets: both report V.34 at 33600 bit/s |
| `pump.TestVWB` | Two V.wb pumps at 96000 Hz with echo and noise connect at 148656 bit/s, and text goes both ways |
| `dmodem` `TestWideband` | Two modems at 96000 Hz: V.wb comes up with LAPM, and 100 kB go both ways byte for byte |
| `pump.TestZyXRetrain` | A retrain and a rate renegotiation (to 12000 bit/s) in ZyX, with data before and after |
| `v34` `TestGoldenV90Frames`, `TestGoldenV90Enc`, `TestGoldenV90Tx` | The V.90 digital modem against the C++ code: the linear value of each codeword in both laws, the DIL descriptor, CP and MP frames (and their parse), the data mode encoder with no shaping and with each shaping frame size and look-ahead, and 9000 samples of the transmitter through Sd, TRN1d, Jd, Jd', the DIL, Ri and the encoder, and V.92's QTS and ANSpcm. All are bit-exact |
| `v34` `TestGoldenParams`, `TestGoldenShell`, `TestGoldenData`, `TestGoldenMP` | The V.34 data mode against the C++ code: the parameters of each rate, the shell mapper, the trellis codes, the symbols of the transmitter (with each code, the auxiliary channel, the precoder and the non-linear encoder), the bits of the receiver on these symbols with noise, V.FC, and the MP frames. All are bit-exact |
| `v34` `TestLoop` | The transmitter to the receiver at each rate of each symbol rate, with each trellis code, with and without expanded shaping, the auxiliary channel and the precoder, with noise; and V.FC at each rate. The data must arrive without errors |
| `fax` `TestClass1Send`, `TestClass1Receive` | A class 1 engine and a T.30 machine on one line. A test DTE runs T.30 with the class 1 commands, as fax software does: it sends a page to the machine, and receives a page from it. On the audio, on T.38, and on T.38 with local TCF. The pages arrive bit for bit |
| `fax` `TestClass1V34Sends`, `TestClass1V34Receives`, `TestClass1V34CallsOneWithout`, `TestClass1V34AnswersOneWithout` | Ports of `dsp/test/class1_v34_test.cpp`: a DTE on a class 1.0 engine sends and receives a page on V.34 half-duplex against a Go T.30 machine (also with `+F34=6`); a remote without V.8 gets class 1 |
| `at` `TestConnectResults` | `CONNECT` as the C++ modem gives it: the numbers of `ATV0`, `ATX0`, `FAST` for PEP and `/CVM` for V.cvm |
| `at` `TestV8Reports` | A V.34 call between two terminals with `+A8E=6` and `+A8E=,5`: the V.8 reports before `CONNECT`, the same octets as the `call_v8_reports` script of the C++ modem |
| `at` `TestClass10Commands` | `+FCLASS=1.0` and `+F34`, as the `at` script of the C++ modem has them |
| `link/compress` `TestAdcFirmwareVectors`, `TestAdcRoundTrip` | Hayes ADC against the 43 frames of the firmware's own output, and round trips |
| `link` `TestLapmHayesAdc`, `TestLapmHayesPeer` | The Hayes XID sets between two links and from the XID command of a Hayes modem: ADC, V.42bis or no compression |
| `at` `TestRingCadence`, `TestRingPulses` | `#B3`, the ring cadence meter, with the lines of the C++ test; bursts of ring pulses to `RING`, S0 and S1 |
| `fax/tiff` `TestReadCodings`, `TestReadPix`, `TestRoundTrip` | TIFF files of libtiff (not compressed, MH, T.4 and T.6, grey and RGB) read as the same page; pages written and read again |
| `fax/t4` `TestHeaderRows` | The header line above the rows of a page, as the C++ test has it |
| `fax` `TestFileFax` | Two TIFF files sent with header lines to a machine that receives into a TIFF file, with and without ECM |
| `dmodem-worker` `TestWorkerFax` | A `faxsend` call and a `fax` call on the worker: the Statistics events, `FAX` at the end and the received file |
| `fax` `TestClass1SendECM`, `TestClass1ReceiveECM`, `TestClass1T38Lost`, `FuzzClass1T38` | Class 1 over T.38: ECM blocks that the DTE frames itself, each way (the engine takes the frames out of the bits of the DTE, and gives frames to the DTE as bits). A V.21 frame that lost a packet goes to the DTE with a bad FCS. The fuzz test gives the engine any IFP packets |
| `at` `TestFaxCommands`, `TestFaxCall` | The class 1 commands and their results; a class 1 call through the AT interpreter to a T.30 machine: the DIS, the DCS, the TCF and the CFR |
| `fax` `TestClass2` | Two class 2 engines on one line, in classes 2 and 2.0, with and without ECM. A test DTE sends two pages with `+FDT` and `+FET`, and the other receives them with `+FDR`. The pages arrive bit for bit, and both sides give the session reports and the hangup status 0 |
| `at` `TestFax2Commands`, `TestFax2Call` | The class 2 settings and their reports; a class 2 and a class 2.0 call between two terminals: the IDs, the DIS and the DCS, a page with `+FDT`, and `+FDR` on the other side |
| `fax` `TestPoll`, `TestClass2Poll` | A caller polls an answerer with a document: in T.30 (with SEP, PWD, NSF, NSC and NSS, and EOM between a fine and a standard page), and with two class 2 engines in classes 2 and 2.0 (`+FPO`, the poller's `+FDR`, the reports of the CIG, SEP, PWD and NSC). With and without ECM; the pages arrive bit for bit |
| `fax` `TestPRISenderAsks`, `TestPRIReceiverAsks`, `TestPRIRolesSwap` | Ports of the `T30Pri` tests of `dsp/test/fax_test.cpp`: the sender or the receiver asks for a procedure interrupt, with and without ECM. A host that takes it stops both machines, then phase B starts again and page 2 goes; without `Interrupts` the call goes on; a host that does not answer gets MCF after T3. The roles swap after an interrupt with ECM |
| `fax` `TestDoubleSided`, `TestRecordingLength` | The double-sided mode of each pair of settings (a port of `T30.DoubleSided`), and the recording length of each `RecLength` in the DIS and the DCS |
| `fax` `TestClass2PartialPages` | `+FFC`'s lnc 2 divides a fine page of 2500 rows into 2286 and 214 rows for an A4 session; lnc 1 refuses it with the hangup status 46 |
| `fax` `TestClass6`, `TestClass6Poll`, `TestClass6NoData` | Class 6 between two engines with `#B0` and `#B1` (CONNECT FAX, the pages bit-exact, DISCONNECT0), a class 6 poller and a class 2.0 machine with a document, and DISCONNECT1 when the DTE sends nothing |
| `at` `TestZfaxCommands`, `TestZfaxCall` | The `#` commands and their limits, and a class 6 call between two Go modems through the AT commands |
| `interop` `TestFax6Cpp` | The Go class 6 engine sends to, receives from and polls the C++ fax machine |
| `at` `TestFax2PacketProtocol`, `TestPPTimeout` | A page between two Go modems with `+FPP=1` (a port of `Core.Fax2PacketProtocol`): the results and the page in packets, `<DLE>A` and `<DLE>W`, `<SOH>`, a lost octet and `<ENQ>` each with a `<NAK>`; the length octet again after 3 s, a raw `<DC1>`, and `+FPP=0` after `+FCLASS` |
| `TestClear`, `v110` `TestRoundTrip`, `TestMasks`; `at` `TestCBST` | The clear channel between two Go modems: 64 kbit/s in A-law and mu-law, V.110 at rates of each intermediate rate with the answerer's hunt, 1200 and 56000 bit/s set on both sides, the data both ways and the V.110 exit; the frames of each rate through frame sync; the fill masks; `+CBST` |
| `interop` `TestPeerClear` | The clear channel with the C++ modem (`+B2=7`), each side calling: 64 kbit/s and V.110 at 2400, 9600, 19200, 38400 and 56000 bit/s |
| `link` `TestLink` (X.75, V.120), `TestLapbSlowDTE`, `TestLapbCalledEndStarts`, `TestLapbRemoteDisc`, `TestPPPSync`, `TestB2FromCAPI`; `TestClearB2`; `at` `TestB2` | X.75 and V.120 on a clean and a noisy line, a slow DTE (RNR), crossed SABMEs, a release by the remote; PPP frames both ways with a bad FCS dropped; the B2 numbers; B2 on a clear channel between two Go modems, with asynchronous and synchronous V.110; `+B2` |
| `interop` `TestPeerB2` | X.75, V.120 and PPP on a clear channel with the C++ modem, each side calling |
| `link` `TestZDES*`, `TestLapbZDES`; `at` `TestATCK` | The DES example of FIPS 46 with the packed key, the ATCK key, PKDS, the key check, the IV and CFB (the values of the C++ tests); the encryption on X.75 and V.120 between two links on a noisy line, a remote without it, S102 bit 3; `ATCK` |
| `v8bis` `TestMSEncoding`, `TestAckNak`, `TestTreeWithLevel3`, `TestVARCBlock`; `pump` `TestV8bisSignals`, `TestV8bisMessages`, `TestV8bisCall`; `at` `TestA8E` | The messages of V.8 bis (the values of the C++ tests and of BinModem); each signal through the detector of the other station at two levels; a CL and an MS back to back on each channel of V.21; V.8 bis then V.34 between two Go pumps; `+A8E` |
| `interop` `TestPeerV8bis` | V.8 bis then V.34 with the C++ modem, each side calling |
| `TestCallStatsNone`, `TestCallStatsV34`, `TestCallStatsPEP`; `at` `TestATI` | The statistics before the first call; a V.34 call between two Go modems (the line, the coding, the characters during the call; the cause of each end after the caller's hang-up); the rows of PEP and its carriers; `ATI`, `ATI6`, `ATI11` and `ATI12` |
| `interop` `TestPeerStats` | The statistics of the Go modem in a V.34 call with the C++ modem: the modulation, the line, the coding, the SNR, the carrier and timing offsets and the characters of each side |
| `TestTMONone`, `TestTMOV34`; `at` `TestTMOCommand` | `+TMO` before a call (the identity, the modes, the lists, the forms that give `ERROR`), the objects of a V.34 call between two Go modems and after `ATZ`, and the command through the terminal |
| `TestDiagNone`, `TestDiagV34`, `TestRockwellRate`, `TestRobbedFrames`; `at` `TestDiagCommands`; `pump` `TestV34Echo`, `TestGoToGoV90` | `AT&V1` and `AT#UD` before a call, during a V.34 call between two Go modems, after the hang-up and after `ATZ` in a call; the rates of `AT&V1`; the robbed bit frames; the commands; the echo levels, the far echo's delay, the offsets and the INFO bits of V.34 with echoes; the DIL of V.90's analogue modem |
| `at` `TestSregCommands`, `TestIdentity`, `TestKept`, `TestProfile`, `TestNvram`, `TestConnectReports`, `TestKeyAbort` | The commands of one register and their errors, `ATI` and `+G`, the kept parameters, `AT&V`, `AT&W` with a store in memory and one that cannot be written, the reports before `CONNECT`, a character that stops the handshake |
| `country` `TestFind`, `TestCallAttempts`; `q850` `TestCauses`; `pump` `TestBusyPart`; `at` `TestCountry`, `TestAnswerMin` | The countries by code and by name, the countries of the tones only, the call attempts by the rules of Bulgaria, the Q.850 texts and the values of SIP, the parts of a busy tone, `+GCI`, a busy number dialled again (`DELAYED`, `AT*D`, `+CEER`), the wait on hook, and the least time to the auto answer in France |
| `interop` `TestPeerZDES` | DES and triple DES with the PKDS key, and DES with the ATCK key, with the C++ modem on X.75 and V.120, each side calling |
| `TestRelay` | A relayed call between two Go modems (a port of `CoreRelay` of `core/test/core_test.cpp`): the caller hears the answer tone, both connect at the relay's rates, every octet value both ways through a small window, and the end of the relay ends the call |
| `pump` `TestCallProgAnswer`, `TestCallProgBusy`, `TestCallProgSIT`, `TestCallProgDial`, `TestCallProgHold`; `at` `TestDialBusy`, `TestDialHold` | Call progress: the hand-over on 2100 Hz and 2225 Hz, `NO ANSWER` after S7, a busy tone with X4 and X1, a ringing tone that is no busy tone, the special information tone, DTMF dialling after a dial tone (the digits decoded again), `NO DIALTONE`, the hold at a `;`; `BUSY` and `NO ANSWER` through the AT commands, and `ATD` after a `;` to `CONNECT` |
| `dsp` `TestCngDetect`, `at` `TestFaaCommands`, `TestAdaptiveFax`, `TestAdaptiveData` | The CNG detector (bursts, a burst cut short, a tone too long, the answer tone); `+FAA`; a Go fax machine that calls a modem with `+FAA=1` (by its CNG, and by its CM in V.34): `FAX`, `CONNECT`, the DIS out and the DCS back; a data caller: `DATA` and `CONNECT`, and from class 6 `CONNECT` alone |
| `fax` `TestClass2PollV34` | Polling between two class 2.0 engines on V.34 half-duplex: the session at 33600 bit/s, the pages bit-exact |
| `interop` `TestFax2CppPollV34` | V.34 polling between the Go class 2.0 engine and the C++ fax machine, both ways |
| `fax` `TestClass2Interrupt` | Two class 2.0 engines with `+FIE=1`: `<DLE>!` on the sender, `+FET:3` and `+FPS=5` on the receiver, `+FVO` on both, then `ATA` and `ATD` and the second page |
| `at` `TestFax2PollCommands` | `+FLP`, `+FSP`, `+FPI`, `+FSA`, `+FPA`, `+FPW`, `+FAP` and `+FNS`, with the class 2 names |
| `internal/interop` `TestFaxPoll`, `TestFax2CppPoll` | The Go T.30 machine and the Go class 2.0 engine poll the C++ fax machine and are polled by it, with and without ECM: two pages arrive bit for bit |
| `internal/interop` `TestFax2Cpp` | The Go class 2.0 engine against the C++ fax machine, in both directions, with and without ECM: two MH pages arrive bit for bit, the Go side gives `+FHS:00` and the C++ side ends with success |
| `at` `TestV92Commands` | `+PMH`, `+PMHT`, `+PIG` and `+PCW` keep their values, the hold that we grant goes to the modem at the call, and `+PMHR` gives `ERROR` without a V.92 call |
| `at` `TestCallV32` | Two terminals with `+MS=V32B` and the rate limits |
| `at` `TestCallCompression` | `+DS`, `+DS44` and `+DSZ` between two terminals: zstd, V.44, V.42bis or none, and `NO CARRIER` when `n` 1 is not met |
| `internal/interop` `TestCallCpp` | A Go pump calls the C++ D-PBX worker `dmodem-dpbx-diag` over the media bus, in 6 modes: V.22bis, V.22, V.21, Bell 103 forced, V.22bis with the C++ automode, and V.34 |
| `link/compress` `TestGoldenCpp`, `TestGoldenMNP5`, `TestGoldenMNP7`, `TestGoldenV44`, `TestGoldenZstd` | The V.42bis, MNP 5, MNP 7, V.44 and zstd encoders and decoders against `testdata/v42bis.txt`, `testdata/mnp5.txt`, `testdata/mnp7.txt`, `testdata/v44.txt` and `testdata/zstd.txt` from the C++ code (V.44 also at its smallest and middle parameters; zstd with a small window that slides, a large block, and the dictionary of V.cvm; MNP 7 with a weight that rescales all trees and with a full pool): text, short and long strings, random data, all byte values, runs and counts |
| `link` `TestLink` | Two Go links: LAPM with and without V.42bis, FCS-16, a line with a bit error rate of 1e-4, no detection, one side without error correction; MNP with MNP 5 and with V.42bis, in octets and in HDLC frames, small k and N401, a noisy line, and MNP against the default on each side. V.44 clean and noisy, at the smallest parameters on each side, against V.42bis alone on each side, V.44 alone against V.42bis alone (no compression), and V.44 against MNP alone. zstd clean and noisy, with the dictionary on both sides and on one side, with a small window, against V.44 and V.42bis alone on each side, against MNP alone, and with a dictionary that does not fit in the window (then V.44). V.44 from the preset dictionary on a noisy line. MNP 7 clean and noisy, in octets, MNP 7 alone, against MNP 5 alone on each side, MNP 7 alone against MNP 5 alone (no compression), and V.42bis before MNP 7 |
| `link/compress` `TestMNP7RoundTrip` | Random data with runs through an MNP 7 encoder and decoder, with flushes after 1, 13, 256 characters and none |
| `link` `TestLinkZstdRetry` | An answerer that ignores an XID command with zstd: the caller offers again without zstd, and the link comes up with V.44 |
| `link` | Also a slow DTE and a remote modem that stops |
| `link` `TestHSTCourierXID`, `TestHSTChoice`, `TestHSTCourierFrames`, `TestHSTGrant`, `TestHSTLink` | HST in the XID of a recorded Courier call: the response, the DM and the change to HST at each side. The start rate from the offers of two links. The first frames of a Courier to the link of HST. The grant of an ask, and the turn back when nothing comes after it. Two links of HST, on a clean line and with a bit error rate of 1e-4: data both ways, with turns of the channels |
| `dmodem` `TestHSTCourier` | Two Go modems with `+MS=HST` and V.42 through G.711: V.22bis, the change to HST at 9600 bit/s, and data both ways |
| `internal/interop` `TestPeer` | The whole Go modem against the C++ modem `dmodem-cpppeer`, in both directions (Go calls C++, C++ calls Go). The cases are each modulation, no compression on each side, no V.42 on each side, and MNP: MNP only on each side, octet frames, MNP 7 (the default of both), MNP 5 (the Go modem without MNP 7), V.42bis and no compression. MNP 7: in octets, the Go modem with MNP 7 alone, and on V.32bis with noise at 3%. V.44: both sides, the smallest parameters on each side, the C++ modem without V.44 (`+DS44=0`, then V.42bis) and with V.44 alone (`+DS=0`), the Go modem with V.44 alone against V.42bis alone (no compression), and V.44 on V.32bis with noise. zstd: both sides, without the dictionary on each side, the Go modem with a small window, the C++ modem without zstd (`+DSZ=0`, then V.44), and zstd on V.32bis with noise. V.32bis at 14400 bit/s with white noise at 1% and at 3% of the signal's rms (40 dB and 30 dB), V.32bis with MNP, V.32 at 9600 bit/s, V.32bis limited to 7200 bit/s by the C++ modem, V.32terbo at 19200 bit/s on a clean line and at 16800 bit/s with noise (about 26 dB), V.32terbo against a C++ modem with V.32bis alone (14400 bit/s), and V.8 (`+MS=V34` on the C++ modem), which must agree on V.34 at 33600 bit/s. Each side sends data and the test checks that the other side receives the same bytes. Both `CONNECT` lines must show the same protocol and compression, and the rate where the case gives one |
| `internal/interop` `TestPeerV34Phase2` | V.8 and phase 2 of V.34 between the Go modem and the C++ modem, in both directions. Both must take the other's INFO0 and INFO1, and the caller must have the symbol rates of the answerer. The test reads the logs of both modems |
| `internal/interop` `TestPeerQuirkFritzBox`, `TestPeerV34EarlyL1` | V.34 calls with the answerer's ANSam at 2090 Hz (the `fritzbox` quirk), with the Go modem and the C++ modem as each end; the C++ answerer with `DSP_V34_EARLY_L1=290`: the Go caller takes the early L1, with no retrain for "no L1" |
| `internal/interop` `TestPeerV34` | A whole V.34 call between the Go modem and the C++ modem, in both directions, with LAPM and V.42bis: 33600 bit/s on a clean line, and with white noise of rms 20, 60 and 120 in sample units (24000 to 33600 bit/s). Both `CONNECT` lines must show V.34 and the same rate, and each side must receive the other's data |
| `internal/interop` `TestPeerV34Echo` | A V.34 call between the Go modem and the C++ modem on a 2-wire line with an echo of 0.3 at each side, in both directions. Both cancellers must take the echo away: the call connects at V.34 and the data arrives both ways |
| `v34` `TestSyncFrames`, `TestMakeInfo0d` | The finder of Ja and CP frames on a stream of bits (two good frames, then one with a bad CRC), and the fields of INFO0d |
| `internal/interop` `TestPeerV90` | V.90 calls between the Go modem and the C++ modem, the Go modem as the digital modem (C++ `S117=2`) and as the analogue modem (C++ `S117=1`), in both directions, clean, with noise of 4, 20 and 60, and on an A-law line. Both modems show V.90 in `CONNECT` (56000 bit/s down and 33600 up on a clean line), the Go modem is at the correct end, and 4000 and 3000 bytes arrive both ways with LAPM and V.42bis |
| `internal/interop` `TestPeerV90Echo` | A V.90 call on a line with an echo of 0.3 at each side, the Go modem at each end, in both directions. The Go canceller takes the echo away (of its PCM output as the digital modem, at 8000 Hz as the analogue modem), and the data arrives |
| `internal/interop` `TestPeerV90Change` | V.90 calls in which the C++ modem or the Go modem retrains or renegotiates 1 s into a transfer, the Go modem at each end, in both directions. The other modem follows, and the data arrives whole |
| `v34` `TestV90RxPhase3` | The Go digital modem's transmitter through a line with an echo path and noise into the PCM receiver, in both laws: Sd-bar, the training, Jd and Jd', the DIL (no pad, no robbed bits, rising levels), and CPt and CP designs of 40 bits a frame or more |
| `v34` `TestV91`, `BenchmarkV91` | Two V.91 modems through G.711 with a delay: mu-law, A-law, A-law to mu-law (fewer codes), robbed bits in one data frame interval (a second constellation, 61333 bit/s), the control channel, a retrain of one side, and a silent side (the escape to V.34). Both modems must choose the same rates, and the data must arrive without errors both ways. The benchmark runs a second of the data mode of both modems (about 3 ms) |
| `pump.TestGoToGoV91` | Two Go pumps with V.91: a V91 caller to a V91, a V90 and a V92 answerer (62666 bit/s both ways), and a silent answerer, after which both go to V.34 |
| `internal/interop` `TestPeerV91`, `TestPeerV91Escape` | V.91 calls between the Go modem and the C++ modem, in both directions, in mu-law and A-law, and a V.91 caller to a V.90 answerer each way. Both `CONNECT` lines show V91 at 62666 bit/s, and the data arrives whole with LAPM and V.42bis. When the Go modem sends nothing in V.91, both modems go to V.34 and connect |
| `v34` `TestGoldenK56Enc`, `TestGoldenK56Train`, `TestGoldenK56Rx`, `TestGoldenV91` | The K56flex encoder, the digital modem's training, the analogue modem's PCM receiver and two V.91 modems against `testdata/pcm_golden.txt` from the C++ blocks. They are bit-exact: the codes, the receiver's events and the bits it decodes |
| `v34` `TestK56Rx`, `BenchmarkK56Rx` | The digital modem's training and data through a line with an echo, noise, and the pad and robbed bits of the network (none, 3 dB with one robbed symbol). The receiver must find Js, the pad, the robbed bits and the MP, and decode the data without errors. The benchmark runs about 9 s of the line (about 55 ms) |
| `pump.TestGoToGoK56`, `pump.TestK56Retrain` | Two Go pumps with K56flex (56000 bit/s down), then a retrain of each side and a renegotiation of each side (the analogue modem to 50000 bit/s). The data after it must arrive |
| `internal/interop` `TestPeerK56`, `TestPeerK56Reneg` | K56flex calls between the Go modem and the C++ modem, in both directions, in mu-law and A-law, then a renegotiation by each end of each modem. Both `CONNECT` lines show K56Flex, and the data arrives whole with LAPM and V.42bis |
| `v34` `TestGoldenX2Rec`, `TestGoldenX2Train`, `TestGoldenX2Rx`, `TestGoldenX2Sym` | The x2 records, the server's training, the client's receiver and symmetric x2 against `testdata/pcm_golden.txt` from the C++ blocks. They are bit-exact |
| `v34` `TestX2Rx`, `BenchmarkX2Rx` | The server's training and data through a line with noise. The client's receiver must decode the data without errors. The benchmark runs about 52 ms |
| `pump.TestGoToGoX2`, `TestGoToGoX2Sym`, `TestX2Reneg` | Two Go pumps with x2 (32000 bit/s down, 24000 up), with symmetric x2 (64000 both ways), and a rate change by each side. The data after it must arrive |
| `internal/interop` `TestPeerX2`, `TestPeerX2Reneg` | x2 calls between the Go modem and the C++ modem, in both directions and both laws, symmetric x2, and a renegotiation by each client. The data arrives whole with LAPM and V.42bis |
| `v54` `TestSelfCheck`, `TestPrbs9`, `TestLoop2`, `TestBer`, `BenchmarkLoopIdle` | V.52's pattern, loop 2 between two loop tests (granted and refused), and the error rate test with errors put in. The benchmark is the cost of the loop test in the data path when no test runs |
| `at` `TestTestCommandsOffline`, `TestLoop2Call` | The test commands without a call, and loop 2 in a V.22bis call between two terminals: the self-test, the DTE's data round the loop, `+TTER`, and a loop that B refuses |
| `internal/interop` `TestPeerLoop2` | Loop 2 between the Go modem and the C++ modem in V.32bis (V.54's patterns), V.22bis and V.22 (the pump's signals): each modem asks the other, with the self-test (no bit errors) and with the DTE's data |
| `dsp` `TestDtmf`, `BenchmarkDtmfDetect` | Each DTMF key at both levels with noise: each key once and in order, and no key from noise |
| `dmodem` `TestContactID`, `internal/interop` `TestPeerContactID` | Contact ID between two Go modems, and between the Go modem and the C++ modem as each end: the messages arrive and get `ACK`, and a bad line gets `ERROR` |
| `sms` `TestSubmit`, `TestLimits`, `TestDeliver`, `TestOthers`, `TestReports`, `BenchmarkToDTE` | The TPDUs against known encodings: the 7-bit alphabet, its escapes, UCS2, the longest texts, a skipped header, 8-bit data and the reports. The benchmark decodes a full message (about 1.3 µs) |
| `dmodem` `TestSMS`, `internal/interop` `TestPeerSMS` | Fixed-line SMS between two Go modems, and between the Go modem and the C++ modem as each end: a submission, a delivery and a raw TPDU arrive and get `OK`, a bad line gets `ERROR`, and `SMS_REL` ends the call |
| `dmodem` `TestV29FP`, `internal/interop` `TestPeerV29FP` | V.29 FastPOS between two Go modems, and between the Go modem and the C++ modem as the terminal and as the host: requests and replies in their own bursts |
| `dmodem` `TestV26`, `internal/interop` `TestPeerV26` | V.26 ter and V.26 bis at 2400 and 1200 bit/s between two Go modems, and between the Go modem and the C++ modem as each end: the text goes both ways, at the rate that `+MS` sets |
| `pep` `TestPEPConnect`, `TestLoadingRecord`, `TestConstellations`; `dmodem` `TestPEP`, `internal/interop` `TestPeerPEP` | PEP between two modems on a line with delay and noise: the rates and 6000 octets each way. The loading record, and Telebit's points. PEP between two Go modems with V.42, and between the Go modem and the C++ modem as each end: the text goes both ways |
| `vcvm` `TestComb*`, `TestParam*`, `TestInfo0`, `TestMp`, `TestMessages*`, `TestLoading*`, `TestProbeClean`, `TestStartup*`, `TestData*`, `TestModem*`; `rs` `Test*` | Ports of `dsp/test/vcvm_test.cpp`, `vcvm_startup_test.cpp` and `vcvm_data_test.cpp` without the AMR cases: the combs and the parametric mode through a line with a delay, a gain and a clock difference; INFO0 and MP; the messages in P20 and V.21; the choice of the loading; the probing; the start-up of two DCEs at 8000 and 16000 Hz; the data mode, its control sequence and the loss of the signal; two DCEs that connect, renegotiate, retrain and recover from a cut of the line. The Reed-Solomon code corrects errors and erasures up to its limit |
| `varc` `TestV8Block`, `TestCLAndAgreement`, `TestFramingExamples`, `TestSyncWords`, `TestPackerUnpacker`, `TestArqThroughLoss`, `TestG711Stations`, `TestL16Stations`, `TestHello`, `TestProbeFit` | Ports of the cases of `dsp/test/varc_test.cpp` for these parts: the examples of the specification (the block, the CL and its FCS, the layout, the scrambler's mask, an ACK frame, a table, the check octets of a code, the sync words); frames through erasures and errors; the stream through a channel that loses frames; two V.ARC/G.711 ends and two V.ARC/L16 ends that load the line, go to the light code, go back to the full code after lost packets and carry a stream each way, at the same rates as the C++ test; the handshake through mu-law; the fit of the probe |
| `varc` `TestTrellisGrid`, `TestTrellisDecode`, `TestLDPCCode`, `TestLDPCCells`, `TestQAMStations`, `TestPCMWaveStations`, `TestQAMFittedStations`, `TestSCPulseEven`, `TestQAMLDPCReceiver`, `TestSCRoundTrip`, `TestResampler` | Ports of the single-carrier cases of `varc_test.cpp`: the shell mapper and the trellis code, and blocks through noise; the low-density code and its cells; two V.ARC/QAM ends, two PCM waveform ends and two fitted QAM ends (fit 1) that load the line and carry a stream each way through mu-law, at the C++ rates or more; the even pulse; a receiver at 48000 Hz that asks for the low-density code and reads each block; plain tables of each size both ways; a tone through the resampler of fit 1 |
| `varc` `TestPoints`, `TestDMTPlan`, `TestDMTStations`, `TestSlowedDMT`, `TestWatchMessages` | Ports of the DMT cases of `varc_test.cpp`: the PAM and QAM points and their slicers; the plan of 8000 Hz (tones, pilots, superframe, starting table); two V.ARC/DMT ends that load the line and carry a stream each way; the same at half the speed through `Faster` and `Slower`; SLOWED and AGAIN on the handshake's carrier |
| `varc` `TestLockedPlan`, `TestLockedClean`, `TestLockedTwoLaws`, `TestLockedRobbedBit` | Ports of the PCM locked cases of `varc_test.cpp`: the sync words, the sizes of the starting table, the rates and the tables; two ends on a clean path in each law (7 bits a sample), through a change of law each way, and through a robbed bit and lost packets, with a stream each way |
| `varc` `TestLZExample`, `TestLZStream`, `TestSqueezeAgrees`, `TestSqueezeLostFrames`, `TestSqueezeLostAnswer`, `TestSqueezeNone`, `BenchmarkLZ` | Ports of the compression cases of `varc_test.cpp`: the LZ example of the specification, octet for octet each way; writes of all sizes cut anywhere, text to less than half its size, noise that does not grow much, and a stream of another format; two ends that agree on the best common method while the stream runs, through lost frames and a lost answer; no common method, and a far end with none |
| `TestVARC` | Two Go modems: V.ARC/G.711 on a clean path, V.ARC/DMT after V.ARC/G.711 on a path 6 dB down, V.ARC/PCM locked, the PCM waveform after PCM locked on a path that filters, and fitted V.ARC/QAM, with text each way |
| `TestVARCOffers` | Two Go modems: V.ARC beside V.34 (`+VARCBIS`), after V.8 bis, with the bit of one pair of wires, and with a baud asked for, with text each way |
| `internal/interop` `TestPeerVARCOffers` | The same four ways with the C++ modem as each end: data both ways whole, and the line of the Go log that shows the way |
| `at` `TestVARCCommands` | `+VARCBIS`, `+VARC` and the 2W names of `+MS`: the answers, the ranges and the settings |
| `internal/interop` `TestPeerVARCZ` | V.ARC with `+VARCZ=1` at both ends, with the C++ modem as each end: V.44 each way, and data both ways whole |
| `internal/interop` `TestPeerVARC` | V.ARC/G.711 between the Go modem and the C++ modem as each end, in mu-law and in A-law, V.ARC/DMT as each end (the C++ modem with `DSP_VARC_LINE=wave`), V.ARC/PCM locked as each end, the PCM waveform as each end (the C++ modem with `DSP_VARC_LINE=wave`), and fitted V.ARC/QAM as each end, all with LZ each way: V.8, the handshake, CONNECT, and data both ways whole |
| `dmodem` `TestVCVM`, `at` `TestCallVCVM`, `TestCVM`, `internal/interop` `TestPeerVCVM` | V.cvm between two Go modems (V.8, the start-up, CONNECT at 3500 bit/s, V.42, text both ways); `+CVM`, `S44`, `S45` and `CONNECT 3500/CVM`; V.cvm between the Go modem and the C++ modem as each end: the text goes both ways, with no compression, with zstd, and with V.44 from the preset dictionary on both sides |
| `pump` `TestV61Data`, `TestV61Voice`, `TestV61SilenceDataAlone`, `TestV61Control`, `TestV61Words`, `TestV61Cleardown`, `TestV61Renegotiate`, `TestV61Audio`, `BenchmarkV61Data`; `internal/interop` `TestPeerV61`, `TestPeerV61Renegotiate`, `TestPeerV8bisASVD`; `dmodem` `TestV61`; `at` `TestSVD` | Ports of the V.61 tests of `dsp/test/pump_test.cpp`: data alone on lines with an echo and noise at both symbol rates; voice plus data with a tone on each microphone (each side must hear the far tone as 85% of the speech at 30 dB, 80% at 20 dB with the noise of G.711); a silent microphone gives frames of data alone; the bits marked * of Table 6 inverted; B13 and B14 of rate word 1 set; an R3 with all the common rates; an R2 that calls for a cleardown; a rate renegotiation and a retrain by either side; the audio path alone. V.61 between the Go modem and the C++ modem as each end, with data alone and with voice plus data (each side hears the far tone), and a rate renegotiation by the C++ modem: the text goes both ways. V.8 bis with ASVD offered between the Go modem and the C++ modem as each end, and between two Go modems with voice paths: V.8 bis chooses ASVD and the call goes on in V.61. `+ASVD`'s and `+DSVD`'s range and value |
| `link` `TestV76`, `TestV76Refused`, `TestV76Voice`, `TestV76VoiceResponderOpens`, `TestV76VoiceSilence`, `TestV76VoiceHeader`, `TestV76VoiceResponderDLCI`, `TestV76VoiceDiscAgain`, `TestV76TwoOctetAddress`, `BenchmarkV76Voice`; `link/h245` `TestMessages`, `TestExtensions`; `pump` `TestV8bisCall`; `internal/interop` `TestPeerDSVD`; `dmodem` `TestDSVD` | Ports of the V.76 and H.245 tests of `link/test/link_test.cpp`: the messages against the encodings of an ASN.1 compiler, extensions passed over, messages cut short; the data channel with and without bit errors; the channels that the responder refuses; voice both ways beside the data, opened by either end; the silence of Annex B (comfort noise within 10 dB of the room, more line for the data); the audio header and its sequence numbers; the DLCI of the responder and crossed opens; the DISC sent again; a two-octet address. V.8 bis chooses DSVD only when both ends offer it. DSVD between two Go modems and between the Go modem and the C++ modem as each end, with and without voice: each side hears the far tone, and the text goes both ways |
| `ebcdic` `TestPages`, `TestDetect`; `at` `TestDEBC`, `TestCallDEBC` | Each code page both ways for every octet, "AT", the digits, CR and "/"; how the first two octets tell EBCDIC from ASCII with any parity. The range of `+DEBC`; an EBCDIC line found from its "AT" with its echo and `OK` in EBCDIC, ASCII again, `<mode>` 2 and 0. A call with an EBCDIC DTE (`+DEBC=1,1,500`): `CONNECT` in EBCDIC, the data changed each way, and the escape in EBCDIC |
| `voice` `TestVectors`, `TestFormats`, `TestRoundTrip` | Each `+VSM` format against the golden vectors of the C++ codec (the same bits), the table of formats, and the quality of each coding |
| `dsp` `TestCallTone*`; `voice` `TestEngine*` | The cases of `dsp/test/call_tone_test.cpp`: the ringing tones of six networks, the rates and levels, the busy tones, what is no call progress tone (noise, speech), the answer tones and the time after a ring. The engine's streams, the end codes, the resampling, the tones, the events, and Type II caller ID as in `TEST(Core, CallerIdOnTheCall)` |
| `at` `TestVoiceCommands`, `TestVoiceDial`, `TestVoiceLineGone`, `TestVoiceEvents`, `TestVoiceTimes`, `TestVoiceStream` | The scripts `voice.txt` and `voice_dial.txt` of the C++ modem with the same text and times (within a block of 20 ms), and `TEST(Core, VoiceLineGone)` and `TEST(Core, VoiceEvents)`: the commands, `+VSM`, `+VTS`, the rings, busy and answer tones of a voice dial, `NO ANSWER`, the line that ends each command, and the streams |
| `at` `TestHashDialect`, `TestVoiceCallingTone`, `TestVoiceFaxCall` | `TEST(Core, VoiceHashDialect)`, `TEST(Core, VoiceDataCallingTone)` and `TEST(Core, VoiceFaxCall)` of the C++ modem with the same text: the `#` dialect, `VCON`, and `+FAA` in voice mode with a class 1 caller and the calling tone of a data modem |
| `cid` `TestReceiver`, `TestFromLine`; `at` `TestCallerIDCommands`, `TestCallerIDIdle`, `TestCallerIDFromLine` | The cases of `TEST(Core, CallerIdBeforeRing)` and `TEST(Core, CallerIdFromLine)` of the C++ modem: V.23 and Bell 202 FSK, the DTMF segments, a bad checksum, the message waiting indicators and SMS; a SIP caller after the first RING only, in each format; the commands, `AT&V` and `+VRID` |
| `pump` `TestV34Aux`; `internal/interop` `TestPeerV34Aux` | The auxiliary channel of V.34 between two Go pumps when both ask and when one asks, and calls with the C++ modem (`*S1` on both ends) each way, with the text both ways |
| `at` `TestZsecCommands`, `TestZsecCall`, `TestFIT` | The security script of the C++ modem: the table of `*V`, the errors, the supervisory password, `*S` and `-SEC`. Calls with `*G3` (a wrong password, then the right one, then the data both ways), three wrong passwords, and the call backs of `*G4` and `*G5` (with S5). `+FIT=3,0` after the `ERROR` of `+FTH=3`: `NO CARRIER` 3 s later and `+FCLASS` 0 |
| `link` `TestUsrFeature`, `TestUsrFeatureSwitches`; `at` `TestX2UPCommands`; `internal/interop` `TestPeerX2UP` | The host against a Courier of the test that keeps the change (`0a 02 25` sets x2), the same again, a Courier that does not keep it, a remote that does not answer (6 asks), and a query. Two clears, a change both ways, a disable that is done already, and a second ask during the call. The range and `ERROR` of `+X2UP`, `AT&V`, and the line to the DTE. Calls with the C++ modem: each side the host, the other passes over its UI frames and the text goes both ways, then `NO REPLY` |
| `dmodem` `TestETCFilter`, `TestETCDetector`, `TestETCStart`, `BenchmarkETCFilter`; `at` `TestETCCommands`; `internal/interop` `TestPeerETC` | The filters of `AT+EF` (a gain of 1 at 1800 Hz, less at 3400 Hz, set 0 a delay); the detector of the 1500 Hz tone (not 1800 Hz, a weak tone or silence; two blocks of 50 ms); what each S116 turns on, and the tone that turns ETC on for the landline answerer. `AT&F5`, `AT&F6`, `+EF`, and `/ETC` in `CONNECT`. Calls with the C++ modem: a Go cellular caller against an `AT&F6` C++ answerer, and a Go landline answerer against an `AT&F5` C++ caller, with the text both ways |
| `link` `TestV80Codes`, `TestV80Transparent`, `TestV80Framed`, `TestV80Underrun`, `TestV80Report`; `at` `TestV80Commands`, `TestCallV80`; `internal/interop` `TestPeerV80`, `TestPeerV80Retrain` | The rate codes and the shielding codes of V.80; two links back to back in the transparent sub-mode (the SYN hunt, the shielding, the underruns, `<EM><ecs>` to the owner) and the framed sub-mode with each FCS (frames, an abort); an underrun in a frame and `<EM><unum>`; `<EM><bnum>` ten times a second. The ranges of `+ES`, `+ESA` and `+ITF`, and `\N` from `+ES`. A call between two Go terminals: transparent, framed, `<EM><ecs>` with a command and `ATO`, and `<EM><eot>` on both sides. Calls with the C++ modem as each end, on V.22bis and V.32bis: transparent and framed with FCS-16 and FCS-32, the octets each way; a retrain that the Go DTE asks for in band reaches the DTE of the C++ modem as `<EM><rtn>`, and both DTEs get the rates after it |
| `g729` `TestPack`, `TestPackSID`, `TestRoundTrip`, `TestDTX`, `TestVectors`, `TestVectorsAnnexB`, `TestGolden`, `TestMacSaturation`, `BenchmarkEncode`, `BenchmarkDecode` | Ports of `link/test/g729a_test.cpp`: the octets of speech and SID frames; a tone and a chirp through the coder (an SNR of 3 dB or more, a concealed frame that is not silence, the same bits after a reset); DTX on noise with bursts of a tone (most frames not sent, some SID frames, comfort noise within 10 dB of the noise). Bit exactness: every Annex A vector and every Annex B vector for Annex A of the Recommendation, word for word (when `DMODEM_G729_VECTORS` is set), and 750 frames against the C++ codec, with and without DTX and with lost frames. `lMac` and `lMsu` against `lAdd(lMult())` and `lSub(lMult())` at the edges of saturation |
| `dmodem` `TestLeased`, `internal/interop` `TestPeerLeased` | Each pump of the leased line at each rate between two Go modems, and between the Go modem and the C++ modem (`AT&L1`) as each end: the text goes both ways |
| `dmodem` `TestLoop3`, `at` `TestLoop3Terminal` | Loop 3 on each pump of the leased line: the self-test without bit errors, the DTE's data round the loop, and `AT&T8`, `+TAL` and `+TALS` |
| `pump` `TestTextCodes`, `BenchmarkTextDetect` | Each character of the 5-bit and DTMF codes through the code and back, and the bits of CI and XCI. The benchmark runs the detectors of the automoding answerer on 1 s of noise (about 0.5 ms) |
| `dmodem` `TestTextModes` | Each text telephone between two Go modems, and the automoding of V.18 against each mode and against itself: the text goes both ways |
| `at` `TestTextCommandsOffline`, `TestV18Call` | The text commands without a call, and an automoding call to a V.21 text telephone with `+MV18R: 5` before `CONNECT` |
| `internal/interop` `TestPeerText` | Each text telephone between the Go modem and the C++ modem in both directions, the automoding of each modem against each mode of the other, and V.18 against V.18 |
| `pump.TestGoToGoV90` | Two Go pumps, one the digital and one the analogue modem: the caller as the analogue modem (S117 0 on both sides), the caller as the digital modem (S117 1 and 2), and with a little noise. Data both ways must arrive without errors |
| `internal/interop` `TestPeerV92Hold` | V.92 calls in which the C++ modem holds the Go modem, or the Go modem holds the C++ modem, for 3 s during a transfer, in both directions, with PCM upstream and without it, with the Go modem as the digital modem and as the analogue modem. The modem on hold sends ANSam, the other calls it back, and the data arrives whole. One case asks for the hold with `Modem.RequestHold` (`+PMHR`) |
| `internal/interop` `TestPeerV92Up` | V.92 PCM upstream from the C++ analogue modem, in both directions: a clean line (56000 bit/s down, 41333 bit/s up with the prefilter), the precoder only, the full phase 2, noise at three levels, and an echo. The upstream must be faster than 33600 bit/s (28000 bit/s with the echo), and the data arrives whole |
| `internal/interop` `TestPeerV92QC` | V.92 calls from the C++ analogue modem with its quick connect: with PCM upstream, with V.90's data mode, and with the Go modem that answers QC1a with V.8. The data arrives whole |
| `internal/interop` `TestPeerV92AUp` | V.92 calls from the Go analogue modem with PCM upstream to the C++ digital modem, in both directions, with the short phase 2 and the full phase 2. The upstream must be faster than 33600 bit/s, and the data arrives whole |
| `internal/interop` `TestPeerV92AUpChange` | V.92 PCM upstream calls from the Go analogue modem in which the Go modem renegotiates or does a fast parameter exchange, 1 s into a transfer, in both directions |
| `internal/interop` `TestPeerV92AQC` | V.92 calls from the Go analogue modem with its quick connect to the C++ digital modem: with PCM upstream, with V.90's data mode, and without the quick connect on the C++ side |
| `internal/interop` `TestPeerV92UpChange` | V.92 PCM upstream calls in which the C++ modem or the Go modem renegotiates, or does a fast parameter exchange, and in which the C++ modem retrains, 1 s into a transfer, in both directions |
| `v34` `TestV92Cpd`, `TestV92Frames`, `TestV92Info1a`, `TestV92Prefilter` | CPd with a precoder, a prefilter and two constellations parses back to what was built, and a bad CRC fails. The frame finder finds Ja, CPt, CPu, SUVu and CPus. INFO1a's PCM upstream fields. The prefilter's design on a known channel |
| `internal/interop` `TestPeerV34Change` | V.34 calls with LAPM in which the C++ modem or the Go modem retrains, or renegotiates to 24000 bit/s, 1 s into a transfer of 30000 bytes each way, in both directions. The other modem must follow (the Go modem's log shows it), and the data must arrive whole |
| `internal/interop` `TestPeerV34Cleardown` | The Go modem or the C++ modem hangs up a V.34 call in data mode, in both directions. The logs of both modems must show the end of a cleardown, and no retrain |
| `internal/interop` `TestHdxCpp` | Half-duplex V.34 between the Go modem and the C++ modem `dmodem-hdxpeer`, in both directions, the caller sending and polling, through G.711 with noise and without noise. Both modems run the same script: a message each way on the control channel, a page of 20000 bits on the primary channel, and a second message each way. All arrive without errors |
| `pump.TestDropHold` | A drop of one side's input 1.5 s into the data of a call between two Go pumps: 20 to 50 ms of silence, and a lasting step down of 26 dB. The other side sends a 2^23 - 1 pseudo random sequence, and a self-synchronizing check counts the bit errors. The errors must stop 100 ms after the first (1 s for the step), with no retrain. V.22bis, V.32, V.32bis, HST (both channels) and V.34, at the answerer and at the caller. Without the hold, nearly all the cases with silence fail. V.FC is not in the test: at 26400 bit/s it has bit errors on a clean line also without a drop (see `pump.TestVFC`) |
| `fax` `TestDropHold` | 20 and 40 ms of silence 3 s into a page at V.27ter 4800, V.29 9600 and V.17 14400: the wrong bits must span no more than the drop and 50 ms |
| `dsp` `TestDropHold`, `TestLevelDropHold` | The rules of the two holds: the hold through a drop and 30 ms after it, 60 ms for a step down, no hold out of data, and no hold at the end of a burst 12 dB up |
| `pump.TestVFC`, `pump.TestVFCChoice` | Two V.FC pumps through G.711: 21600 bit/s on a clean line, and with noise. One side with fewer symbol rates (3200 and 2400 baud), a lower rate limit, and the 8 state code. Both sides must choose the same symbol rate and data rate. Data both ways must arrive without errors. At 24000 bit/s and higher, two C++ modems also have bit errors on a clean line without error correction: the equalized signal is only about 29 dB above the noise |
| `pump.TestHST`, `pump.TestHSTRates` | Two HST pumps through G.711, on a clean line and with noise, and with the caller limited to each forward rate from 4800 to 16800 bit/s. Both sides must use the same rate. Data must arrive without errors in both directions |
| `internal/interop` `TestPeerVFC` | A whole V.FC call between the Go modem and the C++ modem, in both directions, with LAPM and V.42bis: 26400 bit/s on a clean line, with white noise of rms 20, 60 and 120, with the C++ modem limited to 19200 bit/s, and with the C++ modem limited to 3200 baud and to 2400 baud. Both `CONNECT` lines must show V.FC and the same rate, and each side must receive the other's data |
| `internal/interop` `TestPeerHST` | A whole HST call between the Go modem and the C++ modem, in both directions. Without error correction: 16800 bit/s on a clean line and with noise, the C++ modem limited to 7200, 9600 (also with noise), 12000 and 14400 bit/s, and the Go modem limited to 7200 and 4800 bit/s. With V.42, the start-up of a Courier: 9600 bit/s on a clean line and with noise, the C++ modem limited to 7200 bit/s and to 12000 to 16800 bit/s, and the Go modem limited to 4800 bit/s. Both `CONNECT` lines must show HST and the same forward rate, and each side must receive the other's data |
| `link` `TestMNP10Agree`, `TestMNP10LRLimit`, `TestMNP10Shift`, `TestMNP10ShiftFailed`, `TestMNP10Upgrade` | Two links agree MNP 10 (with and without the extension, and the cellular mode), the LR of the initiator stays within 38 octets with V.42bis, a fallback and a fall forward change the pumps and the data goes on, a change that the pumps refuse goes to the next modulation down, and V.42 changes to MNP 10 in the XIDs with `-K1` at both ends (and stays on LAPM with it at one end) |
| `at` `TestMNP10Commands` | The commands of MNP 10, S113 and the dial modifiers give the link configuration |
| `internal/interop` `TestPeerMNP10` | The Go modem and the C++ modem agree MNP 10, in both directions. With `*H2` the call climbs from V.32bis 4800 to 7200 bit/s with a rate renegotiation. With `*H1` it climbs from V.22 to V.22bis with the start-up of a new pump on both sides. With `-K1` at both ends, the call changes from V.42 to MNP 10 in the XIDs. Text then goes both ways |
| `internal/interop` `TestPeerLinkReq` | The Go modem asks for a retrain or a rate renegotiation (`Modem.LinkReq`) on V.32bis, V.32 and V.34, in both directions. The C++ modem follows it, and text then goes both ways |
| `internal/interop` `TestPeerZyX` | The Go modem against the C++ modem in ZyX, in both directions: `+MS=ZYX` at 19200 on a clean line, at 16800 with noise (about 26 dB), and limited to 9600 (a framed rate); the peer markers with S115=1 on both sides (ZyX at 19200), and on one side only (V.32bis at 14400). LAPM must deliver all the data |
| `internal/interop` `TestPeerV32Change` | The C++ modem renegotiates the rate or retrains during a V.32bis transfer, in both directions. LAPM must deliver all the data |
| `internal/interop` `TestFaxGoToCpp`, `TestFaxCppToGo` | The Go fax machine against the C++ fax machine `dmodem-faxpeer`, in both directions, through G.711 with noise. Each call sends three pages (fine, standard, fine) at V.17 in MR and in MH, at V.29, at V.27ter, and with ECM in T.85, MMR (when either machine has no T.85) and MR. A noisy ECM case makes the receiver ask for frames again and the sender go down in rate. The V.34 cases send the pages on half-duplex V.34 (33600 bit/s, and a slower rate with noise), and with V.34 on one side only at V.17. The pages arrive with all their rows, and with ECM bit for bit |
| `internal/interop` `TestColourGoToCpp`, `TestColourCppToGo` | Colour and grey pages between the Go and the C++ fax machines, in both directions: JPEG and T.43, JPEG only, 12-bit JPEG, sYCC JPEG, and no colour. The samples that arrive are the same, bit for bit, as the ones that a Go receiver gets from a Go sender, and both machines tell the same coding for each page |
| `internal/interop` `TestClass1V34GoToCpp` | A DTE on the Go class 1.0 engine sends a page to the C++ fax machine on V.34 half-duplex at 33600 bit/s |
| `internal/interop` `TestMRCGoToCpp`, `TestMRCCppToGo` | T.44 pages between the Go and the C++ fax machines, in both directions: modes 1 to 4 (mode 4 also with lossy JBIG2 masks), MRCbw, YCC image layers, and no T.44. The pages that arrive are the same, bit for bit, as the ones that a Go receiver gets from a Go sender, and both machines tell the same coding and mode |
| `internal/interop` `TestBFTGoToCpp`, `TestBFTCppToGo` | A page, a binary file and a page between the Go and the C++ fax machines, in both directions. With BFT on both sides, the file arrives bit for bit. With BFT on one side only, the sender leaves the file out and both machines count it |
| `internal/interop` `TestFaxGatewayCpp` | The Go T.38 gateway between two C++ fax machines, one on the audio (G.711) and one on T.38 (UDPTL), in both directions: with and without ECM, at V.17 and V.29, and with lost packets that the redundancy makes up. The three pages arrive (bit for bit with ECM) |
| `internal/interop` `TestFaxT38GoToCpp`, `TestFaxT38CppToGo` | The Go fax machine against the C++ fax machine over T.38 (UDPTL), in both directions: versions 0, 2 and 3, with and without ECM, at V.17, V.29 and V.27ter, with redundancy and with FEC when each 4th or 5th packet is lost, and with local TCF. The three pages arrive bit for bit |
| `cmd/dmodem-worker` | A Go caller (V.34, and V.22bis for the fallback) against the Go worker over the media bus |

The C and C++ test tools are in `tools/` and build with CMake from a
D-Modem checkout:

| Tool | What it does |
| --- | --- |
| `golden` | Writes `testdata/golden.txt` from the C++ blocks: the DSP blocks, the QAM blocks of `dsp/qam.cpp`, the fax modulations of `dsp/fax_modems.cpp`, the T.4 coders of `dsp/t4.cpp`, the V.34 data mode of `dsp/v34_data.cpp` and `dsp/vfc_data.cpp`, the resampler of `dsp/dsp.h`, the V.34 echo canceller of `dsp/dp_v34.cpp`, and the half-duplex control channel of `dsp/v34_cc.cpp` |
| `pcm-golden` | Writes `testdata/pcm_golden.txt` from the C++ blocks of the PCM modes: the K56flex encoder, the digital modem's training, the analogue modem's PCM receiver, a call between two V.91 modems, and the x2 blocks |
| `link-golden` | Writes `testdata/v42bis.txt` from the C++ V.42bis code, `testdata/mnp5.txt` (argument `mnp5`) from the C++ MNP 5 code, `testdata/mnp7.txt` (argument `mnp7`) from the C++ MNP 7 code, `testdata/v44.txt` (argument `v44`) from the C++ V.44 code, and `testdata/zstd.txt` (argument `zstd`) from the C++ zstd code. The Interop workflow compares the five files with its output |
| `dmodem-cpppeer` | The C++ modem (libdmodem) on raw samples. Standard input and output carry blocks of 160 samples (16 bit, little-endian). File descriptor 3 is the DTE socket. Standard error gets a `CONNECT` line and a `HANGUP` line. The `-i` option adds AT commands before the call. The `-H` option hangs up that many ms after the modem is online |
| `dmodem-hdxpeer` | The C++ half-duplex V.34 modem (`v34_hdx_*` of `dsp/v34.h`) on raw samples, as `dmodem-cpppeer` has them. `dial` or `answer`, then `send` (the caller sends the page) or `poll`. It runs the script of `TestHdxCpp` and writes `UP`, `CC`, `PRIMARY` and `PAGE` lines to standard error. It and `dmodem-faxpeer` run the pumps without a modem core: `tools/common/core_stubs.cpp` gives the core's functions |
| `dmodem-faxpeer` | The C++ fax machine (`dsp/t30.cpp`) on raw samples, as `dmodem-cpppeer` has them. It sends PBM, PGM and PPM pages (`send` and the files) or receives pages into PBM, PGM and PPM files (`receive` and a prefix). `polled` and the files answers with a document to be polled; `poll` and a prefix calls, polls after the DIS and receives. Standard error gets a `PAGE` line for each page received and a `DONE` line with the result. `-e` sets ECM, `-3` V.34 half-duplex (with `-e`), `-b` the highest rate, `-m` the modems, `-h` MH only, `-j` no T.85, `-c` no colour, `-k` no T.43, `-2` 12-bit JPEG, `-y` sYCC JPEG, `-B` binary files (a `.t434` file is a BINARY-DATA message), `-M` no T.44, `-w` MRCbw, `-Y` T.44 image layers in YCC, `-x` the highest T.44 mode. The `PAGE` line tells the components and the coding of the page (T.44 and its mode too); `FILE` and `FILES` lines tell the binary files. The `DONE` line tells if the pages went on V.34 |

To make the golden vectors again from a D-Modem checkout:

    scripts/golden.sh /path/to/D-Modem

`testdata/golden.src` records the D-Modem commit of the vectors.

To run the interop tests, build the C++ programs and give their paths.
A test that has no path is skipped:

    cmake -S tools -B build/tools -DDMODEM_SOURCE=/path/to/D-Modem
    cmake --build build/tools --target dmodem-dpbx-diag dmodem-cpppeer dmodem-faxpeer dmodem-hdxpeer
    DMODEM_DPBX=$PWD/build/tools/dmodem/dpbx/dmodem-dpbx-diag \
    DMODEM_CPPPEER=$PWD/build/tools/dmodem-cpppeer \
    DMODEM_FAXPEER=$PWD/build/tools/dmodem-faxpeer \
    DMODEM_HDXPEER=$PWD/build/tools/dmodem-hdxpeer go test ./internal/interop

With `-v`, `DMODEM_CPPPEER_LOG=1` adds the log of the C++ pumps to the
test output. `DMODEM_CPPPEER_DEBUG` sets the level of that log (2 when
it is not set; 6 also gives each bit of the control channel).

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
mode, both sides, on a 4-core Intel Xeon at 2.3 GHz (a shared
computer: the times change by about 20% from run to run):

| Modulation | Time for 1 s, both sides | One call, share of one core | Allocations |
| --- | --- | --- | --- |
| V.21 | 0.99 ms | 0.05% | 0 |
| V.22 | 1.83 ms | 0.09% | 0 |
| V.22bis | 1.90 ms | 0.10% | 0 |
| V.32bis, 14400 bit/s | 4.91 ms | 0.25% | 0 |
| V.34, 33600 bit/s | 25.3 ms | 1.3% | 0 |
| V.90, digital and analogue modem, 56000 and 33600 bit/s | 21.1 ms | 1.1% | 3 |
| V.FC, 26400 bit/s | 10.5 ms | 0.53% | 0 |
| HST, 16800 and 300 bit/s | 4.1 ms | 0.21% | 0 |
| V.61, voice plus data at 4800 bit/s | 12.2 ms | 0.61% | 0 |

`go test -run='^$' -bench=. ./g729` codes one second of speech (100
frames): the encoder takes 9.0 ms (0.9% of a core) and the decoder
2.2 ms, with no allocations. The CPU profile of the encoder shows these
hot spots: the saturated 32-bit operations (`lMac`, `lAdd`, 30%), the
adaptive codebook (`predLt3`, 14%) and the synthesis filter (`synFilt`,
14%). `lMac` is one step with a 64-bit sum, not `lAdd(lMult())`. That
took the encoder from 15.5 ms to 9.0 ms.

`go test -run='^$' -bench=. ./fax` runs one fax receiver for one
second: V.27ter 4800 1.0 ms, V.29 9600 1.1 ms, V.17 14400 1.2 ms
(about 0.1% of one core). `BenchmarkCall` runs a whole fax call of one
fine page at 14400 bit/s, both machines: 3.3 ms for each second of the
call. The V.21 receiver, which runs all through the call, and the V.17
Viterbi decoder take half of that time.

`go test -run='^$' -bench=. ./t38` sends and receives one UDPTL
packet of 40 octets: 0.1 µs without error recovery, 0.2 µs with
redundancy, 0.3 µs with FEC and 1.1 µs with FEC of 3 messages. A fax
call sends about 50 packets a second.

`BenchmarkGateway` (`./fax`) runs the T.38 gateway on a page from the
audio at 14400 bit/s. It runs the V.21 receiver, the V.17 receiver and
the T.4 data to T.38. It takes 2.2 ms for each second of audio (about
0.2% of one core).

`go test -run='^$' -bench=. ./vcvm ./rs`: the receiver of the data mode
of V.cvm (N200, 8-DPSK and rings, 4000 bit/s) takes 5.5 µs for each 20
ms symbol. That is 0.28 ms for each second. One decode of RS(32,28)
takes 1.8 µs.

`go test -run='^$' -bench=. ./voice` codes one second of voice at
8000 Hz: IMA ADPCM 0.28 ms, G.726 1.9 ms and the 4-bit ADPCM of ZyXEL
0.31 ms. The tests compare each format with the output of the C++
codec (`voice/testdata/vectors.txt`): the two are the same, bit for
bit.

`BenchmarkEngine` (`./voice`) runs one second of the duplex state of
the voice engine with all of its detectors: 0.75 ms.

`go test -run='^$' -bench=. ./cid` runs the caller ID receiver on one
second of the line: 0.58 ms (0.06% of one core). The FSK demodulators
take 86% of that time.

`dsp.DropHold` takes 34 µs for each second at 8000 Hz
(`BenchmarkDropHold`): the hold does not change the times above.

The V.34 line of the benchmark is 4-wire: the echo cancellers turn
off. With an echo, each canceller adds 5.7 ms for each second
(`BenchmarkEchoV34` in `dsp`).

In V.34, the Viterbi decoder of the 64 state code takes 40% of the
time, the resampler 11% and the equalizer about 15%. The detector of
the remote's retrain tone adds about 4 ms for the two sides.

The V.32bis line of the benchmark is 4-wire: the echo canceller finds
no echo and stays off. With an echo, the canceller adds about 1 ms for
the two sides.

`go test -run='^$' -bench=. ./v34` runs the V.34 transmitter and
receiver for one second of data at 33600 bit/s (3429 baud) with the 64
state code: 7.0 ms (0.7% of one core). The Viterbi decoder takes 80% of
that time.

In V.92, the design of the prefilter tries each rate with a simulation
through the channel and the codec: 6.5 ms for each rate
(`BenchmarkV92PfRate` in `v34`). It runs once in phase 4, not in the
data mode. The slope of the codec, which the slip's fit takes for
each symbol in the data mode, takes 78 ns (`BenchmarkV92Qslope`).

`go test -run='^$' -bench=. ./dsp` measures the QAM blocks on one
second of V.32bis:

| Block | Time for 1 s of one side |
| --- | --- |
| `QamRx` with a decision and `Adapt` on each symbol | 0.97 ms |
| `Viterbi`, 14400 bit/s | 0.78 ms |
| `EchoCanceller`, 128 taps, while it adapts | 1.1 ms |

`go test -run='^$' -bench=. ./link ./link/compress` on the same
computer:

| Benchmark | Result |
| --- | --- |
| LAPM with V.42bis, 1 s of a 2400 bit/s link, both sides | 0.13 ms (0.013% of one core) |
| MNP with MNP 5, 1 s of a 2400 bit/s link, both sides | 0.11 ms (0.011% of one core) |
| X.75, 1 s of a 2400 bit/s link, both sides | 0.03 ms |
| The ZyXEL CFB, DES and triple DES | 86 MB/s and 36 MB/s (a 64 kbit/s channel needs 8 kB/s) |
| V.42bis encoder, English text | 62 MB/s |
| V.42bis decoder, English text | 100 MB/s |
| V.44 encoder, English text | 104 MB/s |
| V.44 decoder, English text | 163 MB/s |
| zstd encoder, English text, a block every 128 characters | 22 MB/s |
| zstd decoder, English text | 198 MB/s |
| MNP 5 encoder and decoder together, English text | 24 MB/s |
| MNP 7 encoder, English text | 34 MB/s |
| MNP 7 decoder, English text | 56 MB/s |

The link layer does no allocations during a call, apart from one: the
backlog of a busy DTE grows once to the largest information field. The
allocations of `BenchmarkLink` are in the test line. The hot spot of MNP
5 is the ranking of the characters (`rankUp`, 33%). It is fast enough:
one 2400 bit/s call uses less than 0.002% of a core for it. The hot spot
of MNP 7 was the look-up of a node from its firmware address (34%): the
nodes now refer to each other by index, and only the escape code
computes the address. That made the encoder 60% and the decoder 70%
faster. The hot spot of the zstd encoder is the FSE tables that it
makes for each block (`fseEnc.build` and `fseBuild`, about 40%). One
array for the states of all the symbols made it 23% faster. A 64 kbit/s
channel uses less than 0.05% of a core for it. Its CPU profile shows
these hot spots: the HDLC receiver (`rxScan`, 32%), the HDLC transmitter
(`txFill`, 14% without V.42bis) and the V.42bis dictionary (`addChar`
and `decodeCompressed`, 24%).

The CPU profile of V.22bis shows these hot spots: the matched filter
(`dsp.DotSplit`, 25%), the rest of `rxSample` (17%), the oscillator
(`sincosCycles`, 9%) and the pulse shaping of the transmitter
(`LerpDotSplit`, 7%).

The CPU profile of V.32bis with the echo canceller on shows these hot
spots: the Viterbi decoder (`Nearest`, 19%, and `DecodeNearest`, 12%),
the echo canceller (17%) and the matched filter (`LerpDotSplit`,
12%). `Nearest` finds the nearest point of each subset by a full
search, as the C++ code does. A search with four lanes was slower in
Go, so the plain loop stays. V.34 and V.90 will need faster kernels.
