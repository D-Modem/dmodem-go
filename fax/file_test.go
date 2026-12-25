// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"bytes"
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/fax/tiff"
	"github.com/D-Modem/dmodem-go/g711"
)

// fileCall runs two FileFax machines back to back on G.711 octets until
// both are done, and returns their status.
func fileCall(t *testing.T, a, b *FileFax) (FileStatus, FileStatus) {
	t.Helper()
	ao, bo := make([]byte, 160), make([]byte, 160)
	ai, bi := bytes.Repeat([]byte{0xff}, 160), bytes.Repeat([]byte{0xff}, 160)
	f := 0
	for ; f < 50*600 && !(a.Status().Done && b.Status().Done); f++ {
		a.ProcessG711(ai, ao)
		b.ProcessG711(bi, bo)
		copy(bi, ao)
		copy(ai, bo)
	}
	t.Logf("%d s of the line", f/50)
	return a.Status(), b.Status()
}

// readTIFF returns the pages of a TIFF file.
func readTIFF(t *testing.T, path string) []*t4.Page {
	t.Helper()
	r, err := tiff.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var pages []*t4.Page
	for {
		p, err := r.ReadPage()
		if errors.Is(err, io.EOF) {
			return pages
		}
		if err != nil {
			t.Fatal(err)
		}
		pages = append(pages, p)
	}
}

// TestFileFax sends two TIFF files (with the header line) to a machine
// that receives into a TIFF file: the pages of both files in turn, each
// with the header rows above its own rows, which arrive whole.
func TestFileFax(t *testing.T) {
	src := []string{"tiff/testdata/page-g4.tif", "tiff/testdata/page-mh.tif"}
	dst := filepath.Join(t.TempDir(), "rx.tif")
	when := time.Date(2026, 12, 25, 14, 0, 0, 0, time.UTC)
	for _, ecm := range []bool{true, false} {
		snd, err := NewFileFax(FileConfig{Sending: true, Files: src, Ident: "+1 555 0100", Header: "ACME",
			NoECM: !ecm, Law: g711.ALaw, Now: func() time.Time { return when }})
		if err != nil {
			t.Fatal(err)
		}
		rcv, err := NewFileFax(FileConfig{File: dst, Ident: "+1 555 0199", NoECM: !ecm, Law: g711.ALaw})
		if err != nil {
			t.Fatal(err)
		}
		ss, rs := fileCall(t, snd, rcv)
		if err := rcv.Close(); err != nil {
			t.Fatal(err)
		}
		if !ss.OK || !rs.OK || ss.Error != "NO_ERROR" || rs.Pages != 2 || rs.RemoteIdent != "+1 555 0100" || rs.ECM != ecm {
			t.Fatalf("ECM %v: sender %+v, receiver %+v", ecm, ss, rs)
		}
		want := readTIFF(t, src[0])[0]
		h := t4.HeaderRows(want.Fine)
		for i, p := range readTIFF(t, dst) {
			if p.Rows != want.Rows+h || !bytes.Equal(p.Bits[h*t4.Stride(p.Width):], want.Bits) {
				t.Errorf("ECM %v page %d: %d rows, want %d", ecm, i, p.Rows, want.Rows+h)
			}
		}
	}
}

// TestFileFaxErrors checks the files: a file to send that is missing,
// and a file to receive into that cannot be made (FILE).
func TestFileFaxErrors(t *testing.T) {
	if _, err := NewFileFax(FileConfig{Sending: true, Files: []string{"tiff/testdata/page-g4.tif", "none.tif"}}); err == nil {
		t.Error("a missing file to send")
	}
	snd, err := NewFileFax(FileConfig{Sending: true, Files: []string{"tiff/testdata/page-g4.tif"}})
	if err != nil {
		t.Fatal(err)
	}
	rcv, _ := NewFileFax(FileConfig{File: filepath.Join(t.TempDir(), "no", "dir", "rx.tif")})
	_, rs := fileCall(t, snd, rcv)
	if rs.OK || rs.Error != "FILE" {
		t.Errorf("receiver %+v", rs)
	}
}
