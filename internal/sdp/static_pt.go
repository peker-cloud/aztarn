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

// staticNames is the encoding name of the static payload types of
// RFC 3551 tables 4 and 5.
var staticNames = map[uint8]string{
	0: "PCMU", 3: "GSM", 4: "G723", 5: "DVI4", 6: "DVI4", 7: "LPC", 8: "PCMA", 9: "G722",
	10: "L16", 11: "L16", 12: "QCELP", 13: "CN", 14: "MPA", 15: "G728", 16: "DVI4",
	17: "DVI4", 18: "G729", 25: "CelB", 26: "JPEG", 28: "nv", 31: "H261", 32: "MPV",
	33: "MP2T", 34: "H263",
}

// Encoding returns the encoding name of a payload type from a=rtpmap, else
// from the RFC 3551 static table, or an empty text when it is not known.
func (m *Media) Encoding(pt uint8) string {
	for _, r := range m.RTPMaps() {
		if r.PT == pt && len(r.Encoding) > 0 {
			return string(r.Encoding)
		}
	}
	return staticNames[pt]
}
