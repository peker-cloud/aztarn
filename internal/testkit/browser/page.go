// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package browser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/log"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// within bounds each step of a page.
const within = 15 * time.Second

// Options are what the person in front of the page has.
type Options struct {
	Lang     string // of the browser, such as "es"; "en" when empty
	Dark     bool   // the theme of the operating system
	Width    int    // 1440 when 0
	Height   int    // 900 when 0
	Zone     string // IANA name; UTC when empty
	NoScript bool   // JavaScript is turned off
	Calm     bool   // prefers reduced motion
}

// Page is a tab in a browser profile of its own, without cookies of others.
// When the test ends, it fails for everything that a page must never do: a
// dialog, an uncaught error, an error in the console, something that the
// content policy refused, or a request to another host.
type Page struct {
	t      testing.TB
	ctx    context.Context
	script bool

	mu      sync.Mutex
	host    string // of the address that the test opened
	trouble []string
	allowed []string
}

// one browser serves the tests of a process; each page has its own profile
// inside. Main stops it.
var one struct {
	sync.Mutex
	ctx  context.Context
	stop context.CancelFunc
}

// Main runs the tests of a package that opens pages, and stops the browser.
func Main(m *testing.M) {
	code := m.Run()
	Stop()
	os.Exit(code)
}

// Stop ends the browser, if a page started it.
func Stop() {
	one.Lock()
	defer one.Unlock()
	if one.stop != nil {
		_ = chromedp.Cancel(one.ctx)
		one.stop()
		one.ctx, one.stop = nil, nil
	}
}

func start() (context.Context, error) {
	one.Lock()
	defer one.Unlock()
	if one.ctx != nil {
		return one.ctx, nil
	}
	chrome, err := Find()
	if err != nil {
		return nil, err
	}
	alloc, stopAlloc := chromedp.NewExecAllocator(context.Background(), append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(chrome))...)
	ctx, stop := chromedp.NewContext(alloc)
	if err := chromedp.Do(ctx); err != nil {
		stop()
		stopAlloc()
		return nil, fmt.Errorf("%s: %w", chrome, err)
	}
	one.ctx, one.stop = ctx, func() { stop(); stopAlloc() }
	return ctx, nil
}

// Open returns an empty page. Without a browser the test is skipped, or
// fails with STRICT=1.
func Open(t testing.TB, o Options) *Page {
	t.Helper()
	parent, err := start()
	if errors.Is(err, ErrNotFound) && os.Getenv("STRICT") != "1" {
		t.Skip(SkipReason)
	}
	if err != nil {
		t.Fatal(err)
	}
	p := &Page{t: t, script: !o.NoScript}
	ctx, cancel := chromedp.NewContext(parent, chromedp.WithNewBrowserContext(), chromedp.WithListener(p.see))
	p.ctx = ctx
	if err := chromedp.Do(ctx); err != nil { // the tab lives as long as this context
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, x := range p.trouble {
			t.Error("the page: " + x)
		}
	})
	if o.Lang == "" {
		o.Lang = "en"
	}
	if o.Zone == "" {
		o.Zone = "UTC"
	}
	if o.Width == 0 {
		o.Width = 1440
	}
	if o.Height == 0 {
		o.Height = 900
	}
	scheme, motion := "light", "no-preference"
	if o.Dark {
		scheme = "dark"
	}
	if o.Calm {
		motion = "reduce"
	}
	agent := Eval[string](p, `navigator.userAgent`)
	call(p, emulation.SetUserAgentOverride, emulation.SetUserAgentOverrideParams{UserAgent: agent, AcceptLanguage: o.Lang})
	call(p, emulation.SetTimezoneOverride, emulation.SetTimezoneOverrideParams{TimezoneID: o.Zone})
	call(p, emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{Width: int64(o.Width), Height: int64(o.Height), DeviceScaleFactor: 1})
	call(p, emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{Features: []*emulation.MediaFeature{
		{Name: "prefers-color-scheme", Value: scheme}, {Name: "prefers-reduced-motion", Value: motion},
	}})
	if o.NoScript {
		call(p, emulation.SetScriptExecutionDisabled, emulation.SetScriptExecutionDisabledParams{Value: true})
	}
	return p
}

