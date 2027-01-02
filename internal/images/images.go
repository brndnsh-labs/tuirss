// Package images downloads article images, gets them ready to draw, and caches
// them in memory and on disk.
package images

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	_ "golang.org/x/image/webp"
)

const (
	maxDownload = 15 << 20
	maxPixels   = 80_000_000 // a small file can claim to be an enormous image
	maxSide     = 65_535     // what JPEG allows
	retryAfter  = time.Minute
	checkWait   = 5 * time.Second // for asking whether a stored image changed
	userAgent   = "Mozilla/5.0 (X11; Linux x86_64) tuirss/0.1 (terminal RSS reader)"
)

// errFormat is for images that won't work however often they're fetched.
var errFormat = errors.New("can't show this image")

var errUnchanged = errors.New("the stored image is still current")

type State int

const (
	Missing State = iota // not loaded, or worth another try
	Ready
	Failed
)

// Info is an image's natural size in pixels.
type Info struct{ W, H int }

// Cache holds images that are ready to draw. It's safe for concurrent use.
//
// Sizes are remembered for as long as the cache lives, since articles are laid
// out with them. The pictures themselves take far more memory, so the ones that
// haven't been used for longest are dropped once they go over the limit, and
// loaded again when they're needed.
type Cache struct {
	Client *http.Client

	disk *Disk // may be nil
	max  int   // bytes
	now  func() time.Time

	mu      sync.Mutex
	entries map[string]*entry
	kept    map[string]bool
	size    int
	clock   int // counts uses, to tell which was longest ago
}

type entry struct {
	info     Info
	err      error
	failedAt time.Time

	pic   image.Image // nil if it was dropped
	shape shape       // what pic was made for
	data  []byte      // the downloaded file, unless it's on disk
	used  int

	checked bool // that it's current, if its server wants that
}

func (e *entry) size() int {
	n := len(e.data)
	switch p := e.pic.(type) {
	case *image.RGBA:
		n += len(p.Pix)
	case *image.Paletted:
		n += len(p.Pix)
	}
	return n
}

// NewCache returns a cache that keeps up to maxBytes of images in memory. disk
// may be nil.
func NewCache(maxBytes int, disk *Disk) *Cache {
	return &Cache{
		Client:  &http.Client{Timeout: 20 * time.Second},
		disk:    disk,
		max:     maxBytes,
		now:     time.Now,
		entries: map[string]*entry{},
	}
}

// Info reports an image's natural size, if it has been loaded.
func (c *Cache) Info(src string) (Info, State) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[src]
	switch {
	case !ok:
		return Info{}, Missing
	case e.err == nil:
		return e.info, Ready
	case !errors.Is(e.err, errFormat) && c.now().Sub(e.failedAt) >= retryAfter:
		return Info{}, Missing
	}
	return Info{}, Failed
}

// Picture returns an image ready to draw, and a key that changes whenever its
// pixels do. After a resize that's the old picture until Load is done with the
// new one, which looks better than nothing.
func (c *Cache) Picture(src string) (pic image.Image, key string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[src]
	if e == nil || e.pic == nil {
		return nil, "", false
	}
	return e.pic, fmt.Sprintf("%v %s", e.shape, src), true
}

// Has reports whether an image is ready to draw in box.
func (c *Cache) Has(src string, box Box) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[src]
	return e != nil && e.pic != nil && e.shape == box.shape(e.info)
}

// Keep marks the images that are on screen or about to be. They count as just
// used, and aren't dropped until the next call.
func (c *Cache) Keep(srcs []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.kept = make(map[string]bool, len(srcs))
	c.clock++
	for _, src := range srcs {
		c.kept[src] = true
		if e := c.entries[src]; e != nil {
			e.used = c.clock
		}
	}
}

