/*
 * SPDX-License-Identifier: AGPL-3.0-only
 * Copyright (C) 2026 D-Modem Authors
 *
 *    faxpeer.cpp - the C++ fax machine of D-Modem (dsp/t30.cpp) on raw
 *                  samples, so that a Go test can send a fax to it or
 *                  receive one from it
 *
 *    The line: blocks of 160 samples (16 bit, little-endian, 8000 Hz).
 *    Each block that comes on standard input gives one block on standard
 *    output.  The machine ends at the end of standard input.
 *
 *    The pages: PBM files (P4, 1 = black).  A comment line "# fine"
 *    after the magic number gives a page of 196 lines an inch.  PPM (P6)
 *    and PGM (P5) files of 8 bit samples give colour and grey pages.
 *    The sender reads the files in the order given.  The receiver writes
 *    each page to <prefix><n>.pbm, n from 1 (.ppm or .pgm for a colour
 *    or grey page).  With -B a file whose name ends in .t434 is a
 *    binary file: the octets of a T.434 BINARY-DATA message, which the
 *    receiver writes to <prefix><n>.t434.
 *
 *    Standard error: one line for each page and one at the end:
 *        PAGE <n> <rows> <bad rows> <comps> <jpeg> <t43> <mrc> <mrc mode>
 *        FILE <n> <octets>
 *        DONE <result> <pages> <bps> <ecm> <mr> <mmr> <v34> <remote ident>
 *    and, with -v, each phase of the machine.
 *
 *    With -t the line is T.38 in place of samples: UDPTL packets in
 *    ticks of 20 ms.  Each tick is a count of packets (2 octets,
 *    little-endian), then each packet as its length (2 octets) and its
 *    octets.  Each tick that comes on standard input gives one tick on
 *    standard output: the packets that came go to the machine first,
 *    then 160 samples of time go by.
 *
 *    Usage: dmodem-faxpeer [-v] [-e] [-j] [-c] [-k] [-2] [-y] [-B] [-3]
 *                          [-M] [-w] [-Y] [-x mrc_max] [-J jbig2]
 *                          [-b max_bps] [-m modems]
 *                          [-h] [-t version] [-r depth] [-f] [-l]
 *                          send <page.pbm>... | receive <prefix>
 *        -t  T.38 of T38FaxVersion version on UDPTL
 *        -r  UDPTL with depth packets of redundancy (with -f: FEC of
 *            depth packets each)
 *        -l  T.38 with local TCF (method 1)
 *        -e  error correction mode
 *        -j  with -e, no pages in T.85 (JBIG): MMR, MR or MH only
 *        -c  with -e, no colour or grey pages (JPEG, T.43, T.44)
 *        -k  with -e, no pages in T.43: JPEG only
 *        -2  JPEG pages of 12 bits a component when the remote takes them
 *        -y  JPEG pages in sYCC when the remote takes it
 *        -B  with -e, binary files (T.434)
 *        -M  with -e, no pages in T.44 (MRC)
 *        -w  black and white pages in T.44 (MRCbw) when the remote
 *            takes them
 *        -Y  T.44 image layers in YCC when the remote takes it
 *        -x  the highest T.44 mode (1 to 4)
 *        -J  the JBIG2 coding of the T.44 mode 4 masks: of 1 lossy
 *            symbols, 2 refinement, 4 halftone (0: lossless symbols)
 *        -3  V.34 half-duplex (T.30 Annex F), with -e; with -t, over
 *            T.38 (T.38 clause 10, version 3 or later)
 *        -b  the highest rate (14400, 9600 or 4800)
 *        -m  the modems: of 1 V.27ter, 2 V.29, 4 V.17 (0: all)
 *        -h  MH only
 */

#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

#include <string>
#include <vector>

#include "t30.h"

using namespace dsp;

enum { BLOCK = 160 };

static std::vector<std::string> files;  /* send: the pages to send */
static size_t next_file;
static std::string prefix;              /* receive: the pages' names */
static int pages_in;
static int t38_version;                 /* T.38: T38FaxVersion */
static UdptlTx udptl_tx;                /* T.38: our packets */
static UdptlRx udptl_rx;
static T30 *machine;
static std::vector<std::vector<unsigned char>> t38_out; /* this tick's */

/*
 * read_pbm - reads a P4 PBM, P5 PGM or P6 PPM file into a page.
 *   path: the file.
 *   p:    the page, empty.
 * Returns 1, or 0 when the file can't be read.
 */
