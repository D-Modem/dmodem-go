// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors
//
// golden.cpp - writes the golden vectors of the Go port from the C++
// modem's own blocks: G.711, the V.22 scrambler, the oscillator, the
// biquads, the root raised cosine pulse, the arctangent, and the QAM
// blocks of phase 3: the trellis encoder, the Viterbi decoder, the QAM
// receiver, the echo canceller and the tone tracker; and the fax
// modulations and the T.4 and T.6 coders of phase 4; and the V.34
// data mode coding and the echo canceller of phase 5. Each line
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
#include "v34.h"
#include "modem_dp.h"
#include "v34_echo.h"
#include "v90.h"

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

/* the core's bits: not used (the V.34 coders take the host's) */
int modem_get_bits(struct modem *, int, u8 *, int) { return 0; }
int modem_put_bits(struct modem *, int, u8 *, int) { return 0; }

/* the V.34 data mode test source: bits of the LCG in ctx */
static void v34_hget(void *ctx, unsigned char *bits, s32 n)
{
	for (s32 i = 0; i < n; i++)
		bits[i] = (rnd16(static_cast<uint32_t *>(ctx)) >> 7) & 1;
}

/* the V.34 data mode test sink: the bits as text in ctx */
static void v34_hput(void *ctx, const unsigned char *bits, s32 n)
{
	for (s32 i = 0; i < n; i++)
		static_cast<std::string *>(ctx)->push_back('0' + bits[i]);
}

/* the V.34 data mode: the parameters of each rate, the shell mapper,
   the trellis codes, the transmitter and the receiver, and MP frames */
