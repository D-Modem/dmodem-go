// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors
//
// link_golden.cpp - writes the golden vectors of the Go link layer from
// the C++ modem's own encoders: V.42bis (no argument, or "v42bis"), MNP
// 5 ("mnp5") or V.44 ("v44"). Each case has three lines:
//
//     case <name> <N2> <N7> <flush> [<N8>]
//     in <hex>
//     out <hex>
//
// The encoder takes the input one character at a time and flushes
// after each <flush> characters, as LAPM and MNP do at the end of each
// frame. N2 and N7 are 0 for MNP 5. V.44 has N8 (its history) too.
// scripts/golden.sh builds and runs it.

#include <cstdio>
#include <cstring>
#include <string>
#include <vector>

#include "mnp5.h"
#include "v42bis.h"
#include "v44.h"

using dlink::Mnp5;
using dlink::V42bis;
using dlink::V44;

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
static bool mnp5, v44;
static void one_case(const char *name, int n2, int n7, int flush,
		     const std::vector<unsigned char> &in, int n8 = 0)
{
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
	v44 = argc > 1 && !strcmp(argv[1], "v44");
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
