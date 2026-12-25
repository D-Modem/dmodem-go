// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors
//
// pcm_golden.cpp - writes testdata/pcm_golden.txt, the golden vectors of
// the PCM modes of the Go port, from the blocks of the C++ modem: the
// data mode encoder of K56flex, the training of the K56flex digital
// modem, and a call between two V.91 modems. Each line of the output is
// "name value value ...". scripts/golden.sh builds and runs it against a
// D-Modem checkout.

#include <cstdint>
#include <cstdio>
#include <cstring>

#include "dm_types.h"
#include "k56flex.h"
#include "k56flex_rx.h"
#include "v34.h"
#include "v90.h"
#include "v91.h"

using namespace dsp;

/* a pseudo random generator that the Go test copies: the next value of
   the LCG in *r, 16 bits of it */
static uint32_t rnd16(uint32_t *r)
{
	*r = *r * 1103515245u + 12345u;
	return (*r >> 8) & 0xffff;
}

/* FNV-1a of 32 bits, over the low octet of each value then its high
   octet */
static uint32_t fnv(uint32_t h, int v)
{
	h = (h ^ static_cast<uint32_t>(v & 0xff)) * 16777619u;
	return (h ^ static_cast<uint32_t>((v >> 8) & 0xff)) * 16777619u;
}

/* the K56flex encoder: 24 frames of random bits for each pad, rate and
   robbed-bit pattern, in each law */
static void k56_enc_vectors()
{
	static const unsigned char robbed[] = { 0, 0x01, 0x15, 0x1f };
	for (int law = 0; law < 2; law++)
		for (int pad = 0; pad < 3; pad++)
			for (int i = 0; i < K56_NRATES; i++)
				for (unsigned char rb : robbed) {
					K56Enc e;
					s32 rate = 32000 + 2000 * i;
					if (e.init({ rate, static_cast<s16>(pad),
						     static_cast<s16>(law), rb }))
						continue;
					uint32_t seed = static_cast<uint32_t>(
						1000 * law + 100 * pad + i + rb);
					printf("k56enc %d %d %d %d", law, pad,
					       static_cast<int>(rate), rb);
					for (int f = 0; f < 24; f++) {
						unsigned char bits[K56_MAXBITS];
						unsigned char code[8];
						s16 nb = e.frame_bits();
						for (s16 k = 0; k < nb; k++)
							bits[k] = static_cast<unsigned char>(
								(rnd16(&seed) >> 7) & 1);
						e.frame(bits, code);
						for (int k = 0; k < 8; k++)
							printf(" %d", code[k]);
					}
					printf("\n");
				}
}

/* the training of the digital modem, to its data: for each segment its
   length, the hash of its codes and its first 48 codes */
static void k56_train_vectors()
{
	struct {
		s16 law, pad, as_isdn, no_trn1b, rn;
	} cases[] = {
		{ 0, 0, 0, 0, 0 }, { 1, 1, 1, 0, 0 }, { 0, 2, 0, 1, 1 },
	};
	int c = 0;
	for (const auto &k : cases) {
		K56Train t;
		t.init(k.law);
		t.as_isdn = k.as_isdn;
		t.no_trn1b = k.no_trn1b;
		t.js = 0x89b0;
		for (int i = 0; i < 11; i++) {
			t.mp[i] = static_cast<unsigned char>(0x11 * i + 3);
			t.mpp[i] = static_cast<unsigned char>(0x37 * i + 5);
		}
		while (t.seg != K56_DATA) {
			s16 seg = t.seg;
			if (seg == K56_R2) {
				t.pad = k.pad;
				t.rn = k.rn;
			}
			uint32_t h = 2166136261u;
			int n = 0;
			unsigned char first[48];
			while (t.seg == seg) {
				unsigned char code = t.next();
				h = fnv(h, code);
				if (n < 48)
					first[n] = code;
				n++;
			}
			printf("k56train %d %d %d %u", c, seg, n, h);
			for (int i = 0; i < n && i < 48; i++)
				printf(" %d", first[i]);
			printf("\n");
		}
		printf("k56train %d end %d %d\n", c, static_cast<int>(t.total),
		       static_cast<int>(t.t1b));
		c++;
	}
}

/* the data of one V.91 modem: random bits out, the hash of the bits in */
struct V91Data {
	uint32_t seed, hin = 2166136261u;
	s32 nin = 0;
};

static void v91_get(void *ctx, unsigned char *bits, s32 n)
{
	V91Data *d = static_cast<V91Data *>(ctx);
	for (s32 i = 0; i < n; i++)
		bits[i] = static_cast<unsigned char>((rnd16(&d->seed) >> 7) & 1);
}

static void v91_put(void *ctx, const unsigned char *bits, s32 n)
{
	V91Data *d = static_cast<V91Data *>(ctx);
	for (s32 i = 0; i < n; i++)
		d->hin = fnv(d->hin, bits[i]);
	d->nin += n;
}

/* a call between two V.91 modems on a line of 40 symbols each way, in
   each law (the control channel asked for in A-law): the hash of the
   symbols each sends in each 500, their events, and the bits received */