static void v34_vectors()
{
	uint32_t r = 11;

	/* the parameters: baud n expanded aux, then -1 or b K q M r J P g */
	printf("v34params");
	for (s16 baud = 0; baud < V34_NBAUDS; baud++)
		for (s16 n = 1; n <= 14; n++)
			for (s16 ex = 0; ex < 2; ex++)
				for (s16 aux = 0; aux < 2; aux++) {
					V34Params p;
					printf(" %d %d %d %d", baud, n, ex, aux);
					if (p.init(baud, n, ex, aux)) {
						printf(" -1");
						continue;
					}
					printf(" %d %d %d %d %d %d %d %.9g", p.b, p.K,
					       p.q, p.M, p.r, p.J, p.P, p.g);
				}
	printf("\n");

	/* the shell mapper: baud n expanded, then r0 and its 8 rings */
	printf("v34shell");
	const s16 sc[][3] = { { 0, 3, 0 }, { 4, 13, 1 }, { 5, 14, 1 },
			      { 3, 9, 0 } };
	for (const auto &c : sc) {
		V34Params p;
		if (p.init(c[0], c[1], c[2]))
			return;
		for (s16 i = 0; i < 40; i++) {
			u32 r0 = (rnd16(&r) << 16 | rnd16(&r)) &
				 ((1u << p.K) - 1);
			s16 m[8];
			p.shell_map(r0, m);
			printf(" %d %d %d %u", c[0], c[1], c[2], r0);
			for (s16 k = 0; k < 8; k++)
				printf(" %d", m[k]);
		}
	}
	printf("\n");

	printf("v34trellis");
	for (s16 c = 0; c < 3; c++)
		for (s16 s = 0; s < 64; s++)
			for (s16 y = 0; y < 16; y++)
				printf(" %d", v34_trellis.next[c][s][y]);
	printf("\n");

	/* the transmitter and the receiver: baud n expanded aux states
	   precoding nonlinear (the receiver without it) */
	static const s16 h[6] = { 3000, -1200, -800, 400, 200, -100 };
	const s16 dc[][7] = {
		{ 5, 14, 0, 0, 16, 0, 0 }, { 5, 13, 1, 0, 32, 0, 0 },
		{ 0, 1, 0, 0, 16, 0, 0 }, { 1, 4, 0, 0, 64, 0, 0 },
		{ 2, 8, 1, 1, 16, 0, 0 }, { 3, 10, 0, 0, 64, 1, 0 },
		{ 4, 12, 1, 0, 32, 1, 0 }, { 4, 11, 0, 0, 16, 0, 1 },
	};
	for (s16 ci = 0; ci < 8; ci++) {
		const s16 *c = dc[ci];
		V34Params p;
		if (p.init(c[0], c[1], c[2], c[3]))
			return;
		p.states = c[4];
		if (c[5])
			p.set_precoder(h);
		if (c[6])
			p.set_nonlinear(0.3125);
		static V34DataTx tx;
		static V34DataRx rx;
		tx.init(&p);
		uint32_t src = 99 + ci;
		tx.link.hget = v34_hget;
		tx.link.hctx = &src;
		std::string got;
		V34Params pr = p;
		pr.theta = 0;
		pr.nl_gain = 1;
		rx.init(&pr);
		rx.link.hput = v34_hput;
		rx.link.hctx = &got;
		u32 ts = 0, rs = 0;
		cplx hist[3] = {};
		printf("v34tx%d", ci);
		for (s16 i = 0; i < 640; i++) {
			cplx z = tx.symbol(&ts, 18);
			if (i < 160)
				printf(" %.9g %.9g", z.re, z.im);
			/* the channel: 1 + H(z) with precoding, and noise */
			cplx y = z;
			if (c[5]) {
				for (s16 k = 0; k < 3; k++) {
					f32 hr = h[2 * k] / 16384.0f,
					    hi = h[2 * k + 1] / 16384.0f;
					y.re += hist[k].re * hr - hist[k].im * hi;
					y.im += hist[k].re * hi + hist[k].im * hr;
				}
				hist[2] = hist[1];
				hist[1] = hist[0];
				hist[0] = z;
			}
			y.re += noise(&r) * 0.1f * p.g;
			y.im += noise(&r) * 0.1f * p.g;
			if (!c[6])
				rx.symbol(y, &rs, 18);
		}
		printf("\nv34rx%d %s\n", ci, got.empty() ? "-" : got.c_str());
	}

	/* the nonlinear encoder and its inverse */
	printf("v34nl");
	for (s16 i = 0; i < 50; i++) {
		cplx z = { noise(&r) * 6, noise(&r) * 6 };
		cplx w = v34_nonlinear(z, 0.3125f),
		     x = v34_nonlinear_inv(w, 0.3125f);
		printf(" %.9g %.9g %.9g %.9g", w.re, w.im, x.re, x.im);
	}
	printf("\n");

	/* V.FC: its parameters (baud n, then -1 or b K q M k pattern g),
	   and its transmitter and receiver */
	printf("v34vfcparams");
	for (s16 baud = 0; baud < V34_NBAUDS; baud++)
		for (s16 n = 6; n <= 12; n++) {
			V34Params p;
			printf(" %d %d", baud, n);
			if (p.vfc_init(baud, n, 8)) {
				printf(" -1");
				continue;
			}
			printf(" %d %d %d %d %d %d %.9g", p.b, p.K, p.q, p.M,
			       p.vfc_k, p.vfc_pat, p.g);
		}
	printf("\n");
	const s16 vc[][3] = { { 4, 12, 32 }, { 2, 9, 8 }, { 0, 7, 8 },
			      { 5, 11, 32 }, { 1, 10, 8 } };
	for (s16 ci = 0; ci < 5; ci++) {
		V34Params p;
		if (p.vfc_init(vc[ci][0], vc[ci][1], vc[ci][2]))
			return;
		static V34DataTx tx;
		static V34DataRx rx;
		tx.init(&p);
		uint32_t src = 7 + ci;
		tx.link.hget = v34_hget;
		tx.link.hctx = &src;
		std::string got;
		rx.init(&p);
		rx.link.hput = v34_hput;
		rx.link.hctx = &got;
		u32 ts = 0, rs = 0;
		printf("v34vfctx%d", ci);
		for (s16 i = 0; i < 640; i++) {
			cplx z = tx.symbol(&ts, 5);
			if (i < 160)
				printf(" %.9g %.9g", z.re, z.im);
			z.re += noise(&r) * 0.1f * p.g;
			z.im += noise(&r) * 0.1f * p.g;
			rx.symbol(z, &rs, 5);
		}
		printf("\nv34vfcrx%d %s\n", ci, got.empty() ? "-" : got.c_str());
	}

	/* MP frames: type 0 and type 1 */
	V34Mp mp{};
	mp.rate_ca = 14;
	mp.rate_ac = 12;
	mp.trellis = 2;
	mp.nonlinear = 1;
	mp.expanded = 1;
	mp.ack = 1;
	mp.rate_mask = 0x2fff;
	mp.asym = 1;
	for (s16 t = 0; t < 2; t++) {
		unsigned char b[188];
		mp.type = t;
		for (s16 i = 0; i < 6; i++)
			mp.h[i] = t ? h[i] : 0;
		s16 len = mp.build(b);
		printf("v34mp%d", t);
		for (s16 i = 0; i < len; i++)
			printf(" %d", b[i]);
		printf("\n");
	}
}

