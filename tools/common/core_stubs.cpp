/*
 * SPDX-License-Identifier: AGPL-3.0-only
 * Copyright (C) 2026 D-Modem Authors
 *
 *    core_stubs.cpp - the modem core and the DSP log for the peers that
 *                     run a pump without a modem (dmodem-hdxpeer and
 *                     dmodem-faxpeer): nothing registered, S registers
 *                     and parameters 0, the bits all taken and given
 *                     (a half-duplex modem takes its bits from its
 *                     host), and the log to standard error
 */

#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>

#include "dm_types.h"
#include "dsplibs.h"
#include "modem_dp.h"
#include "modem_param.h"

/* (nothing to register) */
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

/* the DSP's log (dsplibs_debug_level set) to standard error */
int dsplibs_debug_printf(const char *fmt, ...)
{
	va_list ap;
	fputs("cpp: ", stderr);
	va_start(ap, fmt);
	vfprintf(stderr, fmt, ap);
	va_end(ap);
	return 0;
}
