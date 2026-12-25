// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

// The Hayes private parameter sets of the V.42 XID (the V-series
// Smartmodem 9600, firmware 1.4, bank 3), and the selection of the
// compression that follows.
//
// The Hayes XID ends with the user data subfield (GI FFh, no group
// length). It holds two sets. Each set is a parameter FFh with the
// 3-letter name, then (PI, PL, PV) parameters:
//
//	FF 03 41 46 54     "AFT"
//	   01 01 aa        P1: the AFT capabilities (Hayes: S44 AND S45)
//	   02 01 bb        P2: the AFT escape options (Hayes: S33)
//	FF 03 48 4D 50     "HMP"
//	   01 01 ss        P1: the protocol selection (Hayes: S46)
//	   02 01 cc        P2: 01h with compression, else 00h
//
// The results: AFT P1 is the AND of the two values, AFT P2 the OR, HMP
// P1 the AND (bit 1: compression). With compression agreed, the modems
// use V.42bis if the XID agreed it, else Hayes ADC in the two directions
// (compress.HayesAdc). Without it, no compression. The comments give the
// firmware's addresses (bank 3).

// The S46 values of a Hayes modem: LAP-M with or without compression.
// Bit 1 is the compression.
const (
	HayesS46LAPM     = 136
	HayesS46LAPMComp = 138
	hayesHMPComp     = 0x02
)

// The AFT capability (AFT P1 bit 1) and the AFT option bits (AFT P2, the
// OR of the two sides): escape the control characters, the 7-bit mode.
const (
	AftCap     = 0x02
	AftOptCtrl = 0x02
	AftOpt7Bit = 0x04
)

// HayesComp is the compression of a connection with a Hayes modem.
type HayesComp int

// The compressions of HayesSelect.
const (
	HayesNone HayesComp = iota
	HayesV42bis
	HayesAdc
)

// HayesSets are the values of the two private sets, and which sets an
// XID had.
type HayesSets struct {
	AFT, HMP     bool
	AftP1, AftP2 byte
	HmpP1, HmpP2 byte
}

// HayesAgreed is what the two modems agreed.
type HayesAgreed struct {
	Hayes   bool // both sent the HMP set
	AftCaps byte // AFT P1: the AND
	AftOpts byte // AFT P2: the OR
	HMP     byte // HMP P1: the AND
	AFT     bool // AFT can be used: the AND of AFT P1 is not 0
	Comp    bool // bit 1 of the HMP AND
}

// The parameters of the sets: the one that names a set, the length of a
// name, P1 and P2. V.44's set identifier (piV44Set) also ends a set.
const (
	piHayesSet = 0xff
	hayesNameN = 3
	piHayesP1  = 0x01
	piHayesP2  = 0x02
)

// HayesLocal returns our sets (7699h): HMP P1 is s46 and HMP P2 its
// compression bit.
//
// Parameters:
//   - s46: the protocol selection, as the Hayes S46.
//   - aftCaps, aftOpts: the AFT capabilities and escape options.
func HayesLocal(s46, aftCaps, aftOpts byte) HayesSets {
	s := HayesSets{AFT: true, HMP: true, AftP1: aftCaps, AftP2: aftOpts, HmpP1: s46}
	if s46&hayesHMPComp != 0 {
		s.HmpP2 = 1
	}
	return s
}

// hayesOffer returns the sets that the config c offers: HMP without its
// compression bit when c does not compress both ways.
//
// Parameters:
//   - c: what the link is asked for.
func hayesOffer(c *Config) HayesSets {
	s46 := c.Hayes
	if c.Comp != 3 {
		s46 &^= hayesHMPComp
	}
	return HayesLocal(s46, c.AftCaps, c.AftOpts)
}

