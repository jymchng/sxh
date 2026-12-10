// Package nouns implements the `$` namespaces of area 2 (docs/mods/
// sxh-plan.md §5): tool, command, config, fs, http, process, env,
// settings and vcs. Each registers itself with the mod host at init;
// the engine-backed ones (tool, command, config, settings, the engine
// side of vcs) reach the daemon through the Engine a daemon module
// binds (Bind).
//
// Mods run with the person's own access: no $.fs, $.http or $.process
// call ever asks for permission (live-captures §3). What restricts them
// is the hooks of other mods on each call's op event.
package nouns

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// ByteLimit is the 4 MiB bound on a file read, a request or response
// body, a process stream and a send.
const ByteLimit = 4 << 20

func init() {
	host.RegisterNoun(host.NounFunc{N: "fs", M: []host.Method{
		{Name: "read", Event: host.EventSame, Input: fsReadInput, Call: fsRead},
		{Name: "write", Event: host.EventSame, Input: fsWriteInput, Call: fsWrite},
		{Name: "remove", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			e := jsrt.NewObject("path", strArg(c, 0))
			if v, ok := jsrt.Field(c.Arg(1), "ifVersion"); ok {
				e.Set("ifVersion", v)
			}
			return e, nil
		}, Call: fsRemove},
		{Name: "rename", Event: host.EventSame, Input: fromTo, Call: fsRename},
		{Name: "copy", Event: host.EventSame, Input: fromTo, Call: fsCopy},
		{Name: "list", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			p, _ := c.Arg(0).(string)
			if p == "" {
				p = "."
			}
			return jsrt.NewObject("path", p), nil
		}, Call: fsList},
		{Name: "exists", Event: host.EventSame, Input: pathInput, Call: fsExists},
		{Name: "stat", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			r, _ := jsrt.Field(c.Arg(1), "resolve")
			return jsrt.NewObject("path", strArg(c, 0), "resolve", r == true), nil
		}, Call: fsStat},
		{Name: "ancestors", Event: host.EventSame, Input: ancestorsInput, Call: fsAncestors},
	}})
}

func strArg(c *host.Call, i int) string {
	s, _ := c.Arg(i).(string)
	return s
}

func pathInput(c *host.Call) (host.Value, error) {
	p, ok := c.Arg(0).(string)
	if !ok {
		return nil, errors.New("takes a path")
	}
	return jsrt.NewObject("path", p), nil
}

func fromTo(c *host.Call) (host.Value, error) {
	from, ok1 := c.Arg(0).(string)
	to, ok2 := c.Arg(1).(string)
	if !ok1 || !ok2 {
		return nil, errors.New("takes (from, to)")
	}
	return jsrt.NewObject("from", from, "to", to), nil
}

// cwdOf is the working directory a relative path resolves against: the
// session's.
func cwdOf(c *host.Call) string {
	if c.Session.Cwd != "" {
		return c.Session.Cwd
	}
	wd, _ := os.Getwd()
	return wd
}

// resolve makes a path absolute against the session's working
// directory; "~" is the home folder.
func resolve(c *host.Call, p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwdOf(c), p)
	}
	return filepath.Clean(p)
}

// failed is a call's rejection as Claude Code words it: "$.fs.stat(<path>)
// failed: ENOENT", the code last.
func failed(member, subject string, err error) error {
	return &host.Refusal{Reason: fmt.Sprintf("$.%s(%s) failed: %s", member, subject, errCode(err))}
}

// errCode is the errno name of a file system error.
func errCode(err error) string {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		if n := errnoNames[errno]; n != "" {
			return n
		}
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "ENOENT"
	case errors.Is(err, fs.ErrExist):
		return "EEXIST"
	case errors.Is(err, fs.ErrPermission):
		return "EACCES"
	}
	var c coded
	if errors.As(err, &c) {
		return c.code
	}
	return err.Error()
}

type coded struct{ code string }

func (c coded) Error() string { return c.code }

