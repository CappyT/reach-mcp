package webimage

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func serve(t *testing.T) (*httptest.Server, *http.Client) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/a.png", func(w http.ResponseWriter, _ *http.Request) { w.Write(pngBytes(t, 4, 3)) })
	mux.HandleFunc("/text", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "hello") })
	mux.HandleFunc("/large", func(w http.ResponseWriter, _ *http.Request) { w.Write(make([]byte, maxBytes+1)) })
	mux.HandleFunc("/moved", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/a.png", http.StatusFound) })
	mux.HandleFunc("/plain", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://example.test/a.png", http.StatusFound)
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	return srv, newClient(func(netip.Addr) bool { return true }, srv.Client().Transport.(*http.Transport))
}

func TestFetchConvertsAPNGToJPEGOnWhite(t *testing.T) {
	srv, c := serve(t)
	for _, path := range []string{"/a.png", "/moved"} {
		got, err := fetch(t.Context(), c, srv.URL+path)
		if err != nil {
			t.Fatal(err)
		}
		img, err := jpeg.Decode(bytes.NewReader(got.JPEG))
		if err != nil {
			t.Fatal(err)
		}
		if r, _, _, _ := img.At(1, 1).RGBA(); got.Width != 4 || got.Height != 3 || r>>8 < 250 {
			t.Errorf("%s = %dx%d with red %d, want 4x3 white", path, got.Width, got.Height, r>>8)
		}
	}
}

func TestFetchRefuses(t *testing.T) {
	srv, c := serve(t)
	for name, tc := range map[string]struct{ url, want string }{
		"plain http":             {"http://example.test/a.png", "https URL"},
		"user info":              {"https://u:p@example.test/a.png", "https URL"},
		"missing file":           {srv.URL + "/none", "HTTP 404"},
		"no image":               {srv.URL + "/text", "no JPEG or PNG"},
		"too large":              {srv.URL + "/large", "larger than 10 MiB"},
		"redirect to plain http": {srv.URL + "/plain", "download failed"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := fetch(t.Context(), c, tc.url)
			if err == nil || !strings.HasPrefix(err.Error(), "invalid_argument: ") || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want invalid_argument with %q", err, tc.want)
			}
		})
	}
	if _, err := Fetch(t.Context(), srv.URL+"/a.png"); err == nil || !strings.Contains(err.Error(), "not public") {
		t.Errorf("a loopback address gives %v", err)
	}
}

func TestIsPublic(t *testing.T) {
	for addr, want := range map[string]bool{
		"93.184.215.14": true, "2606:2800:21f::1": true,
		"127.0.0.1": false, "10.0.0.1": false, "192.168.1.1": false, "169.254.169.254": false, "100.64.0.1": false,
		"0.0.0.0": false, "::1": false, "fd00::1": false, "fe80::1": false, "::ffff:10.0.0.1": false, "64:ff9b::a00:1": false, "224.0.0.1": false,
	} {
		if got := isPublic(netip.MustParseAddr(addr)); got != want {
			t.Errorf("isPublic(%s) = %v", addr, got)
		}
	}
}
