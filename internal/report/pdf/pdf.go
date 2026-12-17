// Package pdf prints the HTML report to PDF with headless Chrome (chromedp).
//
// The page is rendered offline: Chrome starts with every host name resolving
// to nothing, the document is injected into about:blank with
// Page.setDocumentContent (no URL is ever loaded), every request the page
// tries is failed through Fetch interception, and the HTML carries a CSP that
// forbids external resources. One render at a time, 60 s timeout.
package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// Limits.
const (
	Timeout     = 60 * time.Second
	MaxHTMLSize = 24 << 20  // 24 MiB of HTML
	MaxPDFSize  = 100 << 20 // 100 MiB of PDF
)

// ErrUnavailable means no Chrome/Chromium was found.
var ErrUnavailable = errors.New("no se encontró Chrome ni Chromium (definí CHROME_PATH)")

// ErrTooLarge means the input or output exceeds the limits.
var ErrTooLarge = errors.New("el informe es demasiado grande para generar el PDF")

// Renderer prints HTML to PDF. The zero value is not usable: use New.
type Renderer struct {
	path string
	sem  chan struct{}
}

// Options are the header and footer texts.
type Options struct {
	Header string // left of the running header, e.g. "RepoAtlas · acme"
}

var (
	once    sync.Once
	shared  *Renderer
	lookErr error
)

// Default returns the process-wide renderer (Chrome is looked up once).
func Default() (*Renderer, error) {
	once.Do(func() {
		p := FindChrome()
		if p == "" {
			lookErr = ErrUnavailable
			return
		}
		shared = New(p)
	})
	return shared, lookErr
}

// New builds a renderer for a Chrome binary.
func New(chromePath string) *Renderer {
	return &Renderer{path: chromePath, sem: make(chan struct{}, 1)}
}

// Path is the Chrome binary in use.
func (r *Renderer) Path() string { return r.path }

// FindChrome returns CHROME_PATH or the first Chrome/Chromium found.
func FindChrome() string {
	if p := os.Getenv("CHROME_PATH"); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
		return ""
	}
	var candidates []string
	if runtime.GOOS == "darwin" {
		candidates = append(candidates,
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
		)
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	for _, name := range []string{"chromium", "google-chrome", "google-chrome-stable", "chromium-browser", "chrome", "headless-shell"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

func ptr[T any](v T) *T { return &v }

// Render prints the HTML (A4, backgrounds, header and page numbers).
func (r *Renderer) Render(ctx context.Context, htmlDoc string, opt Options) ([]byte, error) {
	if r == nil || r.path == "" {
		return nil, ErrUnavailable
	}
	if len(htmlDoc) > MaxHTMLSize {
		return nil, ErrTooLarge
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	select {
	case r.sem <- struct{}{}:
		defer func() { <-r.sem }()
	case <-ctx.Done():
		return nil, fmt.Errorf("esperando otro PDF en curso: %w", ctx.Err())
	}

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(r.path),
		chromedp.Flag("headless", "new"),
		chromedp.DisableGPU,
		// Offline: no host name resolves, no proxy is consulted.
		chromedp.Flag("host-resolver-rules", "MAP * ~NOTFOUND"),
		chromedp.Flag("no-proxy-server", true),
		chromedp.Flag("disable-component-update", true),
		chromedp.Flag("disable-domain-reliability", true),
		chromedp.Flag("no-pings", true),
		// A loaded machine can take longer than the library's own limit to
		// start the browser: the time of the whole render is the only limit.
		chromedp.StartTimeout(0),
	)
	// Inside a container Chrome's sandbox needs user namespaces that the
	// default seccomp profile blocks; the image sets CHROME_NO_SANDBOX=true.
	if os.Getenv("CHROME_NO_SANDBOX") == "true" {
		opts = append(opts, chromedp.NoSandbox)
	}
	actx, acancel := chromedp.NewExecAllocator(ctx, opts...)
	defer acancel()
	cctx, ccancel := chromedp.NewContext(actx)
	defer ccancel()

	if err := chromedp.Do(cctx, chromedp.Navigate("about:blank")); err != nil {
		return nil, fmt.Errorf("no se pudo iniciar Chrome: %w", err)
	}
	// Fail every network request the page could try (images, fonts, links).
	paused := chromedp.Events(cctx, fetch.RequestPaused)
	go func() {
		for ev, err := range paused {
			if err != nil {
				return
			}
			_, _ = chromedp.Call(cctx, fetch.FailRequest, fetch.FailRequestParams{RequestID: ev.RequestID, ErrorReason: network.ErrorReasonBlockedByClient})
		}
	}()
	if _, err := chromedp.Call(cctx, fetch.Enable, fetch.EnableParams{Patterns: []*fetch.RequestPattern{{URLPattern: "*"}}}); err != nil {
		return nil, err
	}
	tree, err := chromedp.Call(cctx, page.GetFrameTree, cdp.Empty{})
	if err != nil {
		return nil, err
	}
	if _, err := chromedp.Call(cctx, page.SetDocumentContent, page.SetDocumentContentParams{FrameID: tree.FrameTree.Frame.ID, HTML: htmlDoc}); err != nil {
		return nil, err
	}
	buf, err := chromedp.Run(cctx, chromedp.PrintToPDF(
		chromedp.PDFPaper(chromedp.PaperA4),
		chromedp.PDFPrintBackground(),
		// Page size, margins, running header and page numbers come from the
		// report's CSS (@page margin boxes, Chrome ≥ 131): unlike Chrome's
		// header/footer templates they can be hidden on the cover and use the
		// report's fonts. Options.Header is the fallback for an HTML without them.
		chromedp.PDFPreferCSSPageSize(),
		func(p *page.PrintToPDFParams) {
			if opt.Header != "" && !strings.Contains(htmlDoc, "@top-left") {
				p.DisplayHeaderFooter = ptr(true)
				p.HeaderTemplate = `<div style="width:100%;font-family:Helvetica,Arial,sans-serif;font-size:7px;color:#8A93A2;padding:0 15mm">` + html.EscapeString(opt.Header) + `</div>`
				p.FooterTemplate = `<div style="width:100%;font-family:Helvetica,Arial,sans-serif;font-size:7px;color:#8A93A2;padding:0 15mm;text-align:right">Página <span class="pageNumber"></span> de <span class="totalPages"></span></div>`
			}
			p.GenerateDocumentOutline = ptr(true)
			p.GenerateTaggedPDF = ptr(true)
		},
	))
	if err != nil {
		return nil, fmt.Errorf("no se pudo imprimir el PDF: %w", err)
	}
	if len(buf) > MaxPDFSize {
		return nil, ErrTooLarge
	}
	if !bytes.HasPrefix(buf, []byte("%PDF")) {
		return nil, errors.New("chrome no devolvió un PDF")
	}
	return buf, nil
}
