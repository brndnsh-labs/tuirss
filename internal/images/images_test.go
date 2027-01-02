package images

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/image/draw"
)

var box = Box{MaxW: 400, MaxH: 1000, CellW: 10, CellH: 20}

func checker(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if (x/8+y/8)%2 == 0 {
				img.Set(x, y, color.RGBA{200, 30, 30, 255})
			} else {
				img.Set(x, y, color.RGBA{240, 240, 240, 255})
			}
		}
	}
	return img
}

func encode(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// server serves a 64×48 image for any path ending in .png, and counts requests.
func server(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	data := encode(t, checker(64, 48))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch {
		case r.URL.Path == "/hotlink.png" && r.Header.Get("Referer") != "https://blog.example/post":
			http.Error(w, "no hotlinking", http.StatusForbidden)
		case strings.HasPrefix(r.URL.Path, "/webcam"):
			w.Header().Set("Cache-Control", "private, No-Cache") // and no way to ask
			w.Write(data)
		case strings.HasSuffix(r.URL.Path, ".png"):
			w.Write(data)
		case r.URL.Path == "/logo.svg":
			w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestLoad(t *testing.T) {
	srv, hits := server(t)
	c := NewCache(1<<20, nil)
	ctx := context.Background()
	src := srv.URL + "/hotlink.png"

	if _, st := c.Info(src); st != Missing {
		t.Fatal("should start missing")
	}
	if err := c.Load(ctx, src, "https://blog.example/post", box); err != nil {
		t.Fatal(err)
	}
	if info, st := c.Info(src); st != Ready || info != (Info{64, 48}) {
		t.Fatalf("info = %+v %v", info, st)
	}
	// 64×48 takes 7×3 cells of 10×20.
	pic, key, ok := c.Picture(src)
	if !ok || pic.Bounds() != image.Rect(0, 0, 70, 60) {
		t.Fatalf("picture = %v, %v", pic.Bounds(), ok)
	}
	if pic.At(63, 47) != (color.RGBA{200, 30, 30, 255}) || pic.At(64, 47) != (color.RGBA{}) {
		t.Errorf("want the image, then transparent padding: %v %v", pic.At(63, 47), pic.At(64, 47))
	}

	// Another size is made from the same download, under another key.
	small := box
	small.MaxW = 32
	if !c.Has(src, box) || c.Has(src, small) {
		t.Error("it's only ready for the first box")
	}
	if err := c.Load(ctx, src, "", small); err != nil {
		t.Fatal(err)
	}
	if pic, k, _ := c.Picture(src); k == key || pic.Bounds().Dx() != 40 {
		t.Errorf("resized picture = %v, key %q", pic.Bounds(), k)
	}
	if hits.Load() != 1 {
		t.Errorf("%d requests, want 1", hits.Load())
	}
}

func TestFailures(t *testing.T) {
	srv, _ := server(t)
	c := NewCache(1<<20, nil)
	now := time.Now()
	c.now = func() time.Time { return now }
	for _, bad := range []string{"/logo.svg", "/missing.jpg"} {
		if err := c.Load(context.Background(), srv.URL+bad, "", box); err == nil {
			t.Errorf("%s should fail", bad)
		}
		if _, st := c.Info(srv.URL + bad); st != Failed {
			t.Errorf("%s state = %v", bad, st)
		}
		if _, _, ok := c.Picture(srv.URL + bad); ok {
			t.Error("a failed image has nothing to show")
		}
	}
	// The network may be back by now, but an SVG is still an SVG.
	now = now.Add(retryAfter)
	if _, st := c.Info(srv.URL + "/missing.jpg"); st != Missing {
		t.Error("a failed download should be tried again after a while")
	}
	if _, st := c.Info(srv.URL + "/logo.svg"); st != Failed {
		t.Error("a format that isn't supported shouldn't")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.Load(ctx, srv.URL+"/ok.png", "", box)
	if _, st := c.Info(srv.URL + "/ok.png"); st != Missing {
		t.Error("cancelling isn't a failure")
	}
}

func TestHugeImagesAreRefused(t *testing.T) {
	// Valid headers claiming 60000×60000 pixels, which would take 14 GB, and
	// 1×65536.
	for _, size := range [][]byte{{0, 0, 0xea, 0x60, 0, 0, 0xea, 0x60}, {0, 0, 0, 1, 0, 1, 0, 0}} {
		data := encode(t, image.NewGray(image.Rect(0, 0, 1, 1)))
		copy(data[16:24], size)
		crc := crc32.ChecksumIEEE(data[12:29]) // or that's what it's refused for
		binary.BigEndian.PutUint32(data[29:33], crc)
		if _, err := readInfo(data); err == nil || !strings.Contains(err.Error(), "×") {
			t.Errorf("%v: %v", size, err)
		}
	}
}

// Scaling in pieces shouldn't show.
func TestShrinkInPieces(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 900, 2400))
	for y := range 2400 {
		for x := range 900 {
			src.SetRGBA(x, y, color.RGBA{uint8(x / 4), uint8(y / 16), uint8((x*y/97)%200 + 20), 255})
		}
	}
	to := image.Rect(0, 0, 450, 1200) // 450×2400 is over scaleBuffer
	got, want := image.NewRGBA(to), image.NewRGBA(to)
	shrink(got, to, src)
	draw.CatmullRom.Scale(want, to, src, src.Bounds(), draw.Src, nil)
	for i := range got.Pix {
		if d := int(got.Pix[i]) - int(want.Pix[i]); max(d, -d) > 2 {
			t.Fatalf("byte %d is %d, want %d", i, got.Pix[i], want.Pix[i])
		}
	}
}

func TestSize(t *testing.T) {
	for _, tc := range []struct{ in, want Info }{
		{Info{800, 600}, Info{400, 300}},   // shrink to width
		{Info{100, 50}, Info{100, 50}},     // never enlarge
		{Info{400, 4000}, Info{100, 1000}}, // tall: shrink to height
		{Info{9000, 2}, Info{400, 1}},      // never nothing
	} {
		if w, h := box.Size(tc.in); (Info{w, h}) != tc.want {
			t.Errorf("Size(%v) = %d×%d, want %v", tc.in, w, h, tc.want)
		}
	}
}

func TestEviction(t *testing.T) {
	srv, hits := server(t)
	c := NewCache(40_000, nil) // room for two pictures of 70×60×4 bytes
	load := func(name string) {
		t.Helper()
		if err := c.Load(context.Background(), srv.URL+name, "", box); err != nil {
			t.Fatal(err)
		}
	}
	has := func(name string) bool { return c.Has(srv.URL+name, box) }
	load("/a.png")
	load("/b.png")
	c.Keep([]string{srv.URL + "/a.png"}) // it's on screen
	load("/c.png")
	if !has("/a.png") || has("/b.png") || !has("/c.png") {
		t.Errorf("have a %v, b %v, c %v: b should have made room", has("/a.png"), has("/b.png"), has("/c.png"))
	}
	if info, st := c.Info(srv.URL + "/b.png"); st != Ready || info.W != 64 {
		t.Error("its size is still needed to lay out the article")
	}
	load("/b.png")
	if !has("/b.png") || hits.Load() != 4 {
		t.Errorf("b should be downloaded again (%d requests)", hits.Load())
	}
	if c.size > c.max {
		t.Errorf("%d bytes, over the limit", c.size)
	}

	// Everything on screen stays, even if it's too much.
	all := []string{srv.URL + "/a.png", srv.URL + "/b.png", srv.URL + "/c.png"}
	c.Keep(all)
	load("/c.png")
	if !has("/a.png") || !has("/b.png") || !has("/c.png") {
		t.Error("dropped an image that's on screen")
	}
}

func TestDisk(t *testing.T) {
	srv, hits := server(t)
	dir := filepath.Join(t.TempDir(), "images")
	ctx := context.Background()
	for range 2 { // the second time as if tuirss was restarted
		c := NewCache(1<<20, NewDisk(dir, 1<<20))
		if err := c.Load(ctx, srv.URL+"/a.png", "", box); err != nil {
			t.Fatal(err)
		}
	}
	if hits.Load() != 1 {
		t.Errorf("%d requests, want 1", hits.Load())
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the directory should be private: %v %v", info.Mode(), err)
	}

	// Error pages and images that may change aren't stored.
	c := NewCache(1<<20, NewDisk(dir, 1<<20))
	c.Load(ctx, srv.URL+"/logo.svg", "", box)
	c.Load(ctx, srv.URL+"/webcam.png", "", box)
	if _, st := c.Info(srv.URL + "/webcam.png"); st != Ready {
		t.Error("an image that isn't stored still shows")
	}
	if files, _ := os.ReadDir(dir); len(files) != 1 {
		t.Errorf("%d files, want 1", len(files))
	}

	// A damaged file is replaced.
	d := NewDisk(dir, 1<<20)
	os.WriteFile(d.path(srv.URL+"/a.png"), []byte("oops"), 0o600)
	c = NewCache(1<<20, d)
	if err := c.Load(ctx, srv.URL+"/a.png", "", box); err != nil {
		t.Errorf("damaged file: %v", err)
	}
}

func TestDiskTrim(t *testing.T) {
	dir := t.TempDir()
	d := NewDisk(dir, 100)
	mine := filepath.Join(dir, "notes.txt")
	os.WriteFile(mine, make([]byte, 500), 0o600)
	old := filepath.Join(dir, tmpPrefix+"1")
	os.WriteFile(old, nil, 0o600)
	os.Chtimes(old, time.Now(), time.Now().Add(-2*time.Hour))
	for i, src := range []string{"a", "b", "c"} {
		d.put(src, make([]byte, 30), validators{})
		at := time.Now().Add(time.Duration(i-10) * time.Minute)
		os.Chtimes(d.path(src), at, at)
	}
	d.get("a") // now b is the one that hasn't been used for longest
	d.put("d", make([]byte, 30), validators{})
	for src, want := range map[string]bool{"a": true, "b": false, "c": true, "d": true} {
		if _, _, ok := d.get(src); ok != want {
			t.Errorf("%s stored = %v, want %v", src, ok, want)
		}
	}
	if d.put("huge", make([]byte, 101), validators{}) {
		t.Error("stored an image larger than the whole cache")
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("an abandoned download should be deleted")
	}

	// With a maximum of 0, everything goes, except files that aren't ours.
	if err := NewDisk(dir, 0).Trim(); err != nil {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(dir); len(files) != 1 || files[0].Name() != "notes.txt" {
		t.Errorf("left: %v", files)
	}
	if err := NewDisk(filepath.Join(dir, "nowhere"), 0).Trim(); err != nil {
		t.Errorf("no directory: %v", err)
	}
}

func TestUnusedImagesAreDeleted(t *testing.T) {
	d := NewDisk(t.TempDir(), 1<<20)
	d.put("old", []byte("x"), validators{})
	d.put("old, checked", []byte("x"), validators{ETag: "1"})
	d.put("recent", []byte("x"), validators{})
	for src, age := range map[string]time.Duration{"old": maxUnused + time.Hour, "recent": maxUnused - time.Hour} {
		at := time.Now().Add(-age)
		os.Chtimes(d.path(src), at, at)
	}
	at := time.Now().Add(-maxUnused - time.Hour)
	os.Chtimes(d.path("old, checked")+checkSuffix, at, at)
	if err := d.Trim(); err != nil {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(d.dir); len(files) != 1 || files[0].Name() != filepath.Base(d.path("recent")) {
		t.Errorf("left: %v", files)
	}
}

// Servers can want to be asked before a stored image is used. That shouldn't
// download it again unless it changed.
func TestChecksWhetherImagesChanged(t *testing.T) {
	old, changed := encode(t, checker(64, 48)), encode(t, checker(32, 32))
	var asked, sent atomic.Int32
	var answer http.HandlerFunc
	plain := func(tag string, data []byte) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			asked.Add(1)
			w.Header().Set("Cache-Control", "max-age=0, must-revalidate")
			w.Header().Set("ETag", tag)
			if r.Header.Get("If-None-Match") == tag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			sent.Add(1)
			w.Write(data)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { answer(w, r) }))
	defer srv.Close()
	dir := t.TempDir()
	small := box
	small.MaxW = 32

	for _, tc := range []struct {
		name        string
		answer      http.HandlerFunc
		want        Info
		asked, sent int32
	}{
		{"first time", plain(`"1"`, old), Info{64, 48}, 1, 1},
		{"unchanged", plain(`"1"`, old), Info{64, 48}, 1, 0},
		{"changed", plain(`"2"`, changed), Info{32, 32}, 1, 1},
		{"unchanged since", plain(`"2"`, changed), Info{32, 32}, 1, 0},
		{"the server is down", func(w http.ResponseWriter, r *http.Request) {
			asked.Add(1)
			http.Error(w, "oops", http.StatusBadGateway)
		}, Info{32, 32}, 1, 0},
		{"not an image", func(w http.ResponseWriter, r *http.Request) {
			asked.Add(1)
			w.Write([]byte("<html>Log in to the wifi"))
		}, Info{32, 32}, 1, 0},
		{"may not be stored anymore", func(w http.ResponseWriter, r *http.Request) {
			asked.Add(1)
			sent.Add(1)
			w.Header().Set("Cache-Control", "no-store")
			w.Write(old)
		}, Info{64, 48}, 1, 1},
		{"so it's gone", plain(`"1"`, old), Info{64, 48}, 1, 1},
	} {
		asked.Store(0)
		sent.Store(0)
		answer = tc.answer
		c := NewCache(1<<20, NewDisk(dir, 1<<20)) // as if tuirss was restarted
		src := srv.URL + "/comic.png"
		for _, b := range []Box{box, small} { // it's only asked once per run
			if err := c.Load(context.Background(), src, "", b); err != nil {
				t.Errorf("%s: %v", tc.name, err)
			}
		}
		if info, _ := c.Info(src); info != tc.want || asked.Load() != tc.asked || sent.Load() != tc.sent {
			t.Errorf("%s: got %v, asked %d times and downloaded %d; want %v, %d, %d",
				tc.name, info, asked.Load(), sent.Load(), tc.want, tc.asked, tc.sent)
		}
	}
}

func TestOversizedImagesArentDownloaded(t *testing.T) {
	var sent atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(maxDownload+1))
		chunk := make([]byte, 64<<10)
		for range maxDownload / len(chunk) {
			n, err := w.Write(chunk)
			sent.Add(int64(n))
			if err != nil {
				return
			}
		}
	}))
	c := NewCache(1<<20, nil)
	if err := c.Load(context.Background(), srv.URL+"/poster.png", "", box); !errors.Is(err, errFormat) {
		t.Errorf("err = %v", err)
	}
	srv.Close() // waits for the handler
	if n := sent.Load(); n > maxDownload/2 {
		t.Errorf("downloaded %d KB of it", n>>10) // some is always on its way
	}
}

