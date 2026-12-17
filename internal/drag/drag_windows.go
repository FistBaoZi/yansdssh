package drag

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ole32           = windows.NewLazySystemDLL("ole32.dll")
	oleInit         = ole32.NewProc("OleInitialize")
	oleUninit       = ole32.NewProc("OleUninitialize")
	doDragDrop      = ole32.NewProc("DoDragDrop")
	shell32         = windows.NewLazySystemDLL("shell32.dll")
	enumFormats     = shell32.NewProc("SHCreateStdEnumFmtEtc")
	kernel32        = windows.NewLazySystemDLL("kernel32.dll")
	globalAlloc     = kernel32.NewProc("GlobalAlloc")
	globalFree      = kernel32.NewProc("GlobalFree")
	globalLock      = kernel32.NewProc("GlobalLock")
	globalUnlock    = kernel32.NewProc("GlobalUnlock")
	memCopy         = kernel32.NewProc("RtlMoveMemory")
	user32          = windows.NewLazySystemDLL("user32.dll")
	keyState        = user32.NewProc("GetAsyncKeyState")
	attachInput     = user32.NewProc("AttachThreadInput")
	getCursorPos    = user32.NewProc("GetCursorPos")
	windowFromPoint = user32.NewProc("WindowFromPoint")
	getAncestor     = user32.NewProc("GetAncestor")
	busy            atomic.Bool
)

const (
	dropCopy       = 1
	dragDrop       = 0x40100
	dragCancel     = 0x40101
	dragDefault    = 0x40102
	eNoInterface   = 0x80004002
	eNotImpl       = 0x80004001
	ePointer       = 0x80004003
	eFail          = 0x80004005
	eOutOfMemory   = 0x8007000e
	dvFormat       = 0x80040064
	dvAspect       = 0x8004006b
	dvMedium       = 0x80040069
	oleUnsupported = 0x80040003
	cfHDrop        = 15
	tyHGlobal      = 1
	dvContent      = 1
	dataGet        = 1
	mkLeft         = 1
	vkLeft         = 1
)