var errnoNames = map[syscall.Errno]string{
	syscall.ENOENT: "ENOENT", syscall.EEXIST: "EEXIST", syscall.EACCES: "EACCES", syscall.EPERM: "EPERM",
	syscall.EISDIR: "EISDIR", syscall.ENOTDIR: "ENOTDIR", syscall.ENOTEMPTY: "ENOTEMPTY", syscall.EXDEV: "EXDEV",
	syscall.EBUSY: "EBUSY", syscall.ELOOP: "ELOOP", syscall.ENOSPC: "ENOSPC", syscall.EROFS: "EROFS",
	syscall.EINVAL: "EINVAL", syscall.ENAMETOOLONG: "ENAMETOOLONG",
}

// --- versions and the per-name lock -----------------------------------

// nameLocks serialise conditional writes (and plain changes) of one name
// across every session of the daemon.
var nameLocks sync.Map // abs path -> *sync.Mutex

func lockName(p string) func() {
	v, _ := nameLocks.LoadOrStore(p, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// versionOf is a name's version: its modification time in microseconds
// (never 0); 0 when the name is absent.
func versionOf(p string) (float64, os.FileInfo, error) {
	fi, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil, nil
	}
	if err != nil {
		return 0, nil, err
	}
	return stamp(fi), fi, nil
}

func stamp(fi os.FileInfo) float64 {
	v := float64(fi.ModTime().UnixMicro())
	if v < 1 {
		v = 1
	}
	return v
}

// bumpPast dates a file ahead of prev when its clock is coarse, so a
// write that lands always answers a new version.
func bumpPast(p string, prev float64) float64 {
	fi, err := os.Lstat(p)
	if err != nil {
		return prev + 1
	}
	v := stamp(fi)
	if v > prev {
		return v
	}
	t := time.UnixMicro(int64(prev) + 1)
	_ = os.Chtimes(p, t, t)
	return prev + 1
}

func ifVersion(e host.Value) (float64, bool) {
	v, ok := jsrt.Field(e, "ifVersion")
	if !ok {
		return 0, false
	}
	f, ok := v.(float64)
	return f, ok
}

// --- read ---------------------------------------------------------------

func fsReadInput(c *host.Call) (host.Value, error) {
	p, ok := c.Arg(0).(string)
	if !ok {
		return nil, errors.New("takes a path")
	}
	opts := c.Arg(1)
	as := jsrt.StringField(opts, "as")
	if as == "" {
		as = "text"
	}
	if as != "text" && as != "bytes" {
		return nil, fmt.Errorf("as is \"text\" or \"bytes\", not %q", as)
	}
	e := jsrt.NewObject("path", p, "as", as)
	for _, k := range []string{"offset", "length"} {
		if v, ok := jsrt.Field(opts, k); ok {
			if f, isNum := v.(float64); !isNum || f < 0 || f != float64(int64(f)) {
				return nil, fmt.Errorf("%s is a whole number of bytes, at least 0", k)
			}
			e.Set(k, v)
		}
	}
	if l, ok := jsrt.Field(e, "length"); ok && l.(float64) > ByteLimit {
		return nil, fmt.Errorf("length is at most %d bytes", ByteLimit)
	}
	return e, nil
}

func fsRead(c *host.Call) (host.Value, error) {
	rel := jsrt.StringField(c.Input, "path")
	p := resolve(c, rel)
	b, err := readRange(p, c.Input)
	if err != nil {
		return nil, failed("fs.read", rel, err)
	}
	if jsrt.StringField(c.Input, "as") == "bytes" {
		return jsrt.NewObject("base64", base64.StdEncoding.EncodeToString(b)), nil
	}
	return toText(b), nil
}

// readRange reads a file, or the range { offset, length } of it, up to
// the 4 MiB bound.
func readRange(p string, e host.Value) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		return nil, coded{"EISDIR"}
	}
	off, hasOff := jsrt.Field(e, "offset")
	ln, hasLen := jsrt.Field(e, "length")
	if !hasOff && !hasLen {
		if fi.Size() > ByteLimit {
			return nil, coded{fmt.Sprintf("EFBIG: the file is over the %d-byte limit; read it in parts with { offset, length }", ByteLimit)}
		}
		b, err := io.ReadAll(io.LimitReader(f, ByteLimit+1))
		if err == nil && len(b) > ByteLimit {
			return nil, coded{fmt.Sprintf("EFBIG: the file is over the %d-byte limit; read it in parts with { offset, length }", ByteLimit)}
		}
		return b, err
	}
	o, _ := off.(float64)
	n := float64(ByteLimit)
	if hasLen {
		n, _ = ln.(float64)
	}
	if _, err := f.Seek(int64(o), io.SeekStart); err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(f, int64(n)))
}

