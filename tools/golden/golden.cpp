// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors
//
// golden.cpp - writes the golden vectors of the Go port from the C++
// modem's own blocks: G.711, the V.22 scrambler, the oscillator, the
// biquads, the root raised cosine pulse, the arctangent, and the QAM
// blocks of phase 3: the trellis encoder, the Viterbi decoder, the QAM
// receiver, the echo canceller and the tone tracker; and the fax
// modulations and the T.4 and T.6 coders of phase 4. Each line
// of the output is "name value value ...". scripts/golden.sh builds and
// runs it against a D-Modem checkout.

#include <cstdio>
#include <cstdint>
#include <string>
#include <vector>
#include <algorithm>

#include "dm_types.h"
#include "dsp.h"
#include "g711.h"
#include "qam.h"
#include "fax.h"
#include "t4.h"

using namespace dsp;

/* the debug output of the DSP code: off */
extern "C" {
unsigned int dsplibs_debug_level = 0;
int dsplibs_debug_printf(const char *, ...) { return 0; }
}

/* a pseudo random generator that the Go test copies: the next value of
   the LCG in *r, 16 bits of it */
static uint32_t rnd16(uint32_t *r)
{
	*r = *r * 1103515245u + 12345u;
	return (*r >> 8) & 0xffff;
}

/* uniform noise of -0.5 to 0.5 from rnd16() */
static float noise(uint32_t *r)
{
	return static_cast<float>(rnd16(r)) / 65536.0f - 0.5f;
}

/* the QAM blocks: trellis, Viterbi, receiver, echo canceller, tone
   tracker */
static void qam_vectors()
{
	uint32_t r = 7;

	/* the trellis encoder at 14400 bit/s (6 bits a symbol), then the
	   Viterbi decoder on its points with noise */
	TrellisEnc enc{};
	static Viterbi vit;
	vit.init(v32_points_14400, 6);
	int idx[600];
	printf("trellis");
	for (int i = 0; i < 600; i++) {
		idx[i] = enc.encode(static_cast<s16>(rnd16(&r) & 63), 6);
		printf(" %d", idx[i]);
	}
	printf("\nviterbi");
	for (int i = 0; i < 600; i++) {
		cplx z = v32_points_14400[idx[i]];
		z.re += 1.2f * noise(&r);
		z.im += 1.2f * noise(&r);
		cplx d;
		printf(" %d", vit.decode(z, &d));
	}
	printf("\n");

	/* a QAM transmitter of random 7200 bit/s points into the receiver
	   through a channel of three echoes and noise; the receiver slices
	   and adapts as V.32's data mode does */
	QamTx tx;
	tx.init(8000, 1800, 2400, 0.25f, 6, sqrtf(40), 2000 * 1.41421f);
	tx.t = 0.25f;
	static QamRx rx;
	rx.init(8000, 1800, 2400, 0.25f, 6, 32, 40);
	float line[8] = { 0 };
	int syms = 0, sent = 0;
	float mse = 0;
	printf("qamrx");
	for (int n = 0; n < 8000 && syms < 1500; n++) {
		/* (the 4 training points first, as a training does) */
		float x = tx.sample([&r, &sent] {
			return sent++ < 600 ? v32_abcd[rnd16(&r) & 3] :
				v32_points_7200[rnd16(&r) & 15];
		});
		for (int k = 7; k > 0; k--)
			line[k] = line[k - 1];
		line[0] = x;
		float y = 0.8f * line[0] + 0.25f * line[3] - 0.1f * line[7] +
			200 * noise(&r);
		if (!rx.sample(y))
			continue;
		syms++;
		cplx d = syms < 600 ? v32_abcd[nearest_point(v32_abcd, 4, rx.z)] :
			v32_points_7200[nearest_point(v32_points_7200, 16, rx.z)];
		if (syms == 300)
			rx.jitter(true);
		rx.adapt(d, syms < 600 ? 0.02f : 0.004f, 0.05f, 0.0005f);
		mse += 0.01f * (cplx_pow(cplx_sub(rx.z, d)) / 40 - mse);
		if (syms % 3 == 0)
			printf(" %.9g %.9g", rx.z.re, rx.z.im);
	}
	printf("\nqamrx_state %.9g %.9g %.9g %.9g %.9g\n", rx.theta,
	       rx.dtheta, rx.t_adj, rx.power, mse);

	/* the echo canceller on random samples with an echo of three taps
	   and a weak far signal */
	static EchoCanceller ec;
	ec.init(64);
	float h[3] = { 0 };
	printf("echo");
	for (int n = 0; n < 6000; n++) {
		float t = 4000 * noise(&r);
		h[2] = h[1];
		h[1] = h[0];
		h[0] = t;
		float rx_ = 0.3f * h[0] - 0.2f * h[1] + 0.1f * h[2] +
			50 * noise(&r);
		float e = ec.run(t, rx_, n < 4000 ? 0.05f : 0);
		if (n == 4000)
			printf(" %.9g", ec.judge());
		if (n % 10 == 0)
			printf(" %.9g", e);
	}
	printf("\n");

	/* the tone tracker on 600 Hz with a phase reversal every 100 ms,
	   and noise */
	static ToneTrk tt;
	tt.init(600, 8000);
	Osc o{};
	o.set_freq(600, 8000);
	printf("tonetrk");
	for (int n = 0; n < 8000; n++) {
		float sgn = (n / 800) & 1 ? -1.0f : 1.0f;
		float x = n < 400 ? 0 : 1000 * sgn * o.next() + 100 * noise(&r);
		if (tt.run(x, 1000 * 1000 / 2, 8000))
			printf(" %d", n);
		if (n % 500 == 0)
			printf(" on%d", tt.on);
	}
	printf("\n");
}

