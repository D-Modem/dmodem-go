// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package link

import "crypto/rand"

// The encryption of ZyXEL on X.75 and V.120 (the S102 of the Elite
// 2864I, zcrypt.go). With S102 bit 0, when the link is up each end
// sends an XID command with the group of ZyXEL (0xFF), and answers the
// XID command of the other end with an XID response. The I frames wait
// until the options of the remote come. When both ends offer it, the
// information of each I frame (after the header of V.120) goes in
// 64-bit CFB, and the register goes on from frame to frame. Frames sent
// again keep their cipher text.

// zdesLink is the state of the encryption of one link.
type zdesLink struct {
	s102    int            // S102: 0 for none
	xid     [2]Frame       // our XID command and response
	xidBuf  [2][64]byte    // their octets
	pending [2]bool        // the XID frames that wait to go
	x, y    [zdesPKDS]byte // our secret and public PKDS values
	remote  int            // the options of the remote, -1 for none yet
	remoteY bool           // the PKDS value of the remote came
	ry      [zdesPKDS]byte // the PKDS value of the remote
	wait    bool           // the XID exchange did not end (I frames held)
	on      bool           // the I frames are encrypted
	tx, rx  zcfb           // the cipher of each direction
}

// The XID frame of ZyXEL: the format identifier (ISO 8885), the groups
// of the name and of ZyXEL, and the parameters of ZyXEL: its name, our
// options in a command (F1) or a response (FE), and our PKDS value
// (F2, FD).
const (
	xidFI     = 0x82
	xidGroup  = 0xf0
	xidZyXEL  = 0xff
	piName    = 0xff
	piOptCmd  = 0xf1
	piOptRsp  = 0xfe
	piYCmd    = 0xf2
	piYRsp    = 0xfd
	xidCmd    = 0 // the index of our command in zdesLink.xid
	xidRsp    = 1 // the index of our response
	zdesNoOpt = -1
)

// init prepares a call: no XID sent or received, no cipher.
//
//   - s102: the value of S102.
func (z *zdesLink) init(s102 int) {
	*z = zdesLink{s102: s102, remote: zdesNoOpt}
	for i := range z.xid {
		z.xid[i].buf = z.xidBuf[i][:]
	}
}

// nextXID returns an XID frame that waits to go (our response first),
// nil for none.
func (z *zdesLink) nextXID() *Frame {
	for i := xidRsp; i >= xidCmd; i-- {
		if z.pending[i] {
			z.pending[i] = false
			return &z.xid[i]
		}
	}
	return nil
}

// zdesStart is the link up: with S102, our PKDS value (unless S102 bit
// 2), our XID command, and the I frames held until the options of the
// remote come (T1 for them).
func (b *lapb) zdesStart() {
	z := &b.z
	z.remote, z.remoteY = zdesNoOpt, false
	if z.s102&ZDESOn == 0 {
		return
	}
	if z.s102&ZDESNoPKDS == 0 {
		rand.Read(z.x[:])
		z.y = zdesPublic(z.x[:])
	}
	z.wait = true
	b.zdesXID(true)
	b.timerStart()
}

