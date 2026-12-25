// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import "github.com/D-Modem/dmodem-go/link"

// HdlcTx and HdlcRx are the HDLC framing of link: the V.34 pump takes it
// for V.8bis too.
type (
	HdlcTx = link.HdlcTx
	HdlcRx = link.HdlcRx
)