// see receives every event of the tab.
func (p *Page) see(ev any) {
	switch e := ev.(type) {
	case *page.EventJavascriptDialogOpening:
		p.complain("opened a dialog: " + e.Message)
		go func() {
			_, _ = chromedp.Call(p.ctx, page.HandleJavaScriptDialog, page.HandleJavaScriptDialogParams{Accept: false})
		}()
	case *runtime.EventExceptionThrown:
		d := e.ExceptionDetails
		text := d.Text
		if d.Exception != nil {
			text += " " + d.Exception.Description
		}
		p.complain(fmt.Sprintf("uncaught error at %s:%d: %s", d.URL, d.LineNumber+1, text))
	case *runtime.EventConsoleAPICalled:
		if e.Type == "error" || e.Type == "assert" {
			var b strings.Builder
			for _, a := range e.Args {
				fmt.Fprintf(&b, " %s%s", a.Value, a.Description)
			}
			p.complain("console error:" + b.String())
		}
	case *log.EventEntryAdded:
		// An answer that is an error is of the test, not of the page.
		if e.Entry.Level == "error" && e.Entry.Source != "network" {
			p.complain(fmt.Sprintf("%s: %s", e.Entry.Source, e.Entry.Text))
		}
	case *network.EventRequestWillBeSent:
		u, err := url.Parse(e.Request.URL)
		if err != nil || u.Scheme == "data" || u.Scheme == "about" {
			return
		}
		p.mu.Lock()
		other := u.Host != p.host
		p.mu.Unlock()
		if other {
			p.complain("asked another host: " + e.Request.URL)
		}
	}
}

func (p *Page) complain(what string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, a := range p.allowed {
		if strings.Contains(what, a) {
			return
		}
	}
	p.trouble = append(p.trouble, what)
}

// Allow accepts what a test causes on purpose, by a part of its text.
func (p *Page) Allow(part string) {
	p.mu.Lock()
	p.allowed = append(p.allowed, part)
	p.mu.Unlock()
}

// Trouble returns what the page did wrong until now, and forgets it.
func (p *Page) Trouble() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.trouble
	p.trouble = nil
	return x
}

// Do runs steps in order.
func (p *Page) Do(steps ...chromedp.Action[chromedp.Void]) {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(p.ctx, within)
	defer cancel()
	if err := chromedp.Do(ctx, steps...); err != nil {
		p.t.Fatalf("%v\n%s", err, p.where())
	}
}

// Run runs an action and returns its value.
func Run[T any](p *Page, a chromedp.Action[T]) T {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(p.ctx, within)
	defer cancel()
	v, err := chromedp.Run(ctx, a)
	if err != nil {
		p.t.Fatalf("%v\n%s", err, p.where())
	}
	return v
}

// Eval returns the value of a JavaScript expression, or of its promise.
func Eval[T any](p *Page, js string) T {
	p.t.Helper()
	return Run(p, chromedp.Evaluate[T](js, chromedp.EvalAwaitPromise))
}

func (p *Page) where() string {
	ctx, cancel := context.WithTimeout(p.ctx, 2*time.Second)
	defer cancel()
	at, _ := chromedp.Run(ctx, chromedp.Location())
	text, _ := chromedp.Run(ctx, chromedp.Evaluate[string](`document.body ? document.body.innerText.slice(0, 1500) : ""`))
	return at + "\n" + text
}

// Go opens an address and waits until it is loaded.
func (p *Page) Go(address string) {
	p.t.Helper()
	if u, err := url.Parse(address); err == nil {
		p.mu.Lock()
		p.host = u.Host
		p.mu.Unlock()
	}
	p.Do(chromedp.Navigate(address))
}

// Click clicks the first element of a CSS selector once it is visible.
func (p *Page) Click(css string) {
	p.t.Helper()
	p.Do(chromedp.Click(chromedp.CSS(css), chromedp.NodeVisible))
}

// Follow clicks something that opens another page, and waits for it.
func (p *Page) Follow(css string) {
	p.t.Helper()
	Run(p, chromedp.WaitEvent(page.LoadEventFired, nil, chromedp.Click(chromedp.CSS(css), chromedp.NodeVisible)))
}

