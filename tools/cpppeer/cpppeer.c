/*
 * SPDX-License-Identifier: AGPL-3.0-only
 * Copyright (C) 2026 D-Modem Authors
 *
 *    cpppeer.c - the C++ modem of D-Modem (libdmodem) on raw samples, so
 *                that a Go test can call it or answer it
 *
 *    The line: blocks of 160 samples (16 bit, little-endian, 8000 Hz).
 *    Each block that comes on standard input gives one block on standard
 *    output.  The modem ends at the end of standard input.
 *
 *    The DTE: file descriptor 3, a stream socket.  The modem reads the
 *    data to send from it and writes the received data to it.
 *
 *    Standard error: one line for each change of the call:
 *        CONNECT <modulation> <protocol> <compression> <tx> <rx>
 *        HANGUP
 *    and, with -v, the log of the modem.
 *
 *    The modem runs ATE0Q1 and the -i commands first (no echo, no result
 *    codes after them).  The DTE gets the echo of that one line, ended
 *    by a carriage return, then only the data of the call.
 *
 *    With -H ms, the modem hangs up ms after it is online (V.34 then
 *    ends the call with a cleardown).
 *
 *    With -a, the line is A-law (else mu-law).
 *
 *    Usage: dmodem-cpppeer [-v] [-a] [-i "AT commands"] [-H ms] dial|answer
 */

#include <errno.h>
#include <fcntl.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

#include "dmodem.h"

enum { BLOCK = 160, DTE_FD = 3 };

/* log: one line of the modem's log to standard error */
static void log_line(const char *line)
{
	size_t n = strlen(line);

	while (n && (line[n - 1] == '\n' || line[n - 1] == '\r'))
		n--;
	fprintf(stderr, "cpp: %.*s\n", (int)n, line);
}

/* read_full: reads n bytes from fd into buf.  Returns 0 at the end of
   the input (also in the middle of a block), 1 when buf is full */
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

/* write_full: writes the n bytes of buf to fd; 0 on an error */
static int write_full(int fd, const unsigned char *buf, size_t n)
{
	while (n) {
		ssize_t w = write(fd, buf, n);
		if (w < 0 && errno == EINTR)
			continue;
		if (w <= 0)
			return 0;
		buf += w;
		n -= (size_t)w;
	}
	return 1;
}

/* main: parses the options, makes the modem, then runs one block at a
   time until standard input ends */
int main(int argc, char **argv)
{
	const char *init = NULL, *role = NULL;
	int verbose = 0, alaw = 0;
	long hang_ms = 0;

	for (int i = 1; i < argc; i++) {
		if (!strcmp(argv[i], "-v"))
			verbose = 1;
		else if (!strcmp(argv[i], "-i") && i + 1 < argc)
			init = argv[++i];
		else if (!strcmp(argv[i], "-a"))
			alaw = 1;
		else if (!strcmp(argv[i], "-H") && i + 1 < argc)
			hang_ms = atol(argv[++i]);
		else
			role = argv[i];
	}
	if (!role || (strcmp(role, "dial") && strcmp(role, "answer"))) {
		fprintf(stderr, "usage: dmodem-cpppeer [-v] [-a] [-i AT] [-H ms] dial|answer\n");
		return 2;
	}
	if (fcntl(DTE_FD, F_SETFL, fcntl(DTE_FD, F_GETFL) | O_NONBLOCK) < 0) {
		perror("cpppeer: fd 3");
		return 2;
	}
	if (verbose) {
		dmodem_set_log(log_line);
		/* DMODEM_CPPPEER_DEBUG: a higher DSP log level */
		const char *lv = getenv("DMODEM_CPPPEER_DEBUG");
		dmodem_set_debug(lv ? atoi(lv) : 2);
	}
	if (dmodem_init() < 0) {
		fprintf(stderr, "cpppeer: dmodem_init failed\n");
		return 1;
	}

	struct dmodem_config cfg;
	memset(&cfg, 0, sizeof(cfg));
	cfg.name = "cpppeer";
	cfg.dte_fd = DTE_FD;
	cfg.law = alaw ? DMODEM_LAW_ALAW : DMODEM_LAW_ULAW;
	struct dmodem *d = dmodem_create(&cfg);
	if (!d) {
		fprintf(stderr, "cpppeer: dmodem_create failed\n");
		return 1;
	}
	/* the init commands before the call: after their echo, the DTE
	   gets only the data */
	char cmd[256];
	snprintf(cmd, sizeof(cmd), "ATE0Q1%s", init ? init : "");
	if (dmodem_command(d, cmd) < 0) {
		fprintf(stderr, "cpppeer: init command too long\n");
		return 2;
	}
	if (!strcmp(role, "dial"))
		dmodem_dial(d, "1");
	else
		dmodem_answer(d);

	unsigned char in[2 * BLOCK], out[2 * BLOCK];
	int16_t lin[BLOCK], lout[BLOCK];
	enum dmodem_link last = DMODEM_IDLE;
	int online = 0;
	long online_ms = 0;
	while (read_full(0, in, sizeof(in))) {
		/* -H: our hangup, once, that far into the call */
		if (online) {
			online_ms += 1000 * BLOCK / 8000;
			if (hang_ms > 0 && online_ms >= hang_ms) {
				dmodem_hangup(d);
				hang_ms = 0;
			}
		}
		for (int i = 0; i < BLOCK; i++)
			lin[i] = (int16_t)(in[2 * i] | in[2 * i + 1] << 8);
		dmodem_poll_dte(d);
		dmodem_process(d, lin, lout, BLOCK);
		for (int i = 0; i < BLOCK; i++) {
			out[2 * i] = (unsigned char)lout[i];
			out[2 * i + 1] = (unsigned char)((uint16_t)lout[i] >> 8);
		}
		if (!write_full(1, out, sizeof(out)))
			break;

		/* the changes of the call, for the test */
		struct dmodem_status st;
		dmodem_status(d, &st);
		if (st.link == last)
			continue;
		if (st.link == DMODEM_ONLINE && !online) {
			struct dmodem_connection c;
			dmodem_connection(d, &c);
			fprintf(stderr, "CONNECT %s %s %s %u %u\n",
				c.modulation, c.protocol, c.compression,
				(unsigned)st.tx_rate, (unsigned)st.rx_rate);
			online = 1;
		} else if (online && st.link != DMODEM_ONLINE) {
			fprintf(stderr, "HANGUP\n");
			online = 0;
		}
		last = st.link;
	}
	dmodem_destroy(d);
	return 0;
}
