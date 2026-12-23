/*
 * SPDX-License-Identifier: AGPL-3.0-only
 * Copyright (C) 2026 D-Modem Authors
 *
 *    hdxpeer.cpp - the C++ half-duplex V.34 modem of D-Modem (v34.h's
 *                  v34_hdx_*) on raw samples, so that a Go test can
 *                  call it or answer it
 *
 *    The line: blocks of 160 samples (16 bit, little-endian, 8000 Hz).
 *    Each block that comes on standard input gives one block on standard
 *    output.  The modem ends at the end of standard input.
 *
 *    The script, the same on the Go side: when the control channel is
 *    up the first time, each side sends its first message on it.  The
 *    source sends the page on the primary channel once the recipient's
 *    first message is in.  When the control channel is up again, each
 *    side sends its second message.  A message is a 0 (to find it after
 *    the idle ones), then its bits.
 *
 *    Standard error: one line for each step:
 *        UP <n> <rate> <source>     the control channel is up
 *        PRIMARY UP | PRIMARY DOWN
 *        CC <n> <bit errors>        the remote's message n came
 *        PAGE <bit errors>          the recipient: the page came
 *        ERROR
 *    and, with -v, the log of the modem.
 *
 *    Usage: dmodem-hdxpeer [-v] dial|answer send|poll
 *        send: the caller sends the page (poll: the answerer sends it)
 */

#include <errno.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

#include <deque>
#include <vector>

#include "dm_types.h"
#include "dsplibs.h"
#include "modem_dp.h"
#include "v34.h"

using namespace dsp;

/* the modem core that the pumps link against: nothing registered, S
   registers and parameters 0, the bits all taken and given (the
   half-duplex modem takes its bits from its host) */
int modem_dp_register(enum DP_ID, struct dp_operations *) { return 0; }
/* (nothing to deregister) */
void modem_dp_deregister(enum DP_ID, struct dp_operations *) {}
/* an S register: 0 */
int modem_get_sreg(struct modem *, unsigned int) { return 0; }
/* a parameter set: 0 */
long modem_set_param(struct modem *, unsigned, int) { return 0; }
/* a parameter: 0 (none) */
intptr_t modem_get_param(struct modem *, unsigned) { return 0; }
/* the bits asked for: n */
int modem_get_bits(struct modem *, int, u8 *, int n) { return n; }
/* the bits given: n */
int modem_put_bits(struct modem *, int, u8 *, int n) { return n; }
/* no DTE */
int modem_send_to_tty(struct modem *, const char *, int n) { return n; }
/* (nothing from it) */
int modem_recv_from_tty(struct modem *, char *, int) { return 0; }

unsigned int dsplibs_debug_level = 0;

/* the modem's log (with -v) to standard error */
int dsplibs_debug_printf(const char *fmt, ...)
{
	va_list ap;
	fputs("cpp: ", stderr);
	va_start(ap, fmt);
	vfprintf(stderr, fmt, ap);
	va_end(ap);
	return 0;
}

enum { BLOCK = 160, PAGE_BITS = 20000, MSG_BITS = 400 };

/*
 * pattern - n bits of a pattern from seed (as the Go test's).
 */
static std::vector<u8> pattern(int n, unsigned seed)
{
	std::vector<u8> v;
	unsigned r = seed | 1;

	for (int i = 0; i < n; i++) {
		r = r * 1103515245u + 12345u;
		v.push_back((r >> 16) & 1);
	}
	return v;
}

/*
 * errors - the bits of a message in rx from bit from on (after the
 * first 0 there) that differ from want; -1 when not all of it is in.
 */
static int errors(const std::vector<u8> &rx, size_t from,
		  const std::vector<u8> &want)
{
	size_t i = from;

	while (i < rx.size() && rx[i])
		i++;
	if (i >= rx.size() || rx.size() - i - 1 < want.size())
		return -1;
	int e = 0;
	for (size_t k = 0; k < want.size(); k++)
		e += rx[i + 1 + k] != want[k];
	return e;
}

/* the host: what it sends on each channel, what it received */
struct Host {
	std::deque<s16> tx[2];
	std::vector<u8> rx[2];
	bool primary_end = false;
	int ups = 0, primary_up = 0, primary_down = 0;

