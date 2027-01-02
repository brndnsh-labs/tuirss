package images

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	tmpPrefix   = ".download-"
	checkSuffix = ".check"            // see path
	maxUnused   = 30 * 24 * time.Hour // images that nobody looked at since are deleted
)

// validators are what a server gave to ask whether an image changed since.
type validators struct{ ETag, LastModified string }

// Disk keeps downloaded images in a directory, up to a size. The ones that
// haven't been used for longest make room for new ones, and go after a while in
// any case. A nil Disk keeps nothing.
type Disk struct {
	dir string
	max int64

	mu   sync.Mutex
	size int64 // as of the last trim, plus what was added since
	read bool  // whether size is known
}

func NewDisk(dir string, maxBytes int64) *Disk { return &Disk{dir: dir, max: maxBytes} }

// path names files after a hash, since addresses can be long and hold anything.
// With checkSuffix added, the image follows a line of JSON with its validators.
func (d *Disk) path(src string) string {
	sum := sha256.Sum256([]byte(src))
	return filepath.Join(d.dir, hex.EncodeToString(sum[:]))
}

// get returns a stored image. If there are validators, the server wants to be
// asked before it's used.
func (d *Disk) get(src string) (data []byte, check validators, ok bool) {
	if d == nil {
		return nil, check, false
	}
	path := d.path(src)
	data, err := os.ReadFile(path)
	if err != nil {
		path += checkSuffix
		if data, err = os.ReadFile(path); err != nil {
			return nil, check, false
		}
		head, rest, _ := bytes.Cut(data, []byte("\n"))
		if json.Unmarshal(head, &check) != nil || check == (validators{}) {
			_ = os.Remove(path) // damaged
			return nil, validators{}, false
		}
		data = rest
	}
	now := time.Now()
	_ = os.Chtimes(path, now, now) // the time it was last used
	return data, check, true
}

// put reports whether the image was stored. If it can't be, tuirss only has to
// download it again another time.
func (d *Disk) put(src string, data []byte, check validators) bool {
	if d == nil || int64(len(data)) > d.max {
		return false
	}
	path, other := d.path(src), d.path(src)+checkSuffix
	if check != (validators{}) {
		path, other = other, path
		head, err := json.Marshal(check)
		if err != nil {
			return false
		}
		data = slices.Concat(head, []byte("\n"), data)
	}
	if err := d.write(path, data); err != nil {
		slog.Warn("couldn't cache an image", "err", err)
		return false
	}
	_ = os.Remove(other) // in case the server changed its mind
	d.mu.Lock()
	d.size += int64(len(data))
	full := !d.read || d.size > d.max
	d.mu.Unlock()
	if full {
		if err := d.Trim(); err != nil {
			slog.Warn("couldn't trim the image cache", "err", err)
		}
	}
	return true
}

func (d *Disk) write(path string, data []byte) error {
	// What you read is your business: keep other users out.
	if err := os.MkdirAll(d.dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(d.dir, tmpPrefix+"*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (d *Disk) remove(src string) {
	if d != nil {
		_ = os.Remove(d.path(src))
		_ = os.Remove(d.path(src) + checkSuffix)
	}
}

// Trim deletes the images that haven't been used for maxUnused. If the rest don't
// fit, it goes on with the ones that weren't used for longest, leaving some room
// to spare so that it isn't needed again right away. With a maximum of 0 that's
// all of them.
func (d *Disk) Trim() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	entries, err := os.ReadDir(d.dir)
	if errors.Is(err, fs.ErrNotExist) {
		d.size, d.read = 0, true
		return nil
	}
	if err != nil {
		return err
	}
	type file struct {
		path string
		size int64
		used time.Time
	}
	var files []file
	var total int64
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		path := filepath.Join(d.dir, e.Name())
		if strings.HasPrefix(e.Name(), tmpPrefix) {
			if time.Since(info.ModTime()) > time.Hour {
				_ = os.Remove(path) // left behind by a crash
			}
			continue
		}
		if sum, err := hex.DecodeString(strings.TrimSuffix(e.Name(), checkSuffix)); err != nil || len(sum) != sha256.Size {
			continue // not one of ours
		}
		if time.Since(info.ModTime()) > maxUnused && os.Remove(path) == nil {
			continue
		}
		files = append(files, file{path, info.Size(), info.ModTime()})
		total += info.Size()
	}
	if total > d.max {
		slices.SortFunc(files, func(a, b file) int { return a.used.Compare(b.used) })
		for _, f := range files {
			if total <= d.max*9/10 {
				break
			}
			if err := os.Remove(f.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			total -= f.size
		}
	}
	d.size, d.read = total, true
	return nil
}