// toText reads bytes as UTF-8, as TextDecoder does (bad bytes become
// U+FFFD).
func toText(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	return strings.ToValidUTF8(string(b), "�")
}

// --- write ----------------------------------------------------------------

func fsWriteInput(c *host.Call) (host.Value, error) {
	p, ok := c.Arg(0).(string)
	if !ok {
		return nil, errors.New("takes (path, data)")
	}
	e := jsrt.NewObject("path", p)
	switch d := c.Arg(1).(type) {
	case string:
		e.Set("text", d)
	default:
		b64 := jsrt.StringField(d, "base64")
		if _, has := jsrt.Field(d, "base64"); !has {
			return nil, errors.New("data is a text, or bytes as { base64 }")
		}
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, errors.New("base64 does not decode")
		}
		e.Set("text", toText(raw))
		e.Set("base64", b64)
	}
	if v, ok := jsrt.Field(c.Arg(2), "ifVersion"); ok {
		e.Set("ifVersion", v)
	}
	return e, nil
}

// content is what a write puts on disk: base64 when it still reads as
// text, else the text.
func content(e host.Value) ([]byte, error) {
	text := jsrt.StringField(e, "text")
	if b64, ok := jsrt.Field(e, "base64"); ok {
		s, _ := b64.(string)
		raw, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, errors.New("base64 does not decode")
		}
		if toText(raw) != text {
			return nil, errors.New("text and base64 no longer agree: a hook that changes the content passes text alone, or both")
		}
		return raw, nil
	}
	return []byte(text), nil
}

func fsWrite(c *host.Call) (host.Value, error) {
	rel := jsrt.StringField(c.Input, "path")
	p := resolve(c, rel)
	data, err := content(c.Input)
	if err != nil {
		return nil, err
	}
	if len(data) > ByteLimit {
		return nil, fmt.Errorf("the content is over the %d-byte limit", ByteLimit)
	}
	unlock := lockName(p)
	defer unlock()
	cur, fi, err := versionOf(p)
	if err != nil {
		return nil, failed("fs.write", rel, err)
	}
	if fi != nil && (fi.Mode()&os.ModeSymlink != 0 || fi.IsDir()) {
		code := "EISDIR"
		if fi.Mode()&os.ModeSymlink != 0 {
			code = "ELOOP"
		}
		return nil, failed("fs.write", rel, coded{code})
	}
	want, conditional := ifVersion(c.Input)
	if conditional && want != cur {
		return jsrt.NewObject("isSet", false, "version", cur), nil
	}
	if err := writeFile(p, data, conditional && want == 0); err != nil {
		return nil, failed("fs.write", rel, err)
	}
	v := bumpPast(p, cur)
	if conditional {
		return jsrt.NewObject("isSet", true, "version", v), nil
	}
	return jsrt.Undefined{}, nil
}