// zdesXID queues our XID frame, as the firmware has it (0x19DF36 and
// 0x1A7764): group 0xF0 with the name of the protocol ("X75", "V120")
// and parameters 1 to 3, then the group of ZyXEL with its name and,
// with S102, our options (S102 bits 0 to 2) and our PKDS value.
//
//   - cmd: a command (else a response).
func (b *lapb) zdesXID(cmd bool) {
	z := &b.z
	i, addr := xidRsp, b.rspAddr[:b.alen]
	if cmd {
		i, addr = xidCmd, b.cmdAddr[:b.alen]
	}
	buf := append(z.xidBuf[i][:0], addr...)
	buf = append(buf, uXID, xidFI)
	// group appends a group with its length, which body fills.
	group := func(gi byte, body func()) {
		buf = append(buf, gi, 0, 0)
		at := len(buf)
		body()
		n := len(buf) - at
		buf[at-2], buf[at-1] = byte(n>>8), byte(n)
	}
	group(xidGroup, func() {
		name := "X75"
		if b.v120 {
			name = "V120"
		}
		buf = append(buf, 0, byte(len(name)))
		buf = append(buf, name...)
		buf = append(buf, 1, 1, 0, 2, 2, 0x08, 0x00, 3, 1, 0x20)
	})
	group(xidZyXEL, func() {
		buf = append(buf, piName, 5)
		buf = append(buf, "ZyXEL"...)
		if z.s102&ZDESOn == 0 {
			return
		}
		opt := byte(z.s102 & (ZDESOn | ZDESTriple | ZDESNoPKDS))
		pOpt, pY := byte(piOptRsp), byte(piYRsp)
		if cmd {
			pOpt, pY = piOptCmd, piYCmd
		}
		buf = append(buf, pOpt, 1, opt)
		if opt&ZDESNoPKDS == 0 {
			buf = append(buf, pY, zdesPKDS)
			buf = append(buf, z.y[:]...)
		}
	})
	z.xid[i].size = len(buf)
	z.pending[i] = true
}

// zdesRxXID takes an XID frame. A command gets our response. The
// options and the PKDS value of ZyXEL come from either (the parser of
// the firmware, 0x1A7894, takes them from the response). While we wait,
// the agreement comes when the options came, or on a response without
// them.
//
//   - f: the frame.
//   - cmd: f is a command.
func (b *lapb) zdesRxXID(f *Frame, cmd bool) {
	z := &b.z
	if cmd {
		b.zdesXID(false)
	}
	p := f.buf[:f.count]
	at := b.alen + 1
	if at < len(p) && p[at] == xidFI {
		at++
		for at+3 <= len(p) {
			gi := p[at]
			gend := min(at+3+(int(p[at+1])<<8|int(p[at+2])), len(p))
			at += 3
			for at+2 <= gend {
				pi, pl := p[at], int(p[at+1])
				if at+2+pl > gend {
					break
				}
				pv := p[at+2 : at+2+pl]
				if gi == xidZyXEL {
					if (pi == piOptCmd || pi == piOptRsp) && pl == 1 {
						z.remote = int(pv[0])
					}
					if (pi == piYCmd || pi == piYRsp) && pl == zdesPKDS {
						copy(z.ry[:], pv)
						z.remoteY = true
					}
				}
				at += 2 + pl
			}
			at = gend
		}
	}
	if z.wait && (z.remote != zdesNoOpt || !cmd) {
		b.zdesAgree()
	}
}

// zdesAgree ends the XID exchange (the firmware's 0x1A750A): DES if
// both offer it; triple DES if both ask for it; the PKDS key if neither
// has S102 bit 2 and the value of the remote came, else the key of
// ATCK; the key check of the DSP, the IV, and the I frames go. Without
// an agreement the link stays clear, or with S102 bit 3 it goes down.
func (b *lapb) zdesAgree() {
	z := &b.z
	z.wait = false
	b.timerStop()
	if z.remote == zdesNoOpt || z.remote&ZDESOn == 0 {
		if z.s102&ZDESRequired != 0 {
			b.link.logf("%s: no DES from the remote: disconnect.", b.tag)
			b.disconnect()
			return
		}
		b.link.logf("%s: no DES from the remote: clear.", b.tag)
		return
	}
	triple := z.s102&ZDESTriple != 0 && z.remote&ZDESTriple != 0
	pkds := z.s102&ZDESNoPKDS == 0 && z.remote&ZDESNoPKDS == 0 && z.remoteY
	var key [zdesKey]byte
	if pkds {
		key = zdesShared(z.ry[:], z.x[:])
		zdesKeyCheck(&key, true)
	} else {
		key = b.link.asked.ZKey
		zdesKeyCheck(&key, triple)
	}
	iv := zdesIV(&key)
	z.tx.init(&key, triple, iv)
	z.rx.init(&key, triple, iv)
	z.on = true
	alg, src := "DES", "ATCK"
	if triple {
		alg = "triple DES"
	}
	if pkds {
		src = "PKDS"
	}
	b.link.logf("%s: %s with the %s key.", b.tag, alg, src)
}
