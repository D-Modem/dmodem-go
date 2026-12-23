// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors
//
// link_golden.cpp - writes the golden vectors of the Go link layer from
// the C++ modem's own V.42bis encoder. Each case has three lines:
//
//     case <name> <N2> <N7> <flush>
//     in <hex>
//     out <hex>
//
// The encoder takes the input one character at a time and flushes
// (C-FLUSH) after each <flush> characters, as LAPM does at the end of
// each I frame. scripts/golden.sh builds and runs it.

#include <cstdio>
#include <cstring>
#include <string>
#include <vector>

#include "v42bis.h"

using dlink::V42bis;

// hex prints the name and the octets of v in hexadecimal on one line.
static void hex(const char *name, const std::vector<unsigned char> &v)
{
	printf("%s ", name);
	for (unsigned char c : v)
		printf("%02x", c);
	printf("\n");
}

// one_case encodes in with N2 n2, N7 n7 and a flush after each flush
// characters, and prints the case.
static void one_case(const char *name, int n2, int n7, int flush,
		     const std::vector<unsigned char> &in)
{
	V42bis enc;
	if (enc.init(n2, n7)) {
		fprintf(stderr, "init %d %d failed\n", n2, n7);
		return;
	}
	std::vector<unsigned char> out;
	unsigned char buf[1024];
	for (size_t i = 0; i < in.size(); i++) {
		enc.encode(in[i]);
		if ((i + 1) % flush == 0 || i + 1 == in.size())
			enc.flush_encoder();
		for (s16 n; (n = enc.out(buf, sizeof(buf))) > 0;)
			out.insert(out.end(), buf, buf + n);
	}
	printf("case %s %d %d %d\n", name, n2, n7, flush);
	hex("in", in);
	hex("out", out);
}

int main()
{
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

	one_case("text", 2048, 34, 128, text);
	one_case("text-small", 512, 6, 128, text);
	one_case("text-long", 2048, 250, 64, text);
	one_case("random", 2048, 34, 100, rnd);
	one_case("all", 2048, 34, 64, all);
	one_case("runs", 1024, 34, 128, runs);
	return 0;
}
