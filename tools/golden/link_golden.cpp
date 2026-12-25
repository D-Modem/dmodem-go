// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors
//
// link_golden.cpp - writes the golden vectors of the Go link layer from
// the C++ modem's own encoders: V.42bis (no argument, or "v42bis"), MNP
// 5 ("mnp5"), MNP 7 ("mnp7"), V.44 ("v44") or zstd ("zstd"). Each case has three
// lines:
//
//     case <name> <N2> <N7> <flush> [<N8>]
//     in <hex>
//     out <hex>
//
// The encoder takes the input one character at a time and flushes
// after each <flush> characters, as LAPM and MNP do at the end of each
// frame. N2 and N7 are 0 for MNP 5 and MNP 7. V.44 has N8 (its history) too.
// For zstd, N2 is the log of the window, N7 the block size and N8 1
// with the dictionary of V.cvm (zstd_dict.h).
// scripts/golden.sh builds and runs it.

#include <cstdio>
#include <cstring>
#include <string>
#include <vector>

#include "mnp5.h"
#include "mnp7.h"
#include "v42bis.h"
#include "v44.h"
#include "zstd_codec.h"
#include "zstd_dict.h"

using dlink::Mnp5;
using dlink::Mnp7;
using dlink::V42bis;
using dlink::V44;
using dlink::Zstd;

// hex prints the name and the octets of v in hexadecimal on one line.
static void hex(const char *name, const std::vector<unsigned char> &v)
{
	printf("%s ", name);
	for (unsigned char c : v)
		printf("%02x", c);
	printf("\n");
}

// encode_case encodes in with enc and a flush after each flush
// characters, and prints the case.
template <class E>
static void encode_case(E &enc, const char *name, int n2, int n7,
			int flush, const std::vector<unsigned char> &in,
			int n8 = 0)
{
	std::vector<unsigned char> out;
	unsigned char buf[1024];
	for (size_t i = 0; i < in.size(); i++) {
		enc.encode(in[i]);
		if ((i + 1) % flush == 0 || i + 1 == in.size())
			enc.flush_encoder();
		for (s16 n; (n = enc.out(buf, sizeof(buf))) > 0;)
			out.insert(out.end(), buf, buf + n);
	}
	if (n8)
		printf("case %s %d %d %d %d\n", name, n2, n7, flush, n8);
	else
		printf("case %s %d %d %d\n", name, n2, n7, flush);
	hex("in", in);
	hex("out", out);
}

// one_case encodes in with V.42bis (N2 n2, N7 n7), or with MNP 5 when
// mnp5 is set, and a flush after each flush characters.
static bool mnp5, mnp7, v44, zstd;
static void one_case(const char *name, int n2, int n7, int flush,
		     const std::vector<unsigned char> &in, int n8 = 0)
{
	if (zstd) {
		Zstd enc;
		const std::vector<unsigned char> &d = dlink::zstd_dict();
		if (enc.init(static_cast<s16>(n2), n8 ? d.data() : nullptr,
			     n8 ? static_cast<s32>(d.size()) : 0, n7)) {
			fprintf(stderr, "init %d %d failed\n", n2, n7);
			return;
		}
		encode_case(enc, name, n2, n7, flush, in, n8);
		return;
	}
	if (v44) {
		V44 enc;
		if (!n8)
			n8 = n2 * 3;
		if (enc.init(n2, n7, n8)) {
			fprintf(stderr, "init %d %d %d failed\n", n2, n7, n8);
			return;
		}
		encode_case(enc, name, n2, n7, flush, in, n8);
		return;
	}
	if (mnp7) {
		Mnp7 enc;
		enc.init();
		encode_case(enc, name, 0, 0, flush, in);
		return;
	}
	if (mnp5) {
		Mnp5 enc;
		enc.init();
		encode_case(enc, name, 0, 0, flush, in);
		return;
	}
	V42bis enc;
	if (enc.init(n2, n7)) {
		fprintf(stderr, "init %d %d failed\n", n2, n7);
		return;
	}
	encode_case(enc, name, n2, n7, flush, in);
}