static int read_pbm(const char *path, T4Page *p)
{
	FILE *f = fopen(path, "rb");
	char line[256];
	int w = 0, h = 0, fine = 0, comps = 0, maxval = 0;

	if (!f)
		return 0;
	if (!fgets(line, sizeof line, f) || line[0] != 'P' ||
	    (line[1] != '4' && line[1] != '5' && line[1] != '6')) {
		fclose(f);
		return 0;
	}
	comps = line[1] == '6' ? 3 : line[1] == '5' ? 1 : 0;
	/* comments, then the size (and for PGM and PPM the maximum) */
	while (fgets(line, sizeof line, f)) {
		if (line[0] == '#') {
			fine |= strstr(line, "fine") != NULL;
			continue;
		}
		if (sscanf(line, "%d %d", &w, &h) == 2)
			break;
	}
	while (comps && fgets(line, sizeof line, f))
		if (line[0] != '#' && sscanf(line, "%d", &maxval) == 1)
			break;
	if (comps) {
		/* a colour or grey page: its samples, dithered */
		std::vector<unsigned char> pix((size_t)w * h * comps);
		int ok = w > 0 && maxval == 255 && fread(pix.data(), 1, pix.size(), f) == pix.size();
		fclose(f);
		if (!ok)
			return 0;
		p->init(w, 1);
		p->set_pix(pix.data(), comps, w, h);
		return 1;
	}
	p->init(w, fine);
	std::vector<unsigned char> row(T4_STRIDE(w));
	for (int y = 0; y < h; y++) {
		if (fread(row.data(), 1, row.size(), f) != row.size())
			break;
		p->add_row(row.data());
	}
	fclose(f);
	return w > 0;
}

/*
 * write_pbm - writes a page as a P4 PBM file (P6 PPM or P5 PGM for a
 * colour or grey page).
 *   path: the file.
 *   p:    the page.
 */
static void write_pbm(const char *path, const T4Page *p)
{
	FILE *f = fopen(path, "wb");

	if (!f) {
		perror(path);
		return;
	}
	if (p->comps) {
		fprintf(f, "P%c\n%d %d\n255\n", p->comps == 3 ? '6' : '5', p->width, (int)p->rows);
		fwrite(p->pix.data(), 1, (size_t)p->width * p->rows * p->comps, f);
	} else {
		fprintf(f, "P4\n%s%d %d\n", p->fine ? "# fine\n" : "", p->width, (int)p->rows);
		fwrite(p->bits.data(), 1, (size_t)T4_STRIDE(p->width) * p->rows, f);
	}
	fclose(f);
}

/*
 * read_file - reads a whole file into a page's binary file.
 *   path: the file.
 *   p:    the page, empty.
 * Returns 1, or 0 when the file can't be read.
 */
static int read_file(const char *path, T4Page *p)
{
	FILE *f = fopen(path, "rb");
	unsigned char buf[4096];
	size_t n;

	if (!f)
		return 0;
	while ((n = fread(buf, 1, sizeof buf, f)) > 0)
		p->file.insert(p->file.end(), buf, buf + n);
	fclose(f);
	return !p->file.empty();
}

/* next_page - the sender's next page from the files; 0 after the last */
static s16 next_page(void *, T4Page *page)
{
	while (next_file < files.size()) {
		const std::string &name = files[next_file++];
		const char *path = name.c_str();
		if (name.size() > 5 && name.compare(name.size() - 5, 5, ".t434") == 0) {
			if (read_file(path, page))
				return 1;
			continue;
		}
		if (read_pbm(path, page))
			return 1;
		fprintf(stderr, "faxpeer: %s: not a P4 PBM file\n", path);
	}
	return 0;
}

/* page_received - writes a page that came to its file */
static void page_received(void *, T4Page *page)
{
	char path[4096];
	struct t30_status st;

	pages_in++;
	if (!page->file.empty()) {
		FILE *f;
		snprintf(path, sizeof path, "%s%d.t434", prefix.c_str(), pages_in);
		f = fopen(path, "wb");
		if (f) {
			fwrite(page->file.data(), 1, page->file.size(), f);
			fclose(f);
		} else {
			perror(path);
		}
		fprintf(stderr, "FILE %d %zu\n", pages_in, page->file.size());
		return;
	}
	snprintf(path, sizeof path, "%s%d.%s", prefix.c_str(), pages_in,
		 page->comps == 3 ? "ppm" : page->comps ? "pgm" : "pbm");
	write_pbm(path, page);
	t30_get_status(machine, &st);
	fprintf(stderr, "PAGE %d %d %d %d %d %d %d %d\n", pages_in, (int)page->rows,
		(int)page->bad_rows, (int)page->comps, (int)st.jpeg, (int)st.t43,
		(int)st.mrc, (int)st.mrc_mode);
}

