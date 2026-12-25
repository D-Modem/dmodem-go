// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors
//
// g729_golden.cpp - writes testdata/g729.txt, the golden vectors of the
// Go G.729 Annex A and B, from the C++ codec of D-Modem. The input is
// made with integer arithmetic only, so that the Go test makes the same
// samples (g729/golden_test.go). Each frame has one line:
//
//     frame <run> <n> <type> <parameters...> pcm <hash>
//
// run 0 is the coder without DTX, and its decoder conceals each 23rd
// frame as lost; run 1 is the coder with DTX, and its decoder conceals
// each 37th frame. type is 0 (none sent), 1 (speech) or 2 (SID). The
// parameters are those that the encoder gives (11, 4 or none), in
// decimal. hash is the FNV-1a hash (32 bits) of the 80 samples from the
// decoder, as little-endian octets.
//
//     g729-golden > testdata/g729.txt

#include <cstdint>
#include <cstdio>
#include <cstdlib>

#include "g729a.h"

using namespace dlink;

// signal makes the input: bursts of a triangle wave with a changing
// pitch and a changing level, with noise under them.
struct Signal {
	uint32_t seed = 1, phase = 0;
	int n = 0;
	// next returns the next sample of frame f.
	int16_t next(int f)
	{
		seed = seed * 1103515245u + 12345u;
		const int32_t noise = (static_cast<int32_t>(seed >> 16 & 0x7fff) -
				       16384) >> 5;
		phase += 0x00800000u + static_cast<uint32_t>(n % 4000) * 0x200u;
		const int32_t tri = std::abs(static_cast<int32_t>(phase >> 16) -
					     32768) - 16384;
		const int32_t e = n % 800 < 400 ? n % 800 : 800 - n % 800;
		n++;
		int32_t v = f / 50 % 3 != 2 ? tri * e / 400 / 3 : 0;
		v += noise;
		if (v > 32767)
			v = 32767;
		if (v < -32768)
			v = -32768;
		return static_cast<int16_t>(v);
	}
};

// fnv returns the FNV-1a hash of the samples as little-endian octets.
static uint32_t fnv(const int16_t *pcm)
{
	uint32_t h = 2166136261u;
	for (int i = 0; i < g729::FRAME; i++)
		for (int b = 0; b < 2; b++) {
			h ^= static_cast<uint8_t>(static_cast<uint16_t>(pcm[i]) >> (8 * b));
			h *= 16777619u;
		}
	return h;
}

// run codes and decodes frames frames, with DTX on or off, and writes
// a line for each.
static void run(int id, bool dtx, int frames, int lost)
{
	g729::Encoder enc;
	g729::Decoder dec;
	enc.set_dtx(dtx);
	Signal sig;
	for (int f = 0; f < frames; f++) {
		int16_t pcm[g729::FRAME], out[g729::FRAME], prm[g729::PRMS] = {};
		for (int i = 0; i < g729::FRAME; i++)
			pcm[i] = sig.next(f);
		const int type = enc.encode(pcm, prm);
		dec.decode(type, prm, f % lost == lost - 1, out);
		printf("frame %d %d %d", id, f, type);
		const int n = type == g729::SPEECH ? g729::PRMS :
			type == g729::SID ? g729::SID_PRMS : 0;
		for (int i = 0; i < n; i++)
			printf(" %d", prm[i]);
		printf(" pcm %08x\n", fnv(out));
	}
}

int main()
{
	run(0, false, 300, 23);
	run(1, true, 450, 37);
	return 0;
}
