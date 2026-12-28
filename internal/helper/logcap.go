package helper

import (
	"io"
	"os"
	"sync"
)

// HelperLogMax is the size at which the managed Helper's helper.log
// starts again: the full one becomes helper.log.1 (replacing the one
// before), so the two together stay under about twice this. Without a
// cap the core's connection errors filled it to hundreds of megabytes.
var HelperLogMax int64 = 10 << 20

// cappedLog is an append-only log file that rotates at max bytes,
// keeping one old file (path + ".1"). Writes are whole lines from the log
// package, so no line is split between the two files.
type cappedLog struct {
	mu   sync.Mutex
	path string
	max  int64
	f    *os.File
	size int64
}

// openCappedLog opens path for appending. A file already over limit (from
// a Helper before the cap) is rotated now, keeping only its last
// limit bytes as the old file.
func openCappedLog(path string, limit int64) (*cappedLog, error) {
	c := &cappedLog{path: path, max: limit}
	if fi, err := os.Stat(path); err == nil && fi.Size() > limit {
		if err := keepTail(path, path+".1", limit); err != nil {
			return nil, err
		}
		if err := os.Truncate(path, 0); err != nil {
			return nil, err
		}
	}
	if err := c.open(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *cappedLog) open() error {
	f, err := os.OpenFile(c.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	c.f, c.size = f, fi.Size()
	return nil
}

func (c *cappedLog) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.size > 0 && c.size+int64(len(p)) > c.max {
		c.rotate()
	}
	n, err := c.f.Write(p)
	c.size += int64(n)
	return n, err
}

// rotate moves the full file aside and starts a new one. Should that
// fail, the file is emptied instead, so it still does not grow forever.
func (c *cappedLog) rotate() {
	c.f.Close()
	if err := os.Rename(c.path, c.path+".1"); err == nil {
		if err := c.open(); err == nil {
			return
		}
	}
	os.Truncate(c.path, 0)
	if err := c.open(); err != nil {
		// Nowhere to write: drop lines rather than fail the Helper.
		c.f, _ = os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	}
}

func (c *cappedLog) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.f.Close()
}

// keepTail writes the last n bytes of src to dst (replacing it), starting
// at a line.
func keepTail(src, dst string, n int64) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	off := max(fi.Size()-n, 0)
	if _, err := in.Seek(off, io.SeekStart); err != nil {
		return err
	}
	tail, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	if off > 0 {
		for i, b := range tail {
			if b == '\n' {
				tail = tail[i+1:]
				break
			}
		}
	}
	return os.WriteFile(dst, tail, 0o600)
}
