/*
 * SPDX-License-Identifier: AGPL-3.0-only
 * Copyright (C) 2026 D-Modem Authors
 *
 *    jbig2peer.cpp - the JBIG2 encoder of the C++ modem, for the
 *                    interop tests of fax/jbig2
 *
 *    dmodem-jbig2peer [options] < page > data
 *
 *    The page on stdin: a P4 PBM file. With -c, after it: the colour of
 *    each pel (0xRRGGBB), 4 octets big endian a pel. stdout gets the
 *    JBIG2 data, and stderr one line "INST <n>" with the count of
 *    symbol instances.
 *
 *    -m Huffman and MMR   -g generic regions only   -e embedded (no file)
 *    -s N stripe rows     -l lossy                  -r N refine (1 or 2)
 *    -h find halftones    -a X,Y,W,H a halftone area
 *    -k N cell            -x extended template      -c coloured
 *    -t recode stdin (JBIG2 data) in the place of encoding
 *    -d decode stdin (JBIG2 data): stdout gets the pels of each page
 *       (one octet a pel)
 */

#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <string>
#include <vector>
#include <unistd.h>

#include "jbig2.h"

using namespace dsp;

/* all the octets of stdin */
static std::vector<unsigned char> read_all()
{
	std::vector<unsigned char> b;
	unsigned char buf[65536];
	size_t n;
	while ((n = fread(buf, 1, sizeof(buf), stdin)) > 0)
		b.insert(b.end(), buf, buf + n);
	return b;
}

/* write b to stdout */
static void write_all(const std::vector<unsigned char> &b)
{
	fwrite(b.data(), 1, b.size(), stdout);
}

int main(int argc, char **argv)
{
	Jbig2EncOptions o;
	std::vector<u32> colour;
	int c, coloured = 0, recode = 0, decode = 0;
	while ((c = getopt(argc, argv, "mges:lr:ha:k:xctd")) != -1) {
		switch (c) {
		case 'm': o.huffman = 1; break;
		case 'g': o.text = 0; break;
		case 'e': o.file = 0; break;
		case 's': o.stripe = atoi(optarg); break;
		case 'l': o.lossy = 1; break;
		case 'r': o.refine = (s16)atoi(optarg); break;
		case 'h': o.halftone = 1; break;
		case 'a': {
			Jbig2Area a;
			if (sscanf(optarg, "%d,%d,%d,%d", &a.x, &a.y, &a.w, &a.h) != 4)
				return 2;
			o.halftone_areas.push_back(a);
			break;
		}
		case 'k': o.cell = atoi(optarg); break;
		case 'x': o.ext_template = 1; break;
		case 'c': coloured = 1; break;
		case 't': recode = 1; break;
		case 'd': decode = 1; break;
		default: return 2;
		}
	}
	std::vector<unsigned char> in = read_all(), out;
	if (decode) {
		Jbig2Decoder d;
		if (d.decode(in.data(), in.size()) < 0)
			return 1;
		for (auto &pg : d.pages)
			write_all(pg.bitmap.px);
		return 0;
	}
	if (recode) {
		u32 n = 0;
		if (jbig2_recode(in.data(), in.size(), &out, &n) < 0)
			return 1;
		write_all(out);
		return 0;
	}
	/* the PBM header: P4, then the width and the height */
	int w, h, used = 0;
	if (sscanf((const char *)in.data(), "P4 %d %d%n", &w, &h, &used) != 2)
		return 2;
	size_t p = (size_t)used + 1, stride = ((size_t)w + 7) / 8;
	if (p + stride * h > in.size())
		return 2;
	Jbig2Bitmap bm;
	bm.init(w, h, 0);
	for (int y = 0; y < h; y++)
		for (int x = 0; x < w; x++)
			bm.px[(size_t)y * w + x] = (in[p + y * stride + x / 8] >> (7 - x % 8)) & 1;
	p += stride * h;
	if (coloured) {
		if (p + 4 * bm.px.size() > in.size())
			return 2;
		for (size_t i = 0; i < bm.px.size(); i++, p += 4)
			colour.push_back((u32)in[p] << 24 | in[p + 1] << 16 |
					 in[p + 2] << 8 | in[p + 3]);
		o.colour = &colour;
	}
	std::vector<Jbig2Instance> inst;
	if (jbig2_encode(bm, o, &out, &inst) < 0)
		return 1;
	fprintf(stderr, "INST %zu\n", inst.size());
	write_all(out);
	return 0;
}
