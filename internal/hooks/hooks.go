// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package hooks has the switches of the parts of the port that are not
// complete. Only the tests set them.
package hooks

// V34RetrainMs, when above 0, makes a V.34 pump retrain this far into
// the data mode, once. V34RenegTo, when above 0, makes it renegotiate to
// receive at most V34RenegTo * 2400 bit/s, V34RenegMs into the data
// mode. The pump reads them when it is made.
var V34RetrainMs, V34RenegMs, V34RenegTo int

// V92MohReqMs, when above 0, makes a V.92 pump ask for modem-on-hold
// this far into the data mode, once, to hold the remote for
// V92MohReqHold seconds (0: a cleardown if it denies the hold).
var V92MohReqMs, V92MohReqHold int

// V92NoQC makes a V.92 digital modem answer QC1a with V.8 (no quick
// connect).
var V92NoQC bool

// V90ARenegMs, when above 0, makes a V.90 analogue modem start a rate
// renegotiation this far into the data mode, once. V90ANoDil makes its
// Ja ask for no DIL.
var V90ARenegMs int
var V90ANoDil bool

// V92Up has the switches of a V.92 pump's PCM upstream as the digital
// modem. NoPcmUp does not offer PCM upstream, NoShort2 does not ask for
// the short phase 2, NoPrefilter makes the design without the
// prefilter. RenegMs and FpeMs, when above 0, start our rate
// renegotiation and our fast parameter exchange this far into the data
// mode, once, at the rates RenegDrn and FpeDrn (0: the design's).
var V92Up struct {
	NoPcmUp, NoShort2, NoPrefilter   bool
	RenegMs, RenegDrn, FpeMs, FpeDrn int
}

// V92A has the switches of a V.92 analogue modem. NoUp does not ask
// for PCM upstream (V.34 upstream instead). FpeMs, when above 0, starts
// our fast parameter exchange this far into the data mode, once.
var V92A struct {
	// QC sends QC1a when we call (quick connect). The C++ modem does
	// so only on an analogue line, or with DSP_V92A_QC; a Go line is
	// digital.
	QC    bool
	NoUp  bool
	FpeMs int
}

// V91 has the switches of V.91. Off does not offer it, CC asks for the
// control channel, MaxK limits the bits through the modulus encoder (0:
// 41). RetrainMs, when above 0, makes a side retrain this far into the
// data mode, once; Mute makes a side send nothing. Index 0 is the
// answerer, 1 the caller.
var V91 struct {
	Off, CC   bool
	MaxK      int
	RetrainMs [2]int
	Mute      [2]bool
}

// K56 holds the test switches of K56flex (the DSP_K56_* variables of the
// C++ modem): Off leaves it out; NoAnalogue leaves out the analogue
// modem (DSP_K56A=0); MRe sends MRe in place of CRe; UnknownLaw makes the
// analogue modem say mu-law and take the digital modem's law; Max is the most downstream rate
// (1 to 13); Js is the digital modem's Js (0: 0x89b0); Rbs is the octet
// of robbed bits the caller's J would have, when RbsSet; RenegMs starts
// a renegotiation that far into the data mode ([0] the answerer, [1]
// the caller); RenegTo is the most the analogue modem then asks for.
var K56 struct {
	Off, NoAnalogue, MRe, UnknownLaw bool
	Max, Js                          int
	Rbs                              int
	RbsSet                           bool
	RenegMs                          [2]int
	RenegTo                          int
}

// X2 holds the test switches of x2, as the C++ modem's environment: Off
// leaves x2 out; NoClient the client (DSP_X2C=0); NoSym symmetric x2
// (DSP_X2S=0); NoHunt makes the caller send bit 23 without looking for
// the answerer's source (DSP_X2S_HUNT=0); SymMask is our first mask of
// symmetric x2 when SymMaskSet (DSP_X2S_MASK); MarkAt is the server's
// marker frame (DSP_X2_MARK_AT, 0: 16882 + 16000); DownMax the most the
// server takes down (DSP_X2_DOWN_MAX); ClientRenegMs the client's
// renegotiation into the data (DSP_X2C_RENEG, 0: 12700, -1: none);
// ClientDown the rate it then asks for (DSP_X2C_DOWN, 0: what the
// noise allows).
var X2 struct {
	Off, NoClient, NoSym, NoHunt bool
	SymMask                      int
	SymMaskSet                   bool
	MarkAt, DownMax              int
	ClientRenegMs, ClientDown    int
}