/*
 * read_full - reads n bytes from fd into buf.
 * Returns 0 at the end of the input, 1 when buf is full.
 */
static int read_full(int fd, unsigned char *buf, size_t n)
{
	size_t got = 0;

	while (got < n) {
		ssize_t r = read(fd, buf + got, n - got);
		if (r < 0 && errno == EINTR)
			continue;
		if (r <= 0)
			return 0;
		got += (size_t)r;
	}
	return 1;
}

/* write_full - writes n bytes of buf to fd; 0 when it fails */
static int write_full(int fd, const unsigned char *buf, size_t n)
{
	while (n) {
		ssize_t r = write(fd, buf, n);
		if (r < 0 && errno == EINTR)
			continue;
		if (r <= 0)
			return 0;
		buf += r;
		n -= (size_t)r;
	}
	return 1;
}

/* t38_tx - an IFP packet of the machine, in UDPTL, for this tick */
static void t38_tx(void *, const struct t38_ifp *p)
{
	unsigned char ifp[UDPTL_IFP_MAX], pkt[1500];
	s32 n = t38_ifp_encode(p, t38_version, ifp, sizeof ifp), m;

	if (n <= 0) {
		fprintf(stderr, "faxpeer: an IFP packet that can't be encoded\n");
		return;
	}
	m = udptl_tx.packet(ifp, n, pkt, sizeof pkt);
	if (m > 0)
		t38_out.emplace_back(pkt, pkt + m);
}

/* t38_rx - an IFP packet from UDPTL to the machine (len 0: lost) */
static void t38_rx(void *, const unsigned char *ifp, s16 len, u16)
{
	struct t38_ifp p;

	if (!len) {
		t30_t38_lost(machine);
		return;
	}
	if (t38_ifp_decode(&p, t38_version, ifp, len) == 0)
		t30_t38_rx(machine, &p);
	else
		fprintf(stderr, "faxpeer: not an IFP packet\n");
}

/*
 * t38_tick - one tick of T.38: the packets of standard input to the
 * machine, 160 samples of time, the packets out to standard output.
 * Returns 0 at the end of the input or when the output fails.
 */
static int t38_tick(void)
{
	unsigned char h[2], pkt[1500];

	if (!read_full(0, h, 2))
		return 0;
	for (int k = 0, n = h[0] | h[1] << 8; k < n; k++) {
		if (!read_full(0, h, 2))
			return 0;
		size_t len = (size_t)(h[0] | h[1] << 8);
		if (len > sizeof pkt || !read_full(0, pkt, len))
			return 0;
		if (udptl_rx.packet(pkt, (s32)len, t38_rx, nullptr) < 0)
			fprintf(stderr, "faxpeer: not a UDPTL packet\n");
	}
	t30_t38_time(machine, BLOCK);
	h[0] = (unsigned char)t38_out.size();
	h[1] = (unsigned char)(t38_out.size() >> 8);
	if (!write_full(1, h, 2))
		return 0;
	for (const auto &p : t38_out) {
		h[0] = (unsigned char)p.size();
		h[1] = (unsigned char)(p.size() >> 8);
		if (!write_full(1, h, 2) || !write_full(1, p.data(), p.size()))
			return 0;
	}
	t38_out.clear();
	return 1;
}

static void usage(void)
{
	fprintf(stderr, "usage: dmodem-faxpeer [-v] [-e] [-j] [-c] [-k] [-2] [-y] [-B] [-3] [-M] [-w] [-Y] [-x mrc_max] [-b max_bps] [-m modems] [-h] "
		"[-t version] [-r depth] [-f] [-l] send <page.pbm>... | receive <prefix> | "
		"polled <page.pbm>... | poll <prefix>\n");
	exit(2);
}