/* the sample rate converters: 8000 -> 9600 Hz and 9600 -> 8000 Hz on a
   tone with noise, after silence */
static void rs_vectors()
{
	uint32_t r = 21;
	Resampler up, down;
	up.init(6, 5);
	down.init(5, 6);
	printf("rsup");
	for (int i = 0; i < 400; i++) {
		f32 x = i < 50 ? 0 : 3000 * sinf(i * 0.7f) + 500 * noise(&r);
		f32 o[2];
		s16 n = up.run(x, o);
		for (s16 k = 0; k < n; k++)
			printf(" %.9g", o[k]);
	}
	printf("\nrsdown");
	for (int i = 0; i < 480; i++) {
		f32 x = i < 50 ? 0 : 3000 * sinf(i * 0.5f) + 500 * noise(&r);
		f32 o[2];
		s16 n = down.run(x, o);
		for (s16 k = 0; k < n; k++)
			printf(" %.9g", o[k]);
	}
	printf("\n");
}

/* the V.34 echo canceller: our signal (noise), a near echo, a far echo
   3000 samples late and noise; it trains for 9600 samples (the far
   search at its times), then runs 2400 without adaptation.  Each 16th
   output, then the far part's delay and the powers */
static V34Echo ec34;
static void ec34_vectors()
{
	uint32_t r = 77;
	static f32 tx[12000];
	ec34.init();
	ec34.start(0);
	printf("ec34");
	for (int i = 0; i < 12000; i++) {
		tx[i] = 8000 * noise(&r);
		f32 rx = 100 * noise(&r);
		if (i >= 3)
			rx += 0.5f * tx[i - 3];
		if (i >= 10)
			rx -= 0.2f * tx[i - 10];
		if (i >= 3004)
			rx += 0.25f * tx[i - 3000] + 0.1f * tx[i - 3004];
		if (i < 9600)
			ec34.train_step(9600);
		else
			ec34.mu = 0;
		f32 y = ec34.run(tx[i], rx);
		if (i % 16 == 0)
			printf(" %.9g", y);
	}
	printf("\nec34state %d %d %.9g %.9g %.9g %.9g\n", ec34.far_on,
	       ec34.far_delay, ec34.pw_rx, ec34.pw_err, ec34.pw_near,
	       ec34.pw_far);
}


/* the half-duplex control channel: our transmitter (caller or
   answerer) through a script of segments into the other side's
   receiver, with noise.  The script: silence, PPh, ALT, MPh two times,
   E and data, ones; then silence, Sh and S-bar h, ALT, E and data,
   ones, silence.  Each 4th line sample, then the receiver's events (at
   their symbols), its MPh, its mse and the data bits it took */
struct CcEvents {
	s32 pph, shbar, ac, mp, e;
};

/*
 * cc_vectors - writes one case of the control channel.
 *   name:   the name of its lines.
 *   caller: the transmitter is the caller's.
 *   delay:  the line's delay, in samples.
 *   nz:     the noise's amplitude (0: digital silence).
 */
