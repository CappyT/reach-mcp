// Package webimage downloads a picture that an Agent names by its URL.
package webimage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png" // registers the decoder
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"syscall"
	"time"

	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	maxBytes     = 10 << 20
	maxPixels    = 50_000_000
	maxRedirects = 3
	timeout      = 30 * time.Second
	jpegQuality  = 92
)

// Image is a picture as JPEG.
type Image struct {
	JPEG          []byte
	Width, Height int
}

var client = newClient(isPublic, nil)

// Fetch downloads the JPEG or PNG at rawURL and returns it as JPEG. It connects
// to public addresses only, because the URL comes from an Agent and the server
// can reach a private network.
func Fetch(ctx context.Context, rawURL string) (*Image, error) {
	return fetch(ctx, client, rawURL)
}

// newClient returns a client that connects only where allow permits. base, when
// not nil, gives the TLS settings.
func newClient(allow func(netip.Addr) bool, base *http.Transport) *http.Client {
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		// Control sees the address after the name lookup, so a name that points
		// at a private address is refused too.
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil {
				return err
			}
			if !allow(ap.Addr()) {
				return errPrivate
			}
			return nil
		},
	}
	tr := &http.Transport{DialContext: dialer.DialContext, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 10 * time.Second}
	if base != nil {
		tr.TLSClientConfig = base.TLSClientConfig
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects || r.URL.Scheme != "https" {
				return errors.New("too many redirects, or a redirect to plain http")
			}
			return nil
		},
	}
}

var errPrivate = errors.New("the address is not public")

var special = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2002::/16"),
}

func isPublic(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() {
		return false
	}
	for _, p := range special {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

func fetch(ctx context.Context, c *http.Client, rawURL string) (*Image, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return nil, tools.Invalid("an image url must be an https URL without user info")
	}
	refuse := func(reason string, err error) error {
		return &tools.Error{Code: tools.CodeInvalidArgument, Msg: fmt.Sprintf("the image on %s cannot be used: %s", u.Host, reason), Err: err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, refuse("bad url", err)
	}
	resp, err := c.Do(req)
	if errors.Is(err, errPrivate) {
		return nil, refuse(errPrivate.Error(), err)
	}
	if err != nil {
		return nil, refuse("the download failed", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, refuse(fmt.Sprintf("HTTP %d", resp.StatusCode), nil)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, refuse("the download failed", err)
	}
	if len(data) > maxBytes {
		return nil, refuse("it is larger than 10 MiB", nil)
	}
	size, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, refuse("it is no JPEG or PNG", err)
	}
	if size.Width*size.Height > maxPixels {
		return nil, refuse("it has more than 50 megapixels", nil)
	}
	if format != "jpeg" {
		if data, err = toJPEG(data); err != nil {
			return nil, refuse("it is damaged", err)
		}
	}
	return &Image{JPEG: data, Width: size.Width, Height: size.Height}, nil
}

// toJPEG converts a picture and puts its transparent parts on white.
func toJPEG(data []byte) ([]byte, error) {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	dst := image.NewRGBA(src.Bounds())
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), src, src.Bounds().Min, draw.Over)
	var out bytes.Buffer
	err = jpeg.Encode(&out, dst, &jpeg.Options{Quality: jpegQuality})
	return out.Bytes(), err
}