int main(int argc, char **argv)
{
	struct t30_config cfg = {};
	int verbose = 0, opt, depth = 0, fec = 0, poll = 0;

	cfg.max_bps = 14400;
	cfg.srate = 8000;
	while ((opt = getopt(argc, argv, "vejck2yB3MwYx:J:b:m:ht:r:fl")) != -1) {
		switch (opt) {
		case 'v': verbose = 1; break;
		case 'e': cfg.ecm = 1; break;
		case 'j': cfg.no_t85 = 1; break;
		case 'c': cfg.no_colour = 1; break;
		case 'k': cfg.no_t43 = 1; break;
		case '2': cfg.jpeg_bits = 12; break;
		case 'y': cfg.jpeg_ycc = 1; break;
		case 'B': cfg.bft = 1; break;
		case 'M': cfg.no_mrc = 1; break;
		case 'w': cfg.mrcbw = 1; break;
		case 'Y': cfg.mrc_ycc = 1; break;
		case 'x': cfg.mrc_max = (s16)atoi(optarg); break;
		case 'J': cfg.mrc_jbig2 = (s16)atoi(optarg); break;
		case '3': cfg.v34 = t30_v34(); break;
		case 'b': cfg.max_bps = atoi(optarg); break;
		case 'm': cfg.modems = (u16)atoi(optarg); break;
		case 'h': cfg.mh_only = 1; break;
		case 't': cfg.t38 = 1; t38_version = atoi(optarg); break;
		case 'r': depth = atoi(optarg); break;
		case 'f': fec = 1; break;
		case 'l': cfg.t38_local_tcf = 1; break;
		default: usage();
		}
	}
	if (optind + 1 >= argc)
		usage();
	if (!strcmp(argv[optind], "send")) {
		cfg.sending = 1;
		cfg.ident = "+1 555 0200";
		files.assign(argv + optind + 1, argv + argc);
	} else if (!strcmp(argv[optind], "receive")) {
		cfg.ident = "+1 555 0299";
		prefix = argv[optind + 1];
	} else if (!strcmp(argv[optind], "polled")) {
		/* answering, with a document to be polled */
		cfg.polled = 1;
		cfg.ident = "+1 555 0210";
		files.assign(argv + optind + 1, argv + argc);
	} else if (!strcmp(argv[optind], "poll")) {
		/* calling, paced as a host: the DTC after the DIS, then we
		   receive */
		cfg.sending = 1;
		cfg.host = 1;
		cfg.ident = "+1 555 0290";
		prefix = argv[optind + 1];
		poll = 1;
		cfg.v34_poll = 1;       /* (with -3: V.8 says we poll) */
	} else {
		usage();
	}
	cfg.next_page = next_page;
	cfg.page_received = page_received;
	if (cfg.t38) {
		cfg.t38_tx = t38_tx;
		/* (-3: V.34 half-duplex over T.38 in place of the audio) */
		cfg.t38_v34 = cfg.v34 && t38_version >= 3;
		udptl_tx.init(!depth ? T38_EC_NONE : fec ? T38_EC_FEC :
			      T38_EC_REDUNDANCY, depth);
		udptl_rx.init();
	}

	T30 *t = t30_create(&cfg);
	machine = t;
	if (!t) {
		fprintf(stderr, "faxpeer: no fax machine\n");
		return 1;
	}
	unsigned char in[BLOCK * 2], out[BLOCK * 2];
	s16 x[BLOCK], y[BLOCK];
	struct t30_status st;
	int reported = 0;
	const char *phase = NULL;

	/* one block (or tick) out for each one in, until the end of the
	   input */
	for (;;) {
		if (cfg.t38) {
			if (!t38_tick())
				break;
		} else {
			if (!read_full(0, in, sizeof in))
				break;
			for (int i = 0; i < BLOCK; i++)
				x[i] = (s16)(in[2 * i] | in[2 * i + 1] << 8);
			t30_process(t, x, y, BLOCK);
			for (int i = 0; i < BLOCK; i++) {
				out[2 * i] = (unsigned char)y[i];
				out[2 * i + 1] = (unsigned char)((u16)y[i] >> 8);
			}
			if (!write_full(1, out, sizeof out))
				break;
		}
		t30_get_status(t, &st);
		if (poll && st.waiting == T30_WAIT_DCS && t30_poll(t) < 0) {
			fprintf(stderr, "faxpeer: the remote has no document to be polled\n");
			t30_hangup(t);
			poll = 0;
		}
		if (verbose && st.phase && (!phase || strcmp(phase, st.phase))) {
			phase = st.phase;
			fprintf(stderr, "cpp: %s\n", phase);
		}
		if (st.done && !reported) {
			reported = 1;
			if (st.files || st.files_left_out)
				fprintf(stderr, "FILES %d %d\n", (int)st.files, (int)st.files_left_out);
			fprintf(stderr, "DONE %d %d %d %d %d %d %d %s\n", (int)st.result,
				(int)st.pages, (int)st.bps, (int)st.ecm, (int)st.mr,
				(int)st.mmr, (int)st.v34, st.remote_ident);
		}
	}
	t30_free(t);
	return 0;
}
