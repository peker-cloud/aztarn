// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import "github.com/chromedp/chromedp"

func blur() chromedp.Action[chromedp.Void] {
	return chromedp.Evaluate[chromedp.Void]("document.activeElement.blur()")
}

func focusOn(css string) chromedp.Action[chromedp.Void] { return chromedp.Focus(chromedp.CSS(css)) }

func back() chromedp.Action[chromedp.Void] {
	return chromedp.Evaluate[chromedp.Void]("setTimeout(() => history.back())")
}

func clear(css string) chromedp.Action[chromedp.Void] { return chromedp.Clear(chromedp.CSS(css)) }