/* the fax modulations of phase 4: for each one the first 4000 samples
   of the transmitter on pseudo random bits, and the bits that the
   receiver gives on the whole signal with noise */
struct FaxBits {
	uint32_t r;
	int left;
	std::string got;
};

static s16 fax_get(void *ctx)
{
	FaxBits *b = static_cast<FaxBits *>(ctx);
	if (b->left-- <= 0)
		return FAX_BIT_END;
	return rnd16(&b->r) & 1;
}

static void fax_put(void *ctx, s16 bit)
{
	static_cast<FaxBits *>(ctx)->got += static_cast<char>('0' + bit);
}

static void fax_vectors()
{
	static const struct {
		const char *name;
		enum fax_mod mod;
		s16 short_train;
	} cases[] = {
		{ "v27_4800", FM_V27_4800, 0 }, { "v27_2400", FM_V27_2400, 0 },
		{ "v29_9600", FM_V29_9600, 0 }, { "v29_4800", FM_V29_4800, 0 },
		{ "v17_14400", FM_V17_14400, 0 }, { "v17_7200s", FM_V17_7200, 1 },
		{ "v21", FM_V21, 0 },
	};
	for (const auto &c : cases) {
		static FaxTx tx;
		static FaxRx rx;
		FaxBits b{ 11, 3000, "" };
		uint32_t nr = 5;
		tx.init(c.mod, c.short_train, 8000, fax_get, &b);
		rx.init(c.mod, c.short_train, 8000, fax_put, &b, nullptr);
		printf("fax_%s", c.name);
		for (int n = 0; !tx.done; n++) {
			float y = tx.sample();
			if (n < 4000)
				printf(" %.9g", y);
			rx.sample(0.5f * y + 40 * noise(&nr));
		}
		for (int n = 0; n < 800; n++)
			rx.sample(40 * noise(&nr));
		printf("\nfaxrx_%s %s\n", c.name, b.got.c_str());
		rx.release();
	}
}

/* a test page for the T.4 coders: runs of pseudo random lengths, some
   rows the same as the row above, some with fine detail (where the
   uncompressed mode is shorter) */
static void t4_test_page(T4Page *p, s16 width, s32 rows)
{
	uint32_t r = 3;
	std::vector<unsigned char> row(T4_STRIDE(width));
	p->init(width, 1);
	for (s32 y = 0; y < rows; y++) {
		uint32_t kind = rnd16(&r) % 8;
		if (y > 0 && kind == 0) {
			p->add_row(nullptr);
			continue;
		}
		std::fill(row.begin(), row.end(), 0);
		for (s16 x = 0, black = 0; x < width; black ^= 1) {
			s16 run = kind == 1 ? 1 + rnd16(&r) % 3 :
				kind == 2 ? 1 + rnd16(&r) % 3000 :
				1 + rnd16(&r) % 90;
			for (s16 k = 0; k < run && x < width; k++, x++)
				if (black)
					row[x >> 3] |= 0x80 >> (x & 7);
		}
		p->add_row(row.data());
	}
}

/* the bytes of a T4Bits, as hex */
static void print_bits(const char *name, const T4Bits &b)
{
	printf("%s %zu ", name, b.n);
	for (size_t i = 0; i < (b.n + 7) / 8; i++)
		printf("%02x", b.buf[i]);
	printf("\n");
}

/* the T.4 and T.6 coders on the test page */
static void t4_vectors()
{
	static const s16 widths[] = { T4_WIDTH, T4_WIDTH_A3 };
	for (s16 w : widths) {
		T4Page p;
		t4_test_page(&p, w, 80);
		const char *sfx = w == T4_WIDTH ? "" : "_a3";
		char name[32];
		T4Bits b;
		p.encode_mh(&b, 0, 0, 1);
		snprintf(name, sizeof name, "t4_mh%s", sfx);
		print_bits(name, b);
		b.release();
		p.encode_mh(&b, 400, 1, 1);
		snprintf(name, sizeof name, "t4_mhfill%s", sfx);
		print_bits(name, b);
		b.release();
		p.encode_mr(&b, 4, 0, 0, 1, 0);
		snprintf(name, sizeof name, "t4_mr%s", sfx);
		print_bits(name, b);
		b.release();
		p.encode_mr(&b, 2, 300, 0, 1, 1);
		snprintf(name, sizeof name, "t4_mrunc%s", sfx);
		print_bits(name, b);
		b.release();
		p.encode_mmr(&b, 0);
		snprintf(name, sizeof name, "t4_mmr%s", sfx);
		print_bits(name, b);
		b.release();
		p.encode_mmr(&b, 1);
		snprintf(name, sizeof name, "t4_mmrunc%s", sfx);
		print_bits(name, b);
		b.release();
		p.release();
	}
}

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
	qam_vectors();
	fax_vectors();
	t4_vectors();
	return 0;
}
