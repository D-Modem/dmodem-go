// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

//go:build !race

package vwb

// raceOn tells that the tests run with the race detector, which makes
// the modem about 10 times slower.
const raceOn = false