static void v91_vectors()
{
	for (int law = 0; law < 2; law++) {
		V91 m[2];
		V91Data d[2];
		s16 line[2][41] = {};
		for (int i = 0; i < 2; i++) {
			d[i].seed = static_cast<uint32_t>(11 + i + 10 * law);
			m[i].init(static_cast<s16>(law), static_cast<s16>(i == 0),
				  0, static_cast<s16>(law), 0);
			m[i].link.hget = v91_get;
			m[i].link.hput = v91_put;
			m[i].link.hctx = &d[i];
		}
		uint32_t h[2] = { 2166136261u, 2166136261u };
		for (s32 n = 0; n < 8000; n++) {
			s16 y[2];
			for (int i = 0; i < 2; i++) {
				s16 ev = m[i].sample(line[1 - i][0], &y[i]);
				h[i] = fnv(h[i], y[i]);
				if (ev)
					printf("v91ev %d %d %d %d\n", law, i,
					       static_cast<int>(n), ev);
			}
			for (int i = 0; i < 2; i++) {
				memmove(line[i], line[i] + 1, 40 * sizeof(s16));
				line[i][40] = y[i];
			}
			if (n % 500 == 499)
				printf("v91tx %d %d %u %u\n", law,
				       static_cast<int>(n), h[0], h[1]);
		}
		for (int i = 0; i < 2; i++)
			printf("v91rx %d %d %d %u %d %d\n", law, i,
			       static_cast<int>(d[i].nin), d[i].hin,
			       m[i].our_drn, m[i].cp_rx.drn);
	}
}

/* the receiver of the K56flex analogue modem: the training and data of
   the digital modem through a line (an echo of the codec, a little
   noise, the pad and the robbed bits of the network) for each case; its
   events, where its segments start, what it found, the bits it decoded */
static void k56_rx_vectors()
{
	struct {
		s16 law, down, pad;
		unsigned char robbed;
	} cases[] = {
		{ 0, 13, 0, 0 }, { 1, 11, 0, 0 }, { 0, 3, 1, 0x01 },
		{ 1, 4, 2, 0x21 },
	};
	const int t1b = 512 + 288 + 16368;
	int c = 0;
	for (const auto &k : cases) {
		s16 lin[128];
		for (s16 i = 0; i < 128; i++)
			lin[i] = v90_ucode_linear(k.law, i);
		static K56Rx rx;
		rx.init(k.law, 8000);
		const f32 h[3] = { 1, 0.12f, -0.05f };
		f32 hist[3] = { 0, 0, 0 };
		uint32_t seed = 7, hb = 2166136261u;
		int n = 0, nbits = 0;
		s32 ev_k[8];
		for (int i = 0; i < 8; i++)
			ev_k[i] = -1;
		auto put = [&](unsigned char code) {
			s16 b = (k.robbed >> ((n - t1b % 6 + 6) % 6)) & 1 ? 1 : 2;
			f32 v = k56_rbs_value(lin, k.law, code, k.pad, 2, b,
					      !(code & 0x80));
			if (!(code & 0x80))
				v = -v;
			n++;
			hist[2] = hist[1];
			hist[1] = hist[0];
			hist[0] = v;
			f32 y = 0;
			for (int i = 0; i < 3; i++)
				y += h[i] * hist[i];
			y += static_cast<f32>(static_cast<int>(rnd16(&seed)) -
					      0x8000) / 4096;
			rx.line(y);
			unsigned char bb[256];
			s16 m = rx.take(bb, 256);
			for (s16 i = 0; i < m; i++)
				hb = fnv(hb, bb[i]);
			nbits += m;
			const s16 ev[8] = { rx.ev_r, rx.ev_trained, rx.ev_js,
					    rx.ev_r2, rx.ev_trn2a, rx.ev_mp,
					    rx.ev_mpack, rx.ev_data };
			for (int i = 0; i < 8; i++)
				if (ev[i] && ev_k[i] < 0)
					ev_k[i] = rx.k;
		};
		K56Train t;
		t.init(k.law);
		{
			V34Mp mp;
			unsigned char b[88];
			memset(&mp, 0, sizeof mp);
			mp.rate_ca = 12;
			mp.rate_ac = k.down;
			mp.rate_mask = 0x3FFF;
			mp.asym = 1;
			for (s16 a = 0; a < 2; a++) {
				unsigned char *o = a ? t.mpp : t.mp;
				mp.ack = a;
				mp.build(b);
				memset(o, 0, 11);
				for (s16 i = 0; i < 88; i++)
					o[i / 8] = static_cast<unsigned char>(
						o[i / 8] | (b[i] & 1) << (i % 8));
			}
		}
		while (t.seg != K56_DATA) {
			if (t.seg == K56_R2)
				t.pad = k.pad;
			put(t.next());
		}
		K56Enc e;
		e.init({ static_cast<s32>(30000 + 2000 * k.down), k.pad,
			 k.law, k.robbed });
		uint32_t bseed = 99;
		for (int f = 0; f < 6 + 300; f++) {
			unsigned char bits[K56_MAXBITS], code[8];
			s16 nb = e.frame_bits();
			for (s16 i = 0; i < nb; i++)
				bits[i] = f < 6 ? 1 : static_cast<unsigned char>(
					(rnd16(&bseed) >> 7) & 1);
			e.frame(bits, code);
			for (int i = 0; i < 8; i++)
				put(code[i]);
		}
		s32 errs = rx.dec.errors;
		for (int i = 0; i < 400; i++)
			put(0x80);
		printf("k56rx %d", c);
		for (int i = 0; i < 8; i++)
			printf(" %d", static_cast<int>(ev_k[i]));
		printf(" %d %d %d %d %d %d %d %d %d %d %d %u %.6g\n",
		       static_cast<int>(rx.k_r2), static_cast<int>(rx.k_trn2b),
		       static_cast<int>(rx.k_data), rx.js, rx.pad, rx.robbed,
		       rx.mp.rate_ac, rx.bad, rx.max_rate(),
		       static_cast<int>(errs), nbits, hb, rx.mse);
		c++;
	}
}

int main()
{
	k56_enc_vectors();
	k56_train_vectors();
	v91_vectors();
	k56_rx_vectors();
	return 0;
}