// Leave runs JavaScript that opens another page, and waits for it.
func (p *Page) Leave(js string) {
	p.t.Helper()
	Run(p, chromedp.WaitEvent(page.LoadEventFired, nil, chromedp.Evaluate[chromedp.Void](js)))
}

// Type writes text in a field with the keyboard.
func (p *Page) Type(css, text string) { p.t.Helper(); p.Do(chromedp.SendKeys(chromedp.CSS(css), text)) }

// Press presses keys, one after the other, as a keyboard does: a key that
// the page takes for itself types nothing. Keys such as Enter are in the
// package kb of chromedp.
func (p *Page) Press(keys string, modifiers ...chromedp.Modifier) {
	p.t.Helper()
	for _, r := range keys {
		events := kb.Encode(r)
		down := events[0]
		for _, m := range modifiers {
			down.Modifiers |= int64(m)
		}
		typed := down.Modifiers&^int64(chromedp.ModifierShift) == 0
		for _, e := range events[1:] {
			if e.Type == kb.KeyChar && typed {
				down.Type, down.Text, down.UnmodifiedText = kb.KeyDown, e.Text, e.UnmodifiedText
			}
		}
		call(p, input.DispatchKeyEvent, *down)
		up := events[len(events)-1]
		up.Modifiers = down.Modifiers
		call(p, input.DispatchKeyEvent, *up)
	}
}

// Text returns the visible text of the first element of a selector, once
// there is one. It finds it and reads it in one step, since a page that is
// updated can replace it between two.
func (p *Page) Text(css string) string {
	p.t.Helper()
	element := fmt.Sprintf("document.querySelector(%q)", css)
	for {
		p.Until(element)
		if text := Eval[*string](p, "(() => { const e = "+element+"; return e ? e.innerText ?? e.textContent : null; })()"); text != nil {
			return strings.TrimSpace(*text)
		}
	}
}

// Until waits for a JavaScript condition. It works without JavaScript in
// the page too.
func (p *Page) Until(js string) {
	p.t.Helper()
	for end := time.Now().Add(within); ; time.Sleep(20 * time.Millisecond) {
		ctx, cancel := context.WithTimeout(p.ctx, 5*time.Second)
		ok, err := chromedp.Run(ctx, chromedp.Evaluate[bool]("!!("+js+")"))
		cancel()
		if ok && err == nil {
			return
		}
		if time.Now().After(end) {
			p.t.Fatalf("never true: %s (%v)\n%s", js, err, p.where())
		}
	}
}

// URL returns the address of the page.
func (p *Page) URL() string { p.t.Helper(); return Run(p, chromedp.Location()) }

// Image returns what is seen, as PNG.
func (p *Page) Image() []byte {
	p.t.Helper()
	b, err := plain(Run(p, chromedp.CaptureScreenshot()))
	if err != nil {
		p.t.Fatal(err)
	}
	return b
}

// address is what tools/check and the git hooks look for in every file, as
// bytes and in the history too. Compressed pixels can look like one.
var address = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)

// plain compresses an image again, when its bytes look like an address.
func plain(b []byte) ([]byte, error) {
	if !address.Match(b) {
		return b, nil
	}
	im, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	for _, level := range []png.CompressionLevel{png.BestCompression, png.DefaultCompression, png.BestSpeed} {
		var out bytes.Buffer
		if err := (&png.Encoder{CompressionLevel: level}).Encode(&out, im); err != nil {
			return nil, err
		}
		if !address.Match(out.Bytes()) {
			return out.Bytes(), nil
		}
	}
	return nil, errors.New("browser: no way to compress the image without something like an address in it")
}

// Context is that of the tab, for what this package does not have.
func (p *Page) Context() context.Context { return p.ctx }

func call[P, R any](p *Page, cmd cdp.Command[P, R], params P) R {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(p.ctx, within)
	defer cancel()
	r, err := chromedp.Call(ctx, cmd, params)
	if err != nil {
		p.t.Fatal(err)
	}
	return r
}
