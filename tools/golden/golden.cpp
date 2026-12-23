// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors
//
// golden.cpp - writes the golden vectors of the Go port from the C++
// modem's own blocks: G.711, the V.22 scrambler, the oscillator, the
// biquads, the root raised cosine pulse and the arctangent. Each line
// of the output is "name value value ...". scripts/golden.sh builds and
// runs it against a D-Modem checkout.

#include <cstdio>
#include <cstdint>

#include "dm_types.h"
#include "dsp.h"
#include "g711.h"

using namespace dsp;

int main()
{
	/* G.711: each 16-bit sample to mu-law and A-law, as hex */
	printf("ulaw");
	for (int i = -32768; i < 32768; i += 7)
		printf(" %02x", g711::lin2ulaw(i));
	printf("\nalaw");
	for (int i = -32768; i < 32768; i += 7)
		printf(" %02x", g711::lin2alaw(i));
	printf("\n");

	/* the scrambler on a pseudo random bit stream, and on ones */
	V22Scrambler s{};
	uint32_t lfsr = 1;
	printf("scramble");
	for (int i = 0; i < 2000; i++) {
		lfsr = lfsr * 1103515245u + 12345u;
		int bit = i < 1000 ? (lfsr >> 16) & 1 : 1;
		printf(" %d", s.scramble(bit));
	}
	printf("\n");

	/* an oscillator at 1800 Hz then -1200 Hz */
	Osc o{};
	o.set_freq(1800, 8000);
	printf("osc");
	for (int i = 0; i < 400; i++) {
		if (i == 200)
			o.set_freq(-1200, 8000);
		cplx c = o.next_cplx();
		printf(" %.9g %.9g", c.re, c.im);
	}
	printf("\n");

	/* a band pass and a low pass on an impulse and a step */
	Biquad bp{}, lp{};
	bp.bandpass(1200, 1, 8000);
	lp.lowpass(500, 0.707f, 8000);
	printf("biquad");
	for (int i = 0; i < 200; i++)
		printf(" %.9g %.9g", bp.run(i == 0 ? 1000.0f : 0), lp.run(1000));
	printf("\n");

	printf("rrc");
	for (int i = -64; i <= 64; i++)
		printf(" %.9g", rrc_pulse(i / 16.0f, 0.75f));
	printf("\n");

	printf("atan2");
	for (int i = 0; i < 360; i++) {
		double a = i * 3.14159265358979323846 / 180;
		printf(" %.17g", dsp_atan2(3 * sin(a), 3 * cos(a)));
	}
	printf("\n");
	return 0;
}