int main(int argc, char **argv)
{
	mnp5 = argc > 1 && !strcmp(argv[1], "mnp5");
	mnp7 = argc > 1 && !strcmp(argv[1], "mnp7");
	v44 = argc > 1 && !strcmp(argv[1], "v44");
	zstd = argc > 1 && !strcmp(argv[1], "zstd");
	// text: English, compressible
	std::string t;
	const char *s = "The quick brown fox jumps over the lazy dog. "
		"D-Modem connects to dial-up modems through a telephone call. ";
	for (int i = 0; i < 60; i++) {
		t += s;
		t += std::to_string(i * 37);
		t += "\r\n";
	}
	std::vector<unsigned char> text(t.begin(), t.end());

	// random: a linear congruential generator, not compressible
	std::vector<unsigned char> rnd;
	unsigned lfsr = 1;
	for (int i = 0; i < 3000; i++) {
		lfsr = lfsr * 1103515245u + 12345u;
		rnd.push_back(static_cast<unsigned char>(lfsr >> 16));
	}

	// all: each octet value in turn, many times (escape characters)
	std::vector<unsigned char> all;
	for (int i = 0; i < 8 * 256; i++)
		all.push_back(static_cast<unsigned char>(i * 7));

	// runs: long runs of one character, then text again (mode changes)
	std::vector<unsigned char> runs;
	for (int r = 0; r < 20; r++) {
		runs.insert(runs.end(), 200, static_cast<unsigned char>('A' + r));
		runs.insert(runs.end(), rnd.begin() + r * 50,
			    rnd.begin() + r * 50 + 150);
	}

	if (zstd) {
		// zstd: the window of V.cvm, a small window that slides, a
		// large block (four Huffman streams), the dictionary of
		// V.cvm, and raw and RLE blocks (random, all, runs)
		std::string h;
		for (int i = 0; i < 20; i++)
			h += "GET /index" + std::to_string(i) +
			     ".html HTTP/1.1\r\nHost: www.example.com\r\n"
			     "Accept: text/html\r\nConnection: keep-alive\r\n\r\n";
		std::vector<unsigned char> http(h.begin(), h.end());
		one_case("text", 15, 1024, 128, text);
		one_case("text-w10", 10, 512, 200, text);
		one_case("text-block", 15, 8192, 8192, text);
		one_case("random", 15, 1024, 100, rnd);
		one_case("all", 12, 1024, 64, all);
		one_case("runs", 15, 1024, 128, runs);
		one_case("http", 15, 1024, 128, http);
		one_case("http-dict", 15, 1024, 128, http, 1);
		one_case("text-dict", 15, 1024, 300, text, 1);
		return 0;
	}
	if (mnp7) {
		// MNP 7: text, random data (the pool fills: rescales and
		// reclaims), all values (0xFF literals), runs and counts of
		// every size, runs across flushes, and a long mixed stream
		std::vector<unsigned char> longrun(600, 'x'), counts, mixed;
		for (int r = 0; r < 40; r++)
			counts.insert(counts.end(), r + 1,
				      static_cast<unsigned char>(r * 13));
		for (int r = 0; r < 4; r++) {
			mixed.insert(mixed.end(), text.begin(), text.end());
			mixed.insert(mixed.end(), rnd.begin(), rnd.end());
			mixed.insert(mixed.end(), all.begin(), all.end());
		}
		one_case("text", 0, 0, 128, text);
		one_case("text-frame", 0, 0, 1000000, text);
		one_case("random", 0, 0, 100, rnd);
		one_case("all", 0, 0, 64, all);
		one_case("runs", 0, 0, 128, runs);
		one_case("long-run", 0, 0, 1000, longrun);
		one_case("run-flush", 0, 0, 7, longrun);
		one_case("counts", 0, 0, 512, counts);
		one_case("mixed", 0, 0, 256, mixed);
		// a weight that reaches 0x2000: all trees rescaled
		std::vector<unsigned char> heavy;
		for (int i = 0; i < 12000; i++) {
			heavy.push_back('a');
			heavy.push_back(static_cast<unsigned char>(i % 5 ? 'b' : 'c'));
		}
		one_case("heavy", 0, 0, 512, heavy);
		return 0;
	}
	if (v44) {
		// V.44: the largest values, the smallest (REINIT often), a
		// long N7, and transparent mode (random, all, runs)
		one_case("text", 4096, 255, 128, text, 12288);
		one_case("text-small", 256, 32, 64, text, 512);
		one_case("text-mid", 1024, 100, 1000, text, 2048);
		one_case("random", 4096, 255, 100, rnd, 12288);
		one_case("all", 1024, 64, 64, all, 4096);
		one_case("runs", 1024, 255, 128, runs, 3072);
		return 0;
	}
	one_case("text", 2048, 34, 128, text);
	one_case("text-small", 512, 6, 128, text);
	one_case("text-long", 2048, 250, 64, text);
	one_case("random", 2048, 34, 100, rnd);
	one_case("all", 2048, 34, 64, all);
	one_case("runs", 1024, 34, 128, runs);
	if (mnp5) {
		// MNP 5: the longest count (250), runs across flushes, and
		// counts of every size
		std::vector<unsigned char> longrun(600, 'x'), counts;
		for (int r = 0; r < 260; r++)
			counts.insert(counts.end(), r + 1,
				      static_cast<unsigned char>(r));
		one_case("long-run", 0, 0, 1000, longrun);
		one_case("run-flush", 0, 0, 7, longrun);
		one_case("counts", 0, 0, 512, counts);
	}
	return 0;
}