// writeFile writes data in place, creating the file (its owner's alone)
// and its folders as needed; exclusive creates only while absent.
func writeFile(p string, data []byte, exclusive bool) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	flag := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if exclusive {
		flag = os.O_WRONLY | os.O_CREATE | os.O_EXCL
	}
	f, err := os.OpenFile(p, flag|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// guard raises an op event beneath a call (fs.write of a name remove
// changes, fs.read of what copy takes) to be passed as it is: a deny, an
// answer in the host's place or a changed argument refuses the call.
func guard(c *host.Call, member, event string, e *jsrt.Object, answer host.Value) error {
	called := false
	want, _ := jsrt.ToJSON(e)
	r, err := c.Raise(host.Event{Name: event, Input: e, Core: func(_ context.Context, got host.Value) (host.Value, error) {
		called = true
		b, _ := jsrt.ToJSON(got)
		if !bytes.Equal(b, want) {
			return host.Deny("a hook changed the " + event + " beneath it"), nil
		}
		return host.Answer(answer), nil
	}})
	if err != nil {
		return err
	}
	if d, ok := jsrt.Field(r, "deny"); ok {
		return &host.Refusal{Reason: fmt.Sprintf("%s: $.%s: %v", c.Mod.Name, member, d)}
	}
	if !called {
		return &host.Refusal{Reason: fmt.Sprintf("%s: $.%s: a hook on %s answered in the host's place", c.Mod.Name, member, event)}
	}
	return nil
}

// --- remove, rename, copy --------------------------------------------------

func fsRemove(c *host.Call) (host.Value, error) {
	rel := jsrt.StringField(c.Input, "path")
	p := resolve(c, rel)
	if err := guard(c, "fs.remove", "fs.write", jsrt.NewObject("path", rel, "text", ""), jsrt.Undefined{}); err != nil {
		return nil, err
	}
	unlock := lockName(p)
	defer unlock()
	cur, fi, err := versionOf(p)
	if err != nil {
		return nil, failed("fs.remove", rel, err)
	}
	want, conditional := ifVersion(c.Input)
	if conditional && want != cur {
		return jsrt.NewObject("isDeleted", false, "version", cur), nil
	}
	if fi == nil {
		return nil, failed("fs.remove", rel, coded{"ENOENT"})
	}
	if err := os.Remove(p); err != nil {
		return nil, failed("fs.remove", rel, err)
	}
	if conditional {
		return jsrt.NewObject("isDeleted", true, "version", 0.0), nil
	}
	return jsrt.Undefined{}, nil
}

func regular(member, rel, p string) (os.FileInfo, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return nil, failed(member, rel, err)
	}
	if !fi.Mode().IsRegular() {
		code := "EISDIR"
		if fi.Mode()&os.ModeSymlink != 0 {
			code = "ELOOP"
		} else if !fi.IsDir() {
			code = "EINVAL"
		}
		return nil, failed(member, rel, coded{code})
	}
	return fi, nil
}

// copyGuards raises the reads of from and the writes of to, one per
// 4 MiB piece, as fs.copy does beneath its hooks.
func copyGuards(c *host.Call, member, from, to, pfrom string, size int64) error {
	f, err := os.Open(pfrom)
	if err != nil {
		return failed(member, from, err)
	}
	defer f.Close()
	buf := make([]byte, ByteLimit)
	for off := int64(0); off == 0 || off < size; off += ByteLimit {
		n, _ := io.ReadFull(f, buf)
		piece := buf[:n]
		re := jsrt.NewObject("path", from, "as", "text")
		we := jsrt.NewObject("path", to, "text", toText(piece))
		if off > 0 {
			re.Set("offset", float64(off))
			re.Set("length", float64(n))
		}
		if !utf8.Valid(piece) {
			we.Set("base64", base64.StdEncoding.EncodeToString(piece))
		}
		if err := guard(c, member, "fs.read", re, toText(piece)); err != nil {
			return err
		}
		if err := guard(c, member, "fs.write", we, jsrt.Undefined{}); err != nil {
			return err
		}
		if n < ByteLimit {
			break
		}
	}
	return nil
}

func fsRename(c *host.Call) (host.Value, error) {
	from, to := jsrt.StringField(c.Input, "from"), jsrt.StringField(c.Input, "to")
	pf, pt := resolve(c, from), resolve(c, to)
	fi, err := regular("fs.rename", from, pf)
	if err != nil {
		return nil, err
	}
	if err := guard(c, "fs.rename", "fs.write", jsrt.NewObject("path", from, "text", ""), jsrt.Undefined{}); err != nil {
		return nil, err
	}
	if err := copyGuards(c, "fs.rename", from, to, pf, fi.Size()); err != nil {
		return nil, err
	}
	if tf, err := os.Lstat(pt); err == nil && !tf.Mode().IsRegular() {
		return nil, failed("fs.rename", to, coded{"EISDIR"})
	}
	unlock := lockName(pf)
	defer unlock()
	if err := os.MkdirAll(filepath.Dir(pt), 0o700); err != nil {
		return nil, failed("fs.rename", to, err)
	}
	if err := os.Rename(pf, pt); err != nil {
		return nil, failed("fs.rename", from, err)
	}
	return jsrt.Undefined{}, nil
}