static void cc_vectors(const char *name, s16 caller, s32 delay, f32 nz)
{
	static V34CcTx tx;
	static V34CcRx rx;
	uint32_t r = caller ? 21 : 22, src = caller ? 31 : 32;
	std::string got;
	CcEvents ev = { -1, -1, -1, -1, -1 };
	std::vector<f32> line(static_cast<size_t>(delay) + 1, 0.0f);

	tx.init(caller);
	tx.link = CoreBits{ nullptr, v34_hget, nullptr, &src };
	rx.init(!caller);
	rx.resync();
	rx.link = CoreBits{ nullptr, nullptr, v34_hput, &got };
	tx.mp.rate_ca = 12;
	tx.mp.rate_ac = 1;
	tx.mp.trellis = 1;
	tx.mp.expanded = 1;
	tx.mp.rate_mask = 0x0FFF;
	printf("%s", name);
	/* (in samples: 16 a symbol) */
	for (s32 i = 0; i < 16 * 900; i++) {
		s32 sym = i / 16;
		if (i % 16 == 0) {
			switch (sym) {
			case 20: tx.segment(V34CC_PPH); break;
			case 52: tx.segment(V34CC_ALT); break;
			case 92: tx.segment(V34CC_MPH); break;
			case 400: tx.segment(V34CC_ONES); break;
			case 420: tx.segment(V34CC_SILENCE); break;
			case 470: rx.resync(); tx.segment(V34CC_SH); break;
			case 486: tx.segment(V34CC_SHBAR); break;
			case 490: tx.segment(V34CC_ALT); break;
			case 520: tx.segment(V34CC_E); break;
			case 860: tx.segment(V34CC_ONES); break;
			case 880: tx.segment(V34CC_SILENCE); break;
			}
		}
		if (tx.seg == V34CC_MPH && tx.mp_sent >= 2)
			tx.mp_to_e = 1;
		f32 y = tx.sample();
		if (i % 4 == 0)
			printf(" %.9g", y);
		/* (the line's delay: a sample of it a step) */
		line[static_cast<size_t>(delay)] = y;
		rx.sample(0.5f * line[0] + nz * noise(&r));
		std::copy(line.begin() + 1, line.end(), line.begin());
		if (rx.ev_pph && ev.pph < 0) ev.pph = rx.sym;
		if (rx.ev_shbar && ev.shbar < 0) ev.shbar = rx.sym;
		if (rx.ev_ac && ev.ac < 0) ev.ac = rx.sym;
		if (rx.ev_mp && ev.mp < 0) ev.mp = rx.sym;
		if (rx.ev_e && ev.e < 0) ev.e = rx.sym;
	}
	printf("\n%sev %d %d %d %d %d %d %d %d %d %d %d %.9g %d\n",
	       name, ev.pph, ev.shbar, ev.ac, ev.mp, ev.e, rx.mp.rate_ca,
	       rx.mp.rate_ac, rx.mp.trellis, rx.mp.expanded, rx.mp.rate_mask,
	       rx.ended, rx.mse, rx.sym);
	printf("%sbits %s\n", name, got.c_str());
	rx.release();
}

/* print n bits (one per byte) as "name b b ..." */
static void print_bitv(const char *name, const unsigned char *b, s32 n)
{
	printf("%s", name);
	for (s32 i = 0; i < n; i++)
		printf(" %d", b[i]);
	printf("\n");
}

/* the CP of the V.90 vectors: two constellations, sr and ld given */
static V90Cp v90_test_cp(s16 sr, s16 ld)
{
	V90Cp cp{};
	cp.cp = 1;
	cp.drn = 11;
	cp.sr = sr;
	cp.ld = ld;
	cp.rate_mask = 0x1234;
	cp.a1 = 40;
	cp.a2 = -20;
	cp.b1 = 50;
	cp.b2 = -30;
	for (int i = 0; i < 6; i++)
		cp.con[i] = static_cast<s16>(i % 2);
	cp.ncon = 2;
	for (int u = 0; u < 128; u++) {
		cp.mask[0][u] = u >= 21 && u % 3 == 0;
		cp.mask[1][u] = u >= 10 && u % 2 == 0;
	}
	return cp;
}

/* the frames of the V.90 transmitter's encoder: LCG bits */
static uint32_t v90_seed;
static void v90_frame(void *, V90Tx *t, unsigned char *bits, s16 *last)
{
	(void)last;
	s16 D = static_cast<s16>(t->enc.S + t->enc.K);
	for (s16 i = 0; i < D; i++)
		bits[i] = static_cast<unsigned char>((rnd16(&v90_seed) >> 7) & 1);
}

/* the V.90 digital modem's transmitter: the codeword values, Jd, the
   DIL descriptor, CP and MP frames, the encoder at each shaping
   setting, and phase 3 and 4 as samples */
