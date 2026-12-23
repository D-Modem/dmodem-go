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