var (
	iidUnknown = windows.GUID{Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidSource  = windows.GUID{Data1: 0x121, Data4: iidUnknown.Data4}
	iidData    = windows.GUID{Data1: 0x10e, Data4: iidUnknown.Data4}
)

// Start makes a copy available to the native Windows drop target. Success
// means the target accepted the handoff, not that Explorer finished copying.
// Call from a Wails binding while the primary mouse button is held.
func Start(ctx context.Context, name string, materialize func(string) error) (dropped bool, err error) {
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if !validName(name) || materialize == nil {
		return false, errors.New("此名称无法用作 Windows 文件名，请使用下载按钮另存为")
	}
	if !busy.CompareAndSwap(false, true) {
		return false, errors.New("请先完成当前拖拽")
	}
	defer busy.Store(false)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	h, _, _ := oleInit.Call(0)
	if int32(h) < 0 {
		return false, errors.New("无法初始化 Windows 拖拽，请使用下载按钮")
	}
	defer oleUninit.Call()

	// Wails invokes bound Go methods on worker goroutines. Share the window's
	// input queue only for the duration of the OLE drag, never with other apps.
	var pid uint32
	windowThread, _ := windows.GetWindowThreadProcessId(windows.GetForegroundWindow(), &pid)
	current := windows.GetCurrentThreadId()
	if pid == windows.GetCurrentProcessId() && windowThread != 0 && current != windowThread {
		if ok, _, _ := attachInput.Call(uintptr(current), uintptr(windowThread), 1); ok != 0 {
			defer attachInput.Call(uintptr(current), uintptr(windowThread), 0)
		}
	}
	if key, _, _ := keyState.Call(vkLeft); key&0x8000 == 0 {
		return false, nil
	}

	s := &stage{ctx: ctx, name: name, fetch: materialize}
	data := newObject(s, iidData, &dataTable[0])
	source := newObject(s, iidSource, &sourceTable[0])
	defer release(data)
	defer release(source)
	defer func() { s.cleanup(dropped) }()
	var effect uint32
	result, _, _ := doDragDrop.Call(uintptr(unsafe.Pointer(data)), uintptr(unsafe.Pointer(source)), dropCopy, uintptr(unsafe.Pointer(&effect)))
	// A target may retain the COM object. Do not allow it to initiate a new
	// transfer after the gesture ended or retain the application's closure.
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.fetch = nil
	if s.err != nil {
		return false, s.err
	}
	if uint32(result) == dragDrop && effect&dropCopy != 0 && s.path != "" {
		return true, nil
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if int32(result) < 0 {
		return false, errors.New("拖拽下载失败，请使用下载按钮")
	}
	return false, nil
}

func overOwnWindow() bool {
	var pt uint64
	if ok, _, _ := getCursorPos.Call(uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return false
	}
	var w uintptr
	if unsafe.Sizeof(uintptr(0)) == 8 {
		w, _, _ = windowFromPoint.Call(uintptr(pt))
	} else {
		w, _, _ = windowFromPoint.Call(uintptr(pt), uintptr(pt>>32))
	}
	root, _, _ := getAncestor.Call(w, 2) // GA_ROOT
	var pid uint32
	windows.GetWindowThreadProcessId(windows.HWND(root), &pid)
	return pid == windows.GetCurrentProcessId()
}

// COM retains only a pinned object and a static vtable. Keep Go closures and
// context behind the registry, out of the memory Windows may retain.
type object struct {
	table *uintptr
	iid   windows.GUID
	refs  atomic.Int32
}
type entry struct {
	pin   runtime.Pinner
	stage *stage
}

var live sync.Map

func newObject(s *stage, iid windows.GUID, table *uintptr) *object {
	o := &object{table: table, iid: iid}
	o.refs.Store(1)
	e := &entry{stage: s}
	e.pin.Pin(o)
	live.Store(o, e)
	return o
}

func query(o *object, id *windows.GUID, out **object) uintptr {
	if out == nil {
		return ePointer
	}
	*out = nil
	if id == nil {
		return ePointer
	}
	if *id != iidUnknown && *id != o.iid {
		return eNoInterface
	}
	*out = o
	addRef(o)
	return 0
}
func addRef(o *object) uintptr { return uintptr(o.refs.Add(1)) }
func release(o *object) uintptr {
	n := o.refs.Add(-1)
	if n == 0 {
		if e, ok := live.LoadAndDelete(o); ok {
			e.(*entry).pin.Unpin()
		}
	}
	return uintptr(n)
}

func continueDrag(o *object, escape, keys uintptr) uintptr {
	e, ok := live.Load(o)
	if !ok || escape != 0 || e.(*entry).stage.ctx.Err() != nil {
		return dragCancel
	}
	if keys&mkLeft == 0 {
		// Attaching input queues can briefly reset the worker's key state.
		// A button still physically down means this is not yet a drop.
		if key, _, _ := keyState.Call(vkLeft); key&0x8000 != 0 {
			return 0
		}
		if overOwnWindow() {
			return dragCancel
		}
		return dragDrop
	}
	return 0
}

func feedback(_ *object, _ uintptr) uintptr { return dragDefault }

type formatEtc struct {
	format       uint16
	targetDevice uintptr
	aspect       uint32
	index        int32
	medium       uint32
}
type stgMedium struct {
	medium uint32
	handle uintptr
	owner  uintptr
}

func hDropFormat() formatEtc {
	return formatEtc{format: cfHDrop, aspect: dvContent, index: -1, medium: tyHGlobal}
}

func queryData(_ *object, f *formatEtc) uintptr {
	if f == nil {
		return ePointer
	}
	if f.format != cfHDrop {
		return dvFormat
	}
	if f.aspect != dvContent {
		return dvAspect
	}
	if f.medium&tyHGlobal == 0 {
		return dvMedium
	}
	return 0
}

// DROPFILES followed by one fully qualified UTF-16 path and a second NUL.
// The receiver owns the movable HGLOBAL via ReleaseStgMedium.
func fileDrop(path string) (uintptr, error) {
	chars, err := windows.UTF16FromString(path)
	if err != nil {
		return 0, err
	}
	chars = append(chars, 0)
	header := [5]uint32{20, 0, 0, 0, 1}
	n := uintptr(len(chars)) * 2
	handle, _, err := globalAlloc.Call(0x42, 20+n) // GMEM_MOVEABLE | GMEM_ZEROINIT
	if handle == 0 {
		return 0, err
	}
	addr, _, err := globalLock.Call(handle)
	if addr == 0 {
		globalFree.Call(handle)
		return 0, err
	}
	memCopy.Call(addr, uintptr(unsafe.Pointer(&header[0])), 20)
	memCopy.Call(addr+20, uintptr(unsafe.Pointer(&chars[0])), n)
	globalUnlock.Call(handle)
	return handle, nil
}

func getData(o *object, f *formatEtc, m *stgMedium) (hr uintptr) {
	if m == nil {
		return ePointer
	}
	*m = stgMedium{}
	if h := queryData(o, f); h != 0 {
		return h
	}
	e, ok := live.Load(o)
	if !ok {
		return eFail
	}
	s := e.(*entry).stage
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return eFail
	}
	// A panic in a transfer callback must not unwind across the OLE ABI.
	defer func() {
		if recover() != nil {
			s.err = errors.New("拖拽下载过程中发生错误，请重试")
			hr = eFail
		}
	}()
	if s.ctx.Err() != nil {
		return eFail
	}
	if err := s.prepare(); err != nil {
		return eFail
	}
	handle, err := fileDrop(s.path)
	if err != nil {
		s.err = errors.New("Windows 无法分配拖拽所需内存")
		return eOutOfMemory
	}
	*m = stgMedium{medium: tyHGlobal, handle: handle}
	return 0
}

func formats(_ *object, mode uintptr, out *uintptr) uintptr {
	if out == nil {
		return ePointer
	}
	*out = 0
	if mode != dataGet || enumFormats.Find() != nil {
		return eNotImpl
	}
	f := hDropFormat()
	h, _, _ := enumFormats.Call(1, uintptr(unsafe.Pointer(&f)), uintptr(unsafe.Pointer(out)))
	return uintptr(uint32(h))
}

func unsupported3(_, _, _ uintptr) uintptr    { return eNotImpl }
func unsupported4(_, _, _, _ uintptr) uintptr { return eNotImpl }
func noAdvise5(_, _, _, _, _ uintptr) uintptr { return oleUnsupported }
func noAdvise2(_, _ uintptr) uintptr          { return oleUnsupported }
func canonical(_ *object, _ *formatEtc, out *formatEtc) uintptr {
	if out == nil {
		return ePointer
	}
	out.targetDevice = 0
	return 0x40130 // DATA_S_SAMEFORMATETC
}

var sourceTable = [...]uintptr{
	windows.NewCallback(query), windows.NewCallback(addRef), windows.NewCallback(release),
	windows.NewCallback(continueDrag), windows.NewCallback(feedback),
}
var dataTable = [...]uintptr{
	windows.NewCallback(query), windows.NewCallback(addRef), windows.NewCallback(release),
	windows.NewCallback(getData), windows.NewCallback(unsupported3), windows.NewCallback(queryData),
	windows.NewCallback(canonical), windows.NewCallback(unsupported4), windows.NewCallback(formats),
	windows.NewCallback(noAdvise5), windows.NewCallback(noAdvise2), windows.NewCallback(noAdvise2),
}