// putHayesSet appends one set: FFh, the length of the name, the name,
// and P1 and P2 of one octet each.
//
// Parameters:
//   - p: the XID so far.
//   - name: the 3-letter name.
//   - p1, p2: the values.
//
// Returns the XID with the set.
func putHayesSet(p []byte, name string, p1, p2 byte) []byte {
	p = append(p, piHayesSet, hayesNameN)
	p = append(p, name...)
	return append(p, piHayesP1, 1, p1, piHayesP2, 1, p2)
}

// putHayesSets appends the AFT set and then the HMP set (the order of
// the template), in the user data subfield after its GI.
//
// Parameters:
//   - p: the XID so far.
//   - s: the values.
//
// Returns the XID with the sets.
func putHayesSets(p []byte, s HayesSets) []byte {
	p = putHayesSet(p, "AFT", s.AftP1, s.AftP2)
	return putHayesSet(p, "HMP", s.HmpP1, s.HmpP2)
}

// hayesSetParser finds the Hayes sets of a received XID. Each (PI, PV)
// of the user data subfield goes to param in order. A parameter FFh with
// a name starts a set (a name that is not known is ignored). V.44's set
// identifier ends it.
type hayesSetParser struct {
	set  byte // 'A' AFT, 'H' HMP, 0 none
	sets HayesSets
}

// param takes one parameter of the user data subfield (7940h; the sets
// by name, 79BEh). P1 and P2 go to the open set. A longer value gives
// its last octet.
//
// Parameters:
//   - pi: the parameter identifier.
//   - pv: the value.
func (h *hayesSetParser) param(pi byte, pv []byte) {
	switch {
	case pi == piHayesSet:
		h.set = 0
		switch string(pv) {
		case "AFT":
			h.set, h.sets.AFT = 'A', true
		case "HMP":
			h.set, h.sets.HMP = 'H', true
		}
		return
	case pi == piV44Set:
		h.set = 0
		return
	case h.set == 0 || len(pv) < 1 || (pi != piHayesP1 && pi != piHayesP2):
		return
	}
	v := pv[len(pv)-1]
	switch {
	case h.set == 'A' && pi == piHayesP1:
		h.sets.AftP1 = v
	case h.set == 'A':
		h.sets.AftP2 = v
	case pi == piHayesP1:
		h.sets.HmpP1 = v
	default:
		h.sets.HmpP2 = v
	}
}

// HayesAgree returns the results of the exchange (7B2Ah): AFT P1 the
// AND, AFT P2 the OR, HMP P1 the AND with its bit 1 the compression.
// Nothing is agreed if either has no HMP set.
//
// Parameters:
//   - local, remote: our sets and the sets of the remote.
func HayesAgree(local, remote HayesSets) HayesAgreed {
	var a HayesAgreed
	if !local.HMP || !remote.HMP {
		return a
	}
	a.Hayes = true
	if local.AFT && remote.AFT {
		a.AftCaps = local.AftP1 & remote.AftP1
		a.AftOpts = local.AftP2 | remote.AftP2
		a.AFT = a.AftCaps != 0
	}
	a.HMP = local.HmpP1 & remote.HmpP1
	a.Comp = a.HMP&hayesHMPComp != 0
	return a
}

// HayesSelect returns the compression (6759h): none without the
// compression flag, V.42bis if the XID agreed it, else ADC.
//
// Parameters:
//   - a: what the two modems agreed.
//   - v42bis: the XID agreed V.42bis.
func HayesSelect(a HayesAgreed, v42bis bool) HayesComp {
	switch {
	case !a.Comp:
		return HayesNone
	case v42bis:
		return HayesV42bis
	}
	return HayesAdc
}

// HayesCompResult returns the Hayes result code of the compression
// (bank 8 760Ah): 68 ADC, 67 V.42BIS, 69 NONE.
//
// Parameters:
//   - c: the compression.
func HayesCompResult(c HayesComp) int {
	switch c {
	case HayesAdc:
		return 68
	case HayesV42bis:
		return 67
	}
	return 69
}
