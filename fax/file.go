// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

package fax

import (
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/D-Modem/dmodem-go/fax/t4"
	"github.com/D-Modem/dmodem-go/fax/tiff"
	"github.com/D-Modem/dmodem-go/g711"
)

// FileConfig is the configuration of a fax machine that sends TIFF files
// or receives into one, as the dmodem_fax API of the C++ modem has it.
type FileConfig struct {
	// Sending sends Files; else the machine receives into File.
	Sending bool
	// File is the TIFF file to write the received pages to. It is made
	// when the first page comes.
	File string
	// Files are the TIFF files to send, the pages of each in turn.
	Files []string
	// Ident is our number (TSI or CSI), 20 characters.
	Ident string
	// Header, when sending, is the text of the header line (the name of
	// the sender) on each black and white page, with the date, Ident
	// and the page number. Empty: no header line.
	Header string
	// MaxBps is the fastest rate (0: 14400); MinBps is the slowest rate
	// for a page (0: none).
	MaxBps, MinBps int
	// NoECM sends and receives without error correction mode.
	NoECM bool
	// Modems are the modems that may carry the pages: of ModemV27,
	// ModemV29 and ModemV17 (0: all three).
	Modems int
	// Law is the law of ProcessG711.
	Law g711.Law
	// Now gives the time of the header line (nil: time.Now).
	Now func() time.Time
	// Log takes the log of the machine (nil: none).
	Log func(format string, args ...any)
}

// FileStatus is how the call of a FileFax goes, or went.
type FileStatus struct {
	Status
	// OK tells that the document went through, and that the received
	// pages are in the file.
	OK bool
	// Error is how the call ended as a code: NO_ERROR, RUNNING, NO_FAX,
	// INCOMPATIBLE, TRAINING, NO_RESPONSE, PAGE, HANGUP, DOCUMENT, FILE
	// or HOST.
	Error string
}

// FileFax is a fax machine on a line that sends TIFF files or receives
// into a TIFF file.
type FileFax struct {
	cfg      FileConfig
	m        *Machine
	in       *tiff.Reader
	next     int // the index of the next file to send
	out      *tiff.Writer
	fileErr  bool
	header   string // the header line without its page number
	pageNo   int
	lin, lou []int16
}

// errorCodes are the codes of FileStatus.Error, by Result.
var errorCodes = [...]string{
	Running: "RUNNING", OK: "NO_ERROR", ErrNoFax: "NO_FAX", ErrIncompatible: "INCOMPATIBLE",
	ErrTraining: "TRAINING", ErrNoResponse: "NO_RESPONSE", ErrPage: "PAGE", ErrHangup: "HANGUP",
	ErrDocument: "DOCUMENT", ErrHost: "HOST",
}

// NewFileFax makes a fax machine for one call. When sending, all the
// files must be readable, and the first one is opened now.
//
// Parameters:
//   - cfg: the configuration.
//
// Returns the machine, or an error when a file to send cannot be read.
func NewFileFax(cfg FileConfig) (*FileFax, error) {
	f := &FileFax{cfg: cfg}
	if cfg.Sending {
		if len(cfg.Files) == 0 {
			return nil, errors.New("fax: no file to send")
		}
		for _, name := range cfg.Files {
			if _, err := os.Stat(name); err != nil {
				return nil, err
			}
		}
		if err := f.openNext(); err != nil {
			return nil, err
		}
		if cfg.Header != "" {
			now := time.Now
			if cfg.Now != nil {
				now = cfg.Now
			}
			f.header = fmt.Sprintf("%s  %s  %s", now().Format("02-Jan-2006 15:04"), cfg.Header, cfg.Ident)
		}
	} else if cfg.File == "" {
		return nil, errors.New("fax: no file to receive into")
	}
	f.m = New(Config{
		Sending: cfg.Sending, Ident: cfg.Ident, MaxBps: cfg.MaxBps, MinBps: max(cfg.MinBps, 0),
		Modems: cfg.Modems & (ModemV27 | ModemV29 | ModemV17), ECM: !cfg.NoECM,
		// B4 and A3 (T.4 2.2), sent and received
		Wide: 1, NextPage: f.nextPage, PageReceived: f.pageReceived, Log: cfg.Log,
	})
	return f, nil
}

// openNext opens the next file to send.
//
// Returns an error when there are no more files, or the file cannot be
// read.
func (f *FileFax) openNext() error {
	if f.next >= len(f.cfg.Files) {
		return io.EOF
	}
	r, err := tiff.Open(f.cfg.Files[f.next])
	f.next++
	if err != nil {
		return err
	}
	r.Wide = true // B4 and A3 pages at their width
	f.in = r
	return nil
}

// nextPage gives the machine the next page to send, with its header
// line: the pages of the next file after the last page of one. It
// returns nil when there are no more (or on an error).
func (f *FileFax) nextPage() *t4.Page {
	for f.in != nil {
		p, err := f.in.ReadPage()
		if err == nil {
			if f.header != "" {
				f.pageNo++
				p.AddHeader(fmt.Sprintf("%s  P.%d", f.header, f.pageNo))
			}
			return p
		}
		// (openNext leaves f.in nil when there are no more files)
		f.in = nil
		f.openNext()
	}
	return nil
}

// pageReceived writes a received page into the file, which it makes at
// the first page. A failure is kept (the call goes on).
//
// Parameters:
//   - p: the page.
func (f *FileFax) pageReceived(p *t4.Page) {
	if f.fileErr {
		return
	}
	if f.out == nil {
		w, err := tiff.Create(f.cfg.File)
		if err != nil {
			f.fileErr = true
			return
		}
		f.out = w
	}
	if f.out.WritePage(p) != nil {
		f.fileErr = true
	}
}

// Process runs the machine on samples of the line at 8000 Hz.
//
// Parameters:
//   - in: the samples from the line.
//   - out: the samples to the line, as many as in.
func (f *FileFax) Process(in, out []int16) { f.m.Process(in, out) }

// ProcessG711 runs the machine on G.711 octets of the law of the config.
//
// Parameters:
//   - in: the octets from the line.
//   - out: the octets to the line, as many as in.
func (f *FileFax) ProcessG711(in, out []byte) {
	if cap(f.lin) < len(in) {
		f.lin, f.lou = make([]int16, len(in)), make([]int16, len(in))
	}
	li, lo := f.lin[:len(in)], f.lou[:len(in)]
	g711.Decode(f.cfg.Law, li, in)
	f.m.Process(li, lo)
	g711.Encode(f.cfg.Law, out, lo)
}

// Status returns how the call goes, or went. Once the document is
// complete its result is OK. A file error makes it a failure (FILE).
func (f *FileFax) Status() FileStatus {
	s := FileStatus{Status: f.m.Status()}
	if s.Complete {
		s.Result = OK
	}
	s.OK = s.Result == OK && !f.fileErr
	s.Error = errorCodes[s.Result]
	if f.fileErr {
		s.Error = "FILE"
	}
	return s
}

// Hangup tells the machine that the remote has gone.
func (f *FileFax) Hangup() { f.m.Hangup() }

// Close closes the received file.
//
// Returns an error of the file.
func (f *FileFax) Close() error {
	if f.out == nil {
		return nil
	}
	err := f.out.Close()
	f.out = nil
	return err
}