	/* a message on channel k */
	void send(int k, const std::vector<u8> &bits)
	{
		tx[k].push_back(0);
		for (u8 b : bits)
			tx[k].push_back(b);
	}
	/* (V34HdxHost) */
	static s16 get_bit(void *ctx, s16 primary)
	{
		Host *h = static_cast<Host *>(ctx);
		if (h->tx[primary].empty())
			return primary && h->primary_end ? -1 : 1;
		s16 b = h->tx[primary].front();
		h->tx[primary].pop_front();
		return b;
	}
	/* (V34HdxHost) */
	static void put_bit(void *ctx, s16 primary, s16 bit)
	{
		static_cast<Host *>(ctx)->rx[primary].push_back(
			static_cast<u8>(bit));
	}
	/* (V34HdxHost) */
	static void event(void *ctx, s16 ev)
	{
		Host *h = static_cast<Host *>(ctx);
		switch (ev) {
		case V34HDX_CC_UP: h->ups++; break;
		case V34HDX_PRIMARY_UP:
			h->primary_up++;
			fprintf(stderr, "PRIMARY UP\n");
			break;
		case V34HDX_PRIMARY_DOWN:
			h->primary_down++;
			fprintf(stderr, "PRIMARY DOWN\n");
			break;
		}
	}
};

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
	fprintf(stderr, "usage: dmodem-hdxpeer [-v] dial|answer send|poll\n");
	exit(2);
}

int main(int argc, char **argv)
{
	int opt, verbose = 0;

	while ((opt = getopt(argc, argv, "v")) != -1) {
		if (opt == 'v')
			verbose = 1;
		else
			usage();
	}
	if (optind + 2 != argc)
		usage();
	s16 caller = !strcmp(argv[optind], "dial");
	s16 sending = !strcmp(argv[optind + 1], "send");
	if (verbose)
		dsplibs_debug_level = 4;
	Host host;
	V34HdxHost h = { &host, Host::get_bit, Host::put_bit, Host::event };
	V34Hdx *m = v34_hdx_create(nullptr, caller, sending, 8000, &h);
	if (!m) {
		fprintf(stderr, "hdxpeer: no modem\n");
		return 1;
	}
	/* the messages: ours, the remote's, the page */
	std::vector<u8> ours[2] = { pattern(MSG_BITS, caller ? 1 : 7),
				    pattern(MSG_BITS, caller ? 2 : 8) };
	std::vector<u8> theirs[2] = { pattern(MSG_BITS, caller ? 7 : 1),
				      pattern(MSG_BITS, caller ? 8 : 2) };
	std::vector<u8> page = pattern(PAGE_BITS, 11);
	size_t cc_from[2] = { 0, 0 }, page_from = 0;
	int ups = 0, cc_done[2] = { 0, 0 }, page_sent = 0, failed = 0;
	unsigned char in[BLOCK * 2], out[BLOCK * 2];
	s16 x[BLOCK], y[BLOCK];

	/* one block out for each block in, until the end of the input */
	while (read_full(0, in, sizeof in)) {
		for (int i = 0; i < BLOCK; i++)
			x[i] = (s16)(in[2 * i] | in[2 * i + 1] << 8);
		s16 r = failed ? DPSTAT_OK : v34_hdx_process(m, x, y, BLOCK);
		if (failed)
			memset(y, 0, sizeof y);
		if (r == DPSTAT_ERROR || r == DPSTAT_CHANGEDP) {
			fprintf(stderr, "ERROR\n");
			failed = 1;
			memset(y, 0, sizeof y);
		}
		for (int i = 0; i < BLOCK; i++) {
			out[2 * i] = (unsigned char)y[i];
			out[2 * i + 1] = (unsigned char)((u16)y[i] >> 8);
		}
		if (!write_full(1, out, sizeof out))
			break;
		/* the control channel up: our message */
		if (host.ups > ups && ups < 2) {
			fprintf(stderr, "UP %d %ld %d\n", host.ups,
				(long)v34_hdx_rate(m), (int)v34_hdx_source(m));
			cc_from[ups] = host.rx[0].size();
			host.send(0, ours[ups]);
			ups = host.ups;
		}
		/* the remote's messages */
		for (int k = 0; k < ups; k++) {
			int e = cc_done[k] ? -1 : errors(host.rx[0], cc_from[k],
							  theirs[k]);
			if (e >= 0) {
				cc_done[k] = 1;
				fprintf(stderr, "CC %d %d\n", k + 1, e);
			}
		}
		/* the source: the page once the remote's first message is in */
		if (v34_hdx_source(m) && cc_done[0] && !page_sent) {
			page_sent = 1;
			for (int i = 0; i < 64; i++)
				host.tx[1].push_back(1);
			host.send(1, page);
			host.primary_end = true;
			v34_hdx_primary(m);
		}
		/* the recipient: the page at the end of the primary channel */
		if (!v34_hdx_source(m) && host.primary_down && !page_sent) {
			page_sent = 1;
			int e = errors(host.rx[1], page_from, page);
			fprintf(stderr, "PAGE %d\n", e);
		}
	}
	v34_hdx_free(m);
	return 0;
}
