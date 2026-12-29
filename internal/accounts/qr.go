// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"fmt"
	"strings"

	"rsc.io/qr"
)

// quiet is the margin that a QR code needs, in modules.
const quiet = 4

// QR returns the address of an enrolment as the path of an SVG image, and the
// side of the image in modules. The page draws it: nothing is asked outside.
func (e *Enrolment) QR() (path string, side int, err error) {
	c, err := qr.Encode(e.URL, qr.M)
	if err != nil {
		return "", 0, err
	}
	var b strings.Builder
	for y := range c.Size {
		for x := 0; x < c.Size; x++ {
			n := x
			for n < c.Size && c.Black(n, y) {
				n++
			}
			if n > x {
				fmt.Fprintf(&b, "M%d %dh%dv1h-%dz", x+quiet, y+quiet, n-x, n-x)
				x = n
			}
		}
	}
	return b.String(), c.Size + 2*quiet, nil
}
