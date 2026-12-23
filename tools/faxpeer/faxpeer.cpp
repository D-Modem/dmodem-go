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
 *    after the magic number gives a page of 196 lines an inch.  The
 *    sender reads the files in the order given.  The receiver writes
 *    each page to <prefix><n>.pbm, n from 1.
 *
 *    Standard error: one line for each page and one at the end:
 *        PAGE <n> <rows> <bad rows>
 *        DONE <result> <pages> <bps> <ecm> <mr> <mmr> <v34> <remote ident>
 *    and, with -v, each phase of the machine.
 *
 *    Usage: dmodem-faxpeer [-v] [-e] [-3] [-b max_bps] [-m modems] [-h]
 *                          send <page.pbm>... | receive <prefix>
 *        -e  error correction mode
 *        -3  V.34 half-duplex (T.30 Annex F), with -e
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

/*
 * read_pbm - reads a P4 PBM file into a page.
 *   path: the file.
 *   p:    the page, empty.
 * Returns 1, or 0 when the file can't be read.
 */
static int read_pbm(const char *path, T4Page *p)
{
	FILE *f = fopen(path, "rb");
	char line[256];
	int w = 0, h = 0, fine = 0;

	if (!f)
		return 0;
	if (!fgets(line, sizeof line, f) || strncmp(line, "P4", 2)) {
		fclose(f);
		return 0;
	}
	/* comments, then the size */
	while (fgets(line, sizeof line, f)) {
		if (line[0] == '#') {
			fine |= strstr(line, "fine") != NULL;
			continue;
		}
		if (sscanf(line, "%d %d", &w, &h) == 2)
			break;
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
 * write_pbm - writes a page as a P4 PBM file.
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
	fprintf(f, "P4\n%s%d %d\n", p->fine ? "# fine\n" : "", p->width, (int)p->rows);
	fwrite(p->bits.data(), 1, (size_t)T4_STRIDE(p->width) * p->rows, f);
	fclose(f);
}

/* next_page - the sender's next page from the files; 0 after the last */
static s16 next_page(void *, T4Page *page)
{
	while (next_file < files.size()) {
		const char *path = files[next_file++].c_str();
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

	pages_in++;
	snprintf(path, sizeof path, "%s%d.pbm", prefix.c_str(), pages_in);
	write_pbm(path, page);
	fprintf(stderr, "PAGE %d %d %d\n", pages_in, (int)page->rows, (int)page->bad_rows);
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

static void usage(void)
{
	fprintf(stderr, "usage: dmodem-faxpeer [-v] [-e] [-3] [-b max_bps] [-m modems] [-h] "
		"send <page.pbm>... | receive <prefix>\n");
	exit(2);
}

int main(int argc, char **argv)
{
	struct t30_config cfg = {};
	int verbose = 0, opt;

	cfg.max_bps = 14400;
	cfg.srate = 8000;
	while ((opt = getopt(argc, argv, "ve3b:m:h")) != -1) {
		switch (opt) {
		case 'v': verbose = 1; break;
		case 'e': cfg.ecm = 1; break;
		case '3': cfg.v34 = t30_v34(); break;
		case 'b': cfg.max_bps = atoi(optarg); break;
		case 'm': cfg.modems = (u16)atoi(optarg); break;
		case 'h': cfg.mh_only = 1; break;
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
	} else {
		usage();
	}
	cfg.next_page = next_page;
	cfg.page_received = page_received;

	T30 *t = t30_create(&cfg);
	if (!t) {
		fprintf(stderr, "faxpeer: no fax machine\n");
		return 1;
	}
	unsigned char in[BLOCK * 2], out[BLOCK * 2];
	s16 x[BLOCK], y[BLOCK];
	struct t30_status st;
	int reported = 0;
	const char *phase = NULL;

	/* one block out for each block in, until the end of the input */
	while (read_full(0, in, sizeof in)) {
		for (int i = 0; i < BLOCK; i++)
			x[i] = (s16)(in[2 * i] | in[2 * i + 1] << 8);
		t30_process(t, x, y, BLOCK);
		for (int i = 0; i < BLOCK; i++) {
			out[2 * i] = (unsigned char)y[i];
			out[2 * i + 1] = (unsigned char)((u16)y[i] >> 8);
		}
		if (!write_full(1, out, sizeof out))
			break;
		t30_get_status(t, &st);
		if (verbose && st.phase && (!phase || strcmp(phase, st.phase))) {
			phase = st.phase;
			fprintf(stderr, "cpp: %s\n", phase);
		}
		if (st.done && !reported) {
			reported = 1;
			fprintf(stderr, "DONE %d %d %d %d %d %d %d %s\n", (int)st.result,
				(int)st.pages, (int)st.bps, (int)st.ecm, (int)st.mr,
				(int)st.mmr, (int)st.v34, st.remote_ident);
		}
	}
	t30_free(t);
	return 0;
}
