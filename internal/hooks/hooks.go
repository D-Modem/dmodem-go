// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Package hooks has the switches of the parts of the port that are not
// complete. Only the tests set them.
package hooks

// V34 lets the V.34 pump offer V.34 in V.8. The start-up stops after
// phase 2 until the rest of it is ported.
var V34 bool