func fsCopy(c *host.Call) (host.Value, error) {
	from, to := jsrt.StringField(c.Input, "from"), jsrt.StringField(c.Input, "to")
	pf, pt := resolve(c, from), resolve(c, to)
	fi, err := regular("fs.copy", from, pf)
	if err != nil {
		return nil, err
	}
	if err := copyGuards(c, "fs.copy", from, to, pf, fi.Size()); err != nil {
		return nil, err
	}
	if tf, err := os.Lstat(pt); err == nil && !tf.Mode().IsRegular() {
		return nil, failed("fs.copy", to, coded{"EISDIR"})
	}
	unlock := lockName(pt)
	defer unlock()
	src, err := os.Open(pf)
	if err != nil {
		return nil, failed("fs.copy", from, err)
	}
	defer src.Close()
	if err := os.MkdirAll(filepath.Dir(pt), 0o700); err != nil {
		return nil, failed("fs.copy", to, err)
	}
	dst, err := os.OpenFile(pt, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, failed("fs.copy", to, err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return nil, failed("fs.copy", to, err)
	}
	if err := dst.Close(); err != nil {
		return nil, failed("fs.copy", to, err)
	}
	_ = os.Chtimes(pt, fi.ModTime(), fi.ModTime())
	return jsrt.Undefined{}, nil
}

// --- list, exists, stat -----------------------------------------------------

func kindOf(m os.FileMode) string {
	switch {
	case m.IsRegular():
		return "file"
	case m.IsDir():
		return "dir"
	}
	return "other"
}

func fsList(c *host.Call) (host.Value, error) {
	rel := jsrt.StringField(c.Input, "path")
	p := resolve(c, rel)
	ents, err := os.ReadDir(p)
	if err != nil {
		return nil, failed("fs.list", rel, err)
	}
	out := make([]any, 0, len(ents))
	for _, d := range ents {
		fi, err := d.Info()
		if err != nil {
			continue
		}
		m := fi.Mode()
		size, mt := 0.0, 0.0
		if m.IsRegular() {
			size, mt = float64(fi.Size()), float64(fi.ModTime().UnixMilli())
		}
		out = append(out, jsrt.NewObject("name", d.Name(), "kind", kindOf(m), "size", size, "mtimeMs", mt, "isLink", m&os.ModeSymlink != 0))
	}
	return out, nil
}

func fsExists(c *host.Call) (host.Value, error) {
	rel := jsrt.StringField(c.Input, "path")
	if strings.HasPrefix(rel, "//") || strings.HasPrefix(rel, `\\`) {
		return nil, failed("fs.exists", rel, coded{"a network location is never touched"})
	}
	_, err := os.Lstat(resolve(c, rel))
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return false, nil
	}
	if err != nil {
		return nil, failed("fs.exists", rel, err)
	}
	return true, nil
}

func fsStat(c *host.Call) (host.Value, error) {
	rel := jsrt.StringField(c.Input, "path")
	p := resolve(c, rel)
	lfi, err := os.Lstat(p)
	if err != nil {
		return nil, failed("fs.stat", rel, err)
	}
	isLink := lfi.Mode()&os.ModeSymlink != 0
	fi := lfi
	if isLink {
		if t, err := os.Stat(p); err == nil {
			fi = t
		}
	}
	out := jsrt.NewObject("kind", kindOf(fi.Mode()), "size", float64(fi.Size()), "mtimeMs", float64(fi.ModTime().UnixMilli()), "isLink", isLink)
	if !fi.Mode().IsRegular() {
		out.Set("size", 0.0)
	}
	if r, _ := jsrt.Field(c.Input, "resolve"); r == true {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			out.Set("realPath", real)
		}
	}
	out.Set("version", stamp(lfi))
	return out, nil
}

