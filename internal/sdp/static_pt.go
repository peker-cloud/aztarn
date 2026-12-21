// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sdp

// staticRates is the clock rate of the static payload types of RFC 3551
// tables 4 and 5. G722 uses 8000 Hz by the RFC, although it samples at
// 16 kHz.
var staticRates = map[uint8]uint32{
	0: 8000, 3: 8000, 4: 8000, 5: 8000, 6: 16000, 7: 8000, 8: 8000, 9: 8000,
	10: 44100, 11: 44100, 12: 8000, 13: 8000, 14: 90000, 15: 8000, 16: 11025,
	17: 22050, 18: 8000, 25: 90000, 26: 90000, 28: 90000, 31: 90000, 32: 90000,
	33: 90000, 34: 90000,
}

// StaticClockRate returns the RFC 3551 clock rate of a static payload
// type.
func StaticClockRate(pt uint8) (uint32, bool) {
	r, ok := staticRates[pt]
	return r, ok
}