// Load gets an image ready to draw in box, downloading it if it isn't cached.
// referer is sent because some sites refuse hotlinked images without one.
func (c *Cache) Load(ctx context.Context, src, referer string, box Box) error {
	var info Info
	var pic image.Image
	var err error
	data, onDisk, check := c.stored(src)
	if check != (validators{}) {
		// Once per run is enough. If the server can't be reached, or doesn't have
		// the image anymore, the stored one is better than nothing.
		checkCtx, cancel := context.WithTimeout(ctx, checkWait)
		if d, disk, err := c.fetch(checkCtx, src, referer, check); err == nil {
			data, onDisk = d, disk
		}
		cancel()
	}
	if data != nil {
		if info, pic, err = prepare(data, box); err != nil {
			c.disk.remove(src) // damaged: get it again
			data = nil
		}
	}
	if data == nil {
		if data, onDisk, err = c.fetch(ctx, src, referer, validators{}); err == nil {
			info, pic, err = prepare(data, box)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err() // not the image's fault
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[src]
	if e == nil {
		e = &entry{}
		c.entries[src] = e
	}
	c.size -= e.size()
	c.clock++
	e.used = c.clock
	if err != nil {
		*e = entry{err: err, failedAt: c.now(), used: e.used}
		return err
	}
	e.err, e.info, e.pic, e.shape, e.data, e.checked = nil, info, pic, box.shape(info), nil, true
	if !onDisk {
		e.data = data
	}
	c.size += e.size()
	c.evict()
	return nil
}

func (c *Cache) evict() {
	for c.size > c.max {
		var oldest *entry
		for src, e := range c.entries {
			if !c.kept[src] && e.size() > 0 && (oldest == nil || e.used < oldest.used) {
				oldest = e
			}
		}
		if oldest == nil {
			return
		}
		c.size -= oldest.size()
		oldest.pic, oldest.data = nil, nil
	}
}

// stored returns an image that was downloaded before, and whether it's on disk.
// With validators, the server has to be asked whether it's still current.
func (c *Cache) stored(src string) (data []byte, onDisk bool, check validators) {
	c.mu.Lock()
	checked := false
	if e := c.entries[src]; e != nil {
		data, checked = e.data, e.checked
	}
	c.mu.Unlock()
	if data != nil {
		return data, false, validators{}
	}
	data, check, onDisk = c.disk.get(src)
	if checked {
		check = validators{}
	}
	return data, onDisk, check
}

// fetch downloads an image, and stores it on disk if it can. have is for an
// image that's stored already: if that's still current, the error is
// errUnchanged.
func (c *Cache) fetch(ctx context.Context, src, referer string, have validators) (data []byte, onDisk bool, err error) {
	data, header, err := c.download(ctx, src, referer, have)
	if err != nil {
		return nil, false, err
	}
	// Check that it's an image first, and not an error page, say.
	if _, err := readInfo(data); err != nil {
		return nil, false, err
	}
	store, check := storage(header)
	if store && c.disk.put(src, data, check) {
		return data, true, nil
	}
	c.disk.remove(src) // a version from before
	return data, false, nil
}

func (c *Cache) download(ctx context.Context, src, referer string, have validators) ([]byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return nil, nil, err
	}
	if have.ETag != "" {
		req.Header.Set("If-None-Match", have.ETag)
	}
	if have.LastModified != "" {
		req.Header.Set("If-Modified-Since", have.LastModified)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "image/png,image/jpeg,image/gif,image/webp;q=0.9,*/*;q=0.1")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := c.Client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified && have != (validators{}) {
		return nil, nil, errUnchanged
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, nil, fmt.Errorf("image: %s", resp.Status)
	}
	tooLarge := fmt.Errorf("%w: over %d MB", errFormat, maxDownload>>20)
	if resp.ContentLength > maxDownload {
		return nil, nil, tooLarge // without downloading any of it
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxDownload+1))
	if err != nil {
		return nil, nil, err
	}
	if len(data) > maxDownload {
		return nil, nil, tooLarge
	}
	return data, resp.Header, nil
}

// storage reports whether an image may be stored, and with which validators if
// the server wants to be asked before it's used again. Some images change
// without changing address, like webcams and today's comic.
func storage(h http.Header) (store bool, check validators) {
	ask := false
	for _, d := range strings.Split(strings.ToLower(strings.Join(h.Values("Cache-Control"), ",")), ",") {
		switch strings.TrimSpace(d) {
		case "no-store":
			return false, validators{}
		case "no-cache", "max-age=0":
			ask = true
		}
	}
	if !ask {
		return true, validators{}
	}
	check = validators{ETag: h.Get("ETag"), LastModified: h.Get("Last-Modified")}
	return check != (validators{}), check
}

func readInfo(data []byte) (Info, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Info{}, fmt.Errorf("%w: %w", errFormat, err) // e.g. SVG, AVIF
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || max(cfg.Width, cfg.Height) > maxSide || cfg.Width > maxPixels/cfg.Height {
		return Info{}, fmt.Errorf("%w: it's %d×%d", errFormat, cfg.Width, cfg.Height)
	}
	return Info{cfg.Width, cfg.Height}, nil
}