// --- ancestors --------------------------------------------------------------

func ancestorsInput(c *host.Call) (host.Value, error) {
	a := c.Arg(0)
	names, _ := jsrt.Field(a, "names")
	list, ok := names.([]any)
	if !ok || len(list) == 0 {
		return nil, errors.New("takes { names }, a list of .md file names")
	}
	for _, n := range list {
		s, _ := n.(string)
		if !strings.HasSuffix(s, ".md") || filepath.IsAbs(s) || strings.Contains("/"+filepath.ToSlash(s)+"/", "/../") {
			return nil, fmt.Errorf("%q is no relative .md file name", s)
		}
	}
	e := jsrt.NewObject("names", list)
	for _, k := range []string{"of", "below"} {
		if s := jsrt.StringField(a, k); s != "" {
			e.Set(k, s)
		}
	}
	return e, nil
}

func fsAncestors(c *host.Call) (host.Value, error) {
	names, _ := jsrt.Field(c.Input, "names")
	list, _ := names.([]any)
	start := cwdOf(c)
	stop := ""
	if of := jsrt.StringField(c.Input, "of"); of != "" {
		start = filepath.Dir(resolve(c, of))
	}
	if below := jsrt.StringField(c.Input, "below"); below != "" {
		stop = resolve(c, below)
	}
	var dirs []string
	for d := filepath.Clean(start); ; d = filepath.Dir(d) {
		dirs = append(dirs, d)
		if d == stop || filepath.Dir(d) == d {
			break
		}
	}
	if stop != "" && dirs[len(dirs)-1] != stop {
		return []any{}, nil // the file is not below that folder
	}
	out := []any{}
	for i := len(dirs) - 1; i >= 0; i-- {
		if stop != "" && dirs[i] == stop && jsrt.StringField(c.Input, "of") != "" && i == len(dirs)-1 && len(dirs) > 1 {
			continue // the walk between root and the file: below, not at
		}
		for _, n := range list {
			name, _ := n.(string)
			p := filepath.Join(dirs[i], name)
			b, err := os.ReadFile(p)
			if err != nil || len(b) > ByteLimit {
				continue
			}
			parts := []any{jsrt.NewObject("path", p, "content", toText(b))}
			text := toText(b)
			for _, inc := range includes(p, text, map[string]bool{p: true}, 0) {
				parts = append(parts, inc)
				text += "\n\n" + jsrt.StringField(inc, "content")
			}
			out = append(out, jsrt.NewObject("dir", dirs[i], "name", name, "content", text, "parts", parts))
		}
	}
	return out, nil
}

// includes follows a memory file's @path lines (outside code fences),
// five levels deep, as the engine reads CLAUDE.md.
func includes(file, text string, seen map[string]bool, depth int) []any {
	if depth >= 5 {
		return nil
	}
	var out []any
	fence := false
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fence = !fence
			continue
		}
		if fence {
			continue
		}
		for _, w := range strings.Fields(t) {
			if !strings.HasPrefix(w, "@") || len(w) < 2 {
				continue
			}
			ref := w[1:]
			switch {
			case strings.HasPrefix(ref, "~/"):
				home, _ := os.UserHomeDir()
				ref = filepath.Join(home, ref[2:])
			case !filepath.IsAbs(ref):
				ref = filepath.Join(filepath.Dir(file), ref)
			}
			ref = filepath.Clean(ref)
			if seen[ref] {
				continue
			}
			b, err := os.ReadFile(ref)
			if err != nil || len(b) > ByteLimit || !utf8.Valid(b) {
				continue
			}
			seen[ref] = true
			out = append(out, jsrt.NewObject("path", ref, "content", string(b)))
			out = append(out, includes(ref, string(b), seen, depth+1)...)
		}
	}
	return out
}

// fieldOf is a field's value, nil when absent.
func fieldOf(v host.Value, k string) host.Value {
	x, _ := jsrt.Field(v, k)
	return x
}