func TestQuantize(t *testing.T) {
	// A few colors come out as they went in.
	p := quantize(checker(64, 48))
	if p == nil || len(p.Palette) != 2 || p.At(0, 0) != (color.RGBA{200, 30, 30, 255}) || p.At(8, 0) != (color.RGBA{240, 240, 240, 255}) {
		t.Fatalf("palette = %v", p.Palette)
	}

	// Many are reduced to ones close by, leaving room for transparency.
	img := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for y := range 256 {
		for x := range 255 { // the last column stays transparent
			img.SetRGBA(x, y, color.RGBA{uint8(x), uint8(y), uint8((x + y) / 2), 255})
		}
	}
	p = quantize(img)
	if len(p.Palette) != sixelColors+1 {
		t.Errorf("%d colors", len(p.Palette))
	}
	if p.At(255, 9) != (color.RGBA{}) {
		t.Errorf("transparent pixel = %v", p.At(255, 9))
	}
	for y := range 256 {
		for x := range 255 {
			got, want := p.At(x, y).(color.RGBA), img.RGBAAt(x, y)
			for _, d := range []int{int(got.R) - int(want.R), int(got.G) - int(want.G), int(got.B) - int(want.B)} {
				if max(d, -d) > 20 {
					t.Fatalf("(%d,%d) = %v, want about %v", x, y, got, want)
				}
			}
		}
	}

	if p := quantize(image.NewRGBA(image.Rect(0, 0, 4, 4))); p == nil || p.At(0, 0) != (color.RGBA{}) {
		t.Error("an empty image should stay empty")
	}
	img.SetRGBA(3, 3, color.RGBA{10, 10, 10, 128})
	if quantize(img) != nil {
		t.Error("partly transparent images are blended when they're drawn")
	}
}