static void v90_vectors()
{
	for (int law = 0; law < 2; law++) {
		printf("v90lin%d", law);
		for (int u = 0; u < 128; u++)
			printf(" %d", v90_ucode_linear(static_cast<s16>(law),
						      static_cast<s16>(u)));
		printf("\n");
	}

	V90Dil dil{};
	dil.n = 5;
	dil.lsp = 12;
	dil.ltp = 20;
	for (int i = 0; i < 20; i++) {
		dil.sp[i] = static_cast<unsigned char>(i % 3 != 0);
		dil.tp[i] = static_cast<unsigned char>(i % 4 != 1);
	}
	for (int i = 0; i < 8; i++) {
		dil.h[i] = static_cast<s16>(i % 3);
		dil.ref[i] = static_cast<s16>(10 + 13 * i);
	}
	const unsigned char uc[5] = { 5, 40, 77, 100, 127 };
	std::copy_n(uc, 5, dil.ucode);
	unsigned char b[3000];
	s16 n = dil.build(b);
	print_bitv("v90dil", b, n);
	printf("v90dillen %d\n", v90_dil_length(b, n));

	V90Cp cp = v90_test_cp(3, 1);
	n = cp.build(b);
	print_bitv("v90cp", b, n);
	printf("v90cplen %d\n", v90_cp_length(b, n));

	const s16 h[6] = { 3000, -1200, -800, 400, 200, -100 };
	n = v90_mp_build(b, 12, 2, 1, 1, 0x1fff, h);
	print_bitv("v90mp1", b, n);
	n = v90_mp_build(b, 12, 0, 0, 0, 0x0fff, nullptr);
	print_bitv("v90mp0", b, n);

	/* the encoder: no shaping, and shaping frames of 6, 3 and 2
	   symbols with look-ahead 0 to 3 */
	const s16 shapes[][2] = { { 0, 0 }, { 1, 0 }, { 2, 2 }, { 3, 1 },
				  { 3, 3 } };
	for (const auto &sh : shapes) {
		V90Cp c = v90_test_cp(sh[0], sh[1]);
		s16 lin[128];
		for (int u = 0; u < 128; u++)
			lin[u] = v90_ucode_linear(0, static_cast<s16>(u));
		V90Enc e{};
		s16 D = static_cast<s16>(6 - sh[0] + 31);
		printf("v90enc%d%d %d", sh[0], sh[1], e.init(&c, D, lin));
		uint32_t seed = 77;
		for (int f = 0; f < 200; f++) {
			unsigned char bits[48];
			for (s16 i = 0; i < D; i++)
				bits[i] = static_cast<unsigned char>(
					(rnd16(&seed) >> 7) & 1);
			e.push(bits, f == 120);
			s16 out[6];
			while (e.pop(out))
				for (int i = 0; i < 6; i++)
					printf(" %d", out[i]);
		}
		printf("\n");
	}

	/* phase 3 and 4: Sd, TRN1d, Jd, Jd', the DIL, Ri, Ri-bar and
	   the encoder, A-law, UINFO 60 */
	V90Tx t{};
	t.init(1, 60);
	t.dil = dil;
	t.trn1d_len = 600;
	t.segment(V90_SD);
	V90Cp c = v90_test_cp(2, 2);
	t.enc.init(&c, 6 - 2 + 31, t.lin);
	t.get_frame = v90_frame;
	v90_seed = 99;
	printf("v90tx");
	bool ri = false;
	for (int k = 0; k < 9000; k++) {
		if (k == 1500)
			t.end_jd();
		if (t.seg == V90_DIL && t.dil_rounds >= 2)
			t.end_dil();
		if (!ri && t.next) {
			ri = true;
			t.segment(V90_RI);
		}
		if (ri && t.seg == V90_RI && t.n >= 100)
			t.end_ri();
		printf(" %d", t.sample());
	}
	printf("\n");
	for (int i = 0; i < t.nbits; i++)
		b[i] = t.bits[i];
	print_bitv("v90jd", b, t.nbits);

	/* V.92's QTS, QTS-bar and ANSpcm, mu-law */
	V90Tx q{};
	q.init(0, 60);
	q.uqts = v92_uqts(5);
	q.anspcm_init(1);
	q.segment(V90_QTS);
	printf("v92qts");
	for (int k = 0; k < 4000; k++)
		printf(" %d", q.sample());
	printf("\n");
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
	v34_vectors();
	rs_vectors();
	ec34_vectors();
	cc_vectors("v34cc1", 1, 0, 50);
	cc_vectors("v34cc0", 0, 0, 50);
	/* on digital silence, delayed so that the receiver starts at the
	   wrong timing phase (and the caller's, at the wrong carrier
	   phase) */
	cc_vectors("v34cc1s", 1, 9, 0);
	cc_vectors("v34cc0s", 0, 8, 0);
	v90_vectors();
	return 0;
}
