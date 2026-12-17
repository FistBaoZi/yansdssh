package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// The exec channel only receives this fixed, read-only command. Read the size
// and the absolute filename as data on stdin. Never interpolate into shell text.
const prefixCommand = `sh -c '
LC_ALL=C
export LC_ALL
IFS= read -r size || exit 1
IFS= read -r file || exit 1
case "$size" in ""|*[!0-9]*) exit 1;; esac
case "$file" in /*) ;; *) exit 1;; esac
test -f "$file" && test ! -L "$file" || exit 1
head -c "$size" < "$file" | sha256sum
'`

type prefixReply struct {
	sum [sha256.Size]byte
	ok  bool
}

var checkingPrefix sync.Map

type prefixWriter struct{ buf bytes.Buffer }

func (w *prefixWriter) Write(p []byte) (int, error) {
	if w.buf.Len()+len(p) > 128 {
		return 0, errors.New("校验结果过长")
	}
	return w.buf.Write(p)
}

// PrefixSHA256 is an optimization, never a prerequisite for resumption.
// A restricted/SFTP-only server may reject the extra channel. Keep at most
// one slow channel per client and let callers fall back to SFTP on timeout.
func (c *Client) PrefixSHA256(parent context.Context, filename string, n int64) ([sha256.Size]byte, bool) {
	var empty [sha256.Size]byte
	if c.closed() || parent.Err() != nil || n <= 0 || !path.IsAbs(filename) || len(filename) > 4096 || !utf8.ValidString(filename) || strings.IndexFunc(filename, unicode.IsControl) >= 0 {
		return empty, false
	}
	if _, busy := checkingPrefix.LoadOrStore(c, struct{}{}); busy {
		return empty, false
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	done := make(chan prefixReply, 1)
	go func() {
		defer checkingPrefix.Delete(c)
		var reply prefixReply
		defer func() { done <- reply }()
		ch, err := c.conn.NewSession()
		if err != nil {
			return
		}
		stop := context.AfterFunc(ctx, func() { _ = ch.Close() })
		defer func() {
			if stop() {
				_ = ch.Close()
			}
		}()
		if ctx.Err() != nil {
			return
		}
		out := new(prefixWriter)
		ch.Stdout = out
		ch.Stderr = io.Discard
		ch.Stdin = strings.NewReader(strconv.FormatInt(n, 10) + "\n" + filename + "\n")
		if err := ch.Run(prefixCommand); err != nil || ctx.Err() != nil {
			return
		}
		reply.sum, reply.ok = parsePrefix(out.buf.String())
	}()
	select {
	case <-ctx.Done():
		return empty, false
	case <-c.done:
		return empty, false
	case r := <-done:
		return r.sum, r.ok
	}
}
func parsePrefix(raw string) ([sha256.Size]byte, bool) {
	var sum [sha256.Size]byte
	fields := strings.Fields(raw)
	if len(fields) != 2 || len(fields[0]) != 2*len(sum) || fields[1] != "-" {
		return sum, false
	}
	_, err := hex.Decode(sum[:], []byte(fields[0]))
	return sum, err == nil
}
