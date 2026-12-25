// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package q850 has the Q.850 cause values of the end of a call: their
// text (for AT+CEER), the value of a SIP status code (RFC 3398 8.2.6.1)
// and of a SIP Reason header (RFC 3326). It is a port of q850.cpp of
// the C++ modem.
package q850

import "strings"

// The cause values that this package names.
const (
	None                   = 0
	Unallocated            = 1
	NoRoute                = 3
	NormalClearing         = 16
	UserBusy               = 17
	NoUserResponding       = 18
	NoAnswer               = 19
	CallRejected           = 21
	NumberChanged          = 22
	ExchangeRoutingError   = 25
	DestinationOutOfOrder  = 27
	InvalidNumberFormat    = 28
	NormalUnspecified      = 31
	NoCircuit              = 34
	NetworkOutOfOrder      = 38
	TemporaryFailure       = 41
	BearerNotAvailable     = 58
	ServiceNotAvailable    = 63
	BearerNotImplemented   = 65
	ServiceNotImplemented  = 79
	IncompatibleDest       = 88
	InvalidMessage         = 95
	MandatoryIEMissing     = 96
	MessageTypeNonexistent = 97
	IENonexistent          = 99
	InvalidIEContents      = 100
	MessageNotCompatible   = 101
	TimerExpiry            = 102
	ProtocolError          = 111
	Interworking           = 127
)

// texts are the texts of the cause values (Q.850 Table 1), in short
// words.
var texts = map[int]string{
	None: "No cause", Unallocated: "Unallocated number", NoRoute: "No route to destination",
	NormalClearing: "Normal call clearing", UserBusy: "User busy", NoUserResponding: "No user responding",
	NoAnswer: "No answer from user", CallRejected: "Call rejected", NumberChanged: "Number changed",
	ExchangeRoutingError: "Exchange routing error", DestinationOutOfOrder: "Destination out of order",
	InvalidNumberFormat: "Invalid number format", NormalUnspecified: "Normal, unspecified",
	NoCircuit: "No circuit available", NetworkOutOfOrder: "Network out of order",
	TemporaryFailure: "Temporary failure", BearerNotAvailable: "Bearer not available",
	ServiceNotAvailable: "Service not available", BearerNotImplemented: "Bearer not implemented",
	ServiceNotImplemented: "Service not implemented", IncompatibleDest: "Incompatible destination",
	InvalidMessage: "Invalid message", MandatoryIEMissing: "Mandatory element missing",
	MessageTypeNonexistent: "Message type nonexistent", IENonexistent: "Element nonexistent",
	InvalidIEContents: "Invalid element contents", MessageNotCompatible: "Message not compatible",
	TimerExpiry: "Recovery on timer expiry", ProtocolError: "Protocol error", Interworking: "Interworking",
}

// Text returns the text of a cause value; the text of its class (Q.850
// 2.2.5) for a value that this package does not name.
//
//   - c: the cause value.
func Text(c int) string {
	if t, ok := texts[c]; ok {
		return t
	}
	switch {
	case c < 32:
		return "Normal event"
	case c < 48:
		return "Resource unavailable"
	case c < 64:
		return "Service not available"
	case c < 80:
		return "Service not implemented"
	case c < 96:
		return "Invalid message"
	case c < 112:
		return "Protocol error"
	}
	return "Interworking"
}

// sipCauses are the cause values of SIP's final responses (RFC 3398
// 8.2.6.1).
var sipCauses = map[int]int{
	401: CallRejected, 402: CallRejected, 403: CallRejected, 407: CallRejected, 603: CallRejected,
	404: Unallocated, 485: Unallocated, 604: Unallocated, 405: ServiceNotAvailable,
	406: ServiceNotImplemented, 415: ServiceNotImplemented, 501: ServiceNotImplemented,
	408: TimerExpiry, 504: TimerExpiry, 410: NumberChanged, 480: NoUserResponding,
	482: ExchangeRoutingError, 483: ExchangeRoutingError, 484: InvalidNumberFormat,
	486: UserBusy, 600: UserBusy, 502: DestinationOutOfOrder, 606: BearerNotAvailable,
	400: TemporaryFailure, 481: TemporaryFailure, 500: TemporaryFailure, 503: TemporaryFailure,
}

// FromSIP returns the cause value of a SIP final response's status
// code; 0 for a code that is not a failure.
//
//   - status: the status code.
func FromSIP(status int) int {
	if c, ok := sipCauses[status]; ok {
		return c
	}
	if status >= 400 && status <= 699 {
		return Interworking
	}
	return None
}

// splitOutside splits s at each sep that is not in quotes.
func splitOutside(s string, sep byte) []string {
	var parts []string
	quoted, start := false, 0
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '"':
			quoted = !quoted
		case s[i] == sep && !quoted:
			parts, start = append(parts, s[start:i]), i+1
		}
	}
	return append(parts, s[start:])
}

// FromReason returns the cause value in a Reason header's value: the
// first reason with the protocol "Q.850" and a "cause" parameter; 0
// for none.
//
//   - value: the header's value.
func FromReason(value string) int {
	trim := func(s string) string { return strings.Trim(s, " \t") }
	for _, r := range splitOutside(value, ',') {
		params := strings.Split(r, ";")
		if !strings.EqualFold(trim(params[0]), "Q.850") {
			continue
		}
		for _, p := range params[1:] {
			k, v, ok := strings.Cut(trim(p), "=")
			if !ok || !strings.EqualFold(trim(k), "cause") {
				continue
			}
			v = trim(v)
			n := 0
			if v == "" || len(v) > 3 {
				return None
			}
			for _, c := range v {
				if c < '0' || c > '9' {
					return None
				}
				n = n*10 + int(c-'0')
			}
			if n > 127 {
				return None
			}
			return n
		}
	}
	return None
}
