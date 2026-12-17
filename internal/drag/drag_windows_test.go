package drag

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func tempCache(t *testing.T) {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	if !strings.EqualFold(os.TempDir(), tmp) {
		t.Fatal("temporary directory overrides not active")
	}
}

func TestDropWindowsPath(t *testing.T) {
	for _, name := range []string{"", ".", "..", "../file", "..\\file", "C:file", "X:\\file", "a/b", "a\\b", "bad:ads", "hello. ", "bad\x00file", "bad\u202eexe", "NUL", "com1.txt", "*", "a|b", strings.Repeat("a", 256)} {
		if validName(name) {
			t.Fatalf("allowed unsafe name %q", name)
		}
	}
	for _, name := range []string{"a.txt", "图片 📂", "目录.一", ".bashrc"} {
		if !validName(name) {
			t.Fatalf("rejected valid name %q", name)
		}
	}
}

func TestStageCleanup(t *testing.T) {
	tempCache(t)
	sentinel := errors.New("模拟写入错误")
	s := &stage{ctx: context.Background(), name: "测试", fetch: func(name string) error {
		if err := os.Mkdir(name, 0700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(name, "部分数据"), []byte("123"), 0600); err != nil {
			return err
		}
		return sentinel
	}}
	if err := s.prepare(); err != sentinel {
		t.Fatalf("expected writing error, got %v", err)
	}
	s.cleanup(false)
	if _, err := os.Stat(filepath.Dir(s.path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary data not removed: %v", err)
	}

	parent := filepath.Join(os.TempDir(), cacheDir)
	stale := filepath.Join(parent, "drop-"+rand.Text())
	fresh := filepath.Join(parent, "drop-"+rand.Text())
	unknown := filepath.Join(parent, "other")
	before := time.Now().Add(-2 * gracePeriod)
	for _, dir := range []string{stale, fresh, unknown} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if dir != fresh {
			if err := os.Chtimes(dir, before, before); err != nil {
				t.Fatal(err)
			}
		}
	}
	Cleanup()
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired stage not removed: %v", err)
	}
	for _, dir := range []string{fresh, unknown} {
		if _, err := os.Stat(dir); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDropCallbacks(t *testing.T) {
	tempCache(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if h, _, _ := oleInit.Call(0); int32(h) < 0 {
		t.Fatalf("OleInitialize = %08x", h)
	}
	defer oleUninit.Call()
	for _, p := range []*windows.LazyProc{doDragDrop, attachInput, keyState, enumFormats, getCursorPos, windowFromPoint, getAncestor, globalAlloc, globalFree, globalLock, globalUnlock, memCopy} {
		if err := p.Find(); err != nil {
			t.Fatal(err)
		}
	}

	for _, isDir := range []bool{false, true} {
		count := 0
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		s := &stage{ctx: ctx, name: "配置 文件📄", fetch: func(path string) error {
			count++
			if isDir {
				return os.Mkdir(path, 0700)
			}
			return os.WriteFile(path, []byte("数据"), 0600)
		}}
		defer s.cleanup(false)
		o := newObject(s, iidData, &dataTable[0])
		defer release(o)
		source := newObject(s, iidSource, &sourceTable[0])
		defer release(source)
		ptr := uintptr(unsafe.Pointer(o))
		var same *object
		hr, _, _ := syscall.SyscallN(dataTable[0], ptr, uintptr(unsafe.Pointer(&iidData)), uintptr(unsafe.Pointer(&same)))
		if hr != 0 || same != o || release(same) != 1 {
			t.Fatalf("QueryInterface = %08x", hr)
		}
		if hr := query(o, &iidSource, &same); hr != eNoInterface || same != nil {
			t.Fatalf("unexpected IID result %08x", hr)
		}
		var enum *struct{ Table *[7]uintptr }
		hr, _, _ = syscall.SyscallN(dataTable[8], ptr, dataGet, uintptr(unsafe.Pointer(&enum)))
		if hr != 0 || enum == nil {
			t.Fatalf("EnumFormatEtc = %08x", hr)
		}
		var f formatEtc
		var n uint32
		hr, _, _ = syscall.SyscallN(enum.Table[3], uintptr(unsafe.Pointer(enum)), 1, uintptr(unsafe.Pointer(&f)), uintptr(unsafe.Pointer(&n)))
		syscall.SyscallN(enum.Table[2], uintptr(unsafe.Pointer(enum)))
		if n != 1 || hr != 0 || f != hDropFormat() {
			t.Fatalf("IEnumFORMATETC.Next returned %d %v %08x", n, f, hr)
		}
		hr, _, _ = syscall.SyscallN(dataTable[5], ptr, uintptr(unsafe.Pointer(&f)))
		if hr != 0 || count != 0 {
			t.Fatalf("QueryGetData = %08x, materializations: %d", hr, count)
		}

		for range 2 {
			var m stgMedium
			hr, _, _ = syscall.SyscallN(dataTable[3], ptr, uintptr(unsafe.Pointer(&f)), uintptr(unsafe.Pointer(&m)))
			if hr != 0 || m.handle == 0 || m.medium != tyHGlobal || m.owner != 0 {
				t.Fatalf("GetData = %08x, medium = %+v, err = %v", hr, m, s.err)
			}
			queryFile := shell32.NewProc("DragQueryFileW")
			buf := make([]uint16, 32768)
			files, _, _ := queryFile.Call(m.handle, 0xffffffff, 0, 0)
			length, _, _ := queryFile.Call(m.handle, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
			ole32.NewProc("ReleaseStgMedium").Call(uintptr(unsafe.Pointer(&m)))
			if path := windows.UTF16ToString(buf); files != 1 || length == 0 || path != s.path || !filepath.IsAbs(path) || filepath.Base(path) != s.name {
				t.Fatalf("Windows returned %d paths, %q, expected %q", files, path, s.path)
			}
		}
		if count != 1 {
			t.Fatalf("fetched %d times", count)
		}
		if continueDrag(source, 0, mkLeft) != 0 || continueDrag(source, 1, mkLeft) != dragCancel {
			t.Fatal("unexpected drag state")
		}
		cancel()
		if continueDrag(source, 0, mkLeft) != dragCancel {
			t.Fatal("ignored cancellation")
		}
		var m stgMedium
		if hr := getData(o, &f, &m); hr != eFail || m.handle != 0 {
			t.Fatal("data returned after cancellation")
		}
	}
}
