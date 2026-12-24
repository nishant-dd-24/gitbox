package winsys

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

// This file is the little of COM that Gitbox needs to ask a program of
// the user's, Visual Studio, about itself: which programs have made an
// object of theirs known, and reading that object's properties and
// calling its methods by name (IDispatch).

var (
	ole32    = syscall.NewLazyDLL("ole32.dll")
	oleaut32 = syscall.NewLazyDLL("oleaut32.dll")

	procCoInitialize    = ole32.NewProc("CoInitializeEx")
	procCoUninitialize  = ole32.NewProc("CoUninitialize")
	procCoTaskMemFree   = ole32.NewProc("CoTaskMemFree")
	procRunningTable    = ole32.NewProc("GetRunningObjectTable")
	procCreateBindCtx   = ole32.NewProc("CreateBindCtx")
	procSysAllocString  = oleaut32.NewProc("SysAllocStringLen")
	procSysStringLen    = oleaut32.NewProc("SysStringLen")
	procSysFreeString   = oleaut32.NewProc("SysFreeString")
	procVariantClear    = oleaut32.NewProc("VariantClear")
	iidDispatch         = syscall.GUID{Data1: 0x00020400, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	errOtherKind        = errors.New("the program's answer is of another kind than expected")
	errStringTooLong    = errors.New("the program's answer is too long")
	errUnknownKindValue = errors.New("the program's answer is of a kind that Gitbox does not know")
)

// Result is a failure that a COM call reports.
type Result uint32

// Results that callers tell apart.
const (
	// The program is busy, or shows a dialog, and takes no calls now.
	ResultCallRejected Result = 0x80010001
	ResultRetryLater   Result = 0x8001010A
	// The object has no such property or method, or not now.
	ResultNoMember    Result = 0x80020003
	ResultUnknownName Result = 0x80020006
	ResultNotDone     Result = 0x80004001

	resultException   Result = 0x80020009
	resultChangedMode Result = 0x80010106
)

func (r Result) Error() string {
	return fmt.Sprintf("%s (0x%08X)", strings.TrimRight(syscall.Errno(r).Error(), ". \r\n"), uint32(r))
}

// Exception is a failure that the other program itself describes.
type Exception struct {
	Result Result
	Text   string
}

func (e *Exception) Error() string {
	if e.Text != "" {
		return e.Text
	}
	return e.Result.Error()
}

func (e *Exception) Unwrap() error { return e.Result }

func result(r uintptr) error {
	if int32(r) < 0 {
		return Result(uint32(r))
	}
	return nil
}

// comObject is any COM object: what it points to begins with a pointer
// to its table of functions.
type comObject struct{ table *[21]uintptr }

// Places in the tables of functions.
const (
	fnQueryInterface  = 0
	fnRelease         = 2
	fnGetIDsOfNames   = 5  // IDispatch
	fnInvoke          = 6  // IDispatch
	fnTableGetObject  = 6  // IRunningObjectTable
	fnTableEnumerate  = 9  // IRunningObjectTable
	fnNext            = 3  // IEnumMoniker
	fnMonikerFullName = 20 // IMoniker
)

// call calls one of the object's functions. As with syscall's own calls,
// what an argument points to must neither move nor be freed meanwhile.
//
//go:uintptrescapes
func (o *comObject) call(fn int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(o.table[fn], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return r
}

func (o *comObject) release() {
	if o != nil {
		o.call(fnRelease)
	}
}

// Object is an object of another program, used by the names of its
// properties and methods. It belongs to the goroutine that got it.
type Object comObject

func (o *Object) com() *comObject { return (*comObject)(o) }

// Release gives the object back.
func (o *Object) Release() {
	if o != nil {
		o.com().release()
	}
}

// Automation prepares the calling goroutine for Objects and keeps it on
// its thread until leave is called.
func Automation() (leave func(), err error) {
	runtime.LockOSThread()
	const multithreaded = 0
	r, _, _ := procCoInitialize.Call(0, multithreaded)
	if err := result(r); err != nil {
		runtime.UnlockOSThread()
		return nil, err
	}
	return func() {
		procCoUninitialize.Call()
		runtime.UnlockOSThread()
	}, nil
}

// RunningObject is the first object that a program has made known under a
// name that match accepts, and that name; without one it is nil. Windows
// shows only the names of programs of this user's that have no more
// rights than this process.
func RunningObject(match func(name string) bool) (*Object, string, error) {
	var table, ctx, enum *comObject
	r, _, _ := procRunningTable.Call(0, uintptr(unsafe.Pointer(&table)))
	if err := result(r); err != nil {
		return nil, "", err
	}
	defer table.release()
	r, _, _ = procCreateBindCtx.Call(0, uintptr(unsafe.Pointer(&ctx)))
	if err := result(r); err != nil {
		return nil, "", err
	}
	defer ctx.release()
	if err := result(table.call(fnTableEnumerate, uintptr(unsafe.Pointer(&enum)))); err != nil {
		return nil, "", err
	}
	defer enum.release()
	for {
		var m *comObject
		var n uint32
		if r := enum.call(fnNext, 1, uintptr(unsafe.Pointer(&m)), uintptr(unsafe.Pointer(&n))); r != 0 || n == 0 {
			return nil, "", result(r)
		}
		name := m.fullName(ctx)
		if !match(name) {
			m.release()
			continue
		}
		var known, o *comObject
		r := table.call(fnTableGetObject, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(&known)))
		m.release()
		if err := result(r); err != nil || known == nil {
			return nil, name, err // it ended meanwhile
		}
		r = known.call(fnQueryInterface, uintptr(unsafe.Pointer(&iidDispatch)), uintptr(unsafe.Pointer(&o)))
		known.release()
		if err := result(r); err != nil {
			return nil, name, err
		}
		return (*Object)(o), name, nil
	}
}

// fullName is a moniker's name, or "" when it says none.
func (o *comObject) fullName(ctx *comObject) string {
	var s *uint16
	if r := o.call(fnMonikerFullName, uintptr(unsafe.Pointer(ctx)), 0, uintptr(unsafe.Pointer(&s))); r != 0 || s == nil {
		return ""
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(s)))
	const longest = 4096
	n := 0
	for n < longest && *(*uint16)(unsafe.Add(unsafe.Pointer(s), 2*n)) != 0 {
		n++
	}
	return string(utf16.Decode(unsafe.Slice(s, n)))
}

// variant is a VARIANT of a 64-bit program.
type variant struct {
	kind  uint16
	_     [3]uint16
	value uint64
	_     uint64
}

// Kinds of variants.
const (
	vtEmpty    = 0
	vtNull     = 1
	vtI2       = 2
	vtI4       = 3
	vtBSTR     = 8
	vtDispatch = 9
	vtBool     = 11
	vtUI1      = 17
	vtUI2      = 18
	vtUI4      = 19
	vtI8       = 20
	vtInt      = 22
	vtUint     = 23
)

func (v *variant) clear() { procVariantClear.Call(uintptr(unsafe.Pointer(v))) }

// longestString is the most characters that a string answer may have.
const longestString = 32 << 20

// take turns a variant into nil, a bool, an int, a string or an *Object,
// and frees it.
func (v *variant) take() (any, error) {
	defer v.clear()
	switch v.kind {
	case vtEmpty, vtNull:
		return nil, nil
	case vtBool:
		return uint16(v.value) != 0, nil
	case vtI2:
		return int(int16(v.value)), nil
	case vtI4, vtInt:
		return int(int32(v.value)), nil
	case vtUI1:
		return int(uint8(v.value)), nil
	case vtUI2:
		return int(uint16(v.value)), nil
	case vtUI4, vtUint:
		return int(uint32(v.value)), nil
	case vtI8:
		return int(int64(v.value)), nil
	case vtBSTR:
		s := *(**uint16)(unsafe.Pointer(&v.value))
		return bstr(s)
	case vtDispatch:
		o := *(**Object)(unsafe.Pointer(&v.value))
		v.kind = vtEmpty // it is the caller's now
		if o == nil {
			return nil, nil
		}
		return o, nil
	}
	return nil, errUnknownKindValue
}

func bstr(s *uint16) (string, error) {
	if s == nil {
		return "", nil
	}
	n, _, _ := procSysStringLen.Call(uintptr(unsafe.Pointer(s)))
	if n > longestString {
		return "", errStringTooLong
	}
	return string(utf16.Decode(unsafe.Slice(s, int(n)))), nil
}

// set puts a string, an int, a bool or an *Object into the variant. The
// variant owns a string until it is cleared; an object stays the
// caller's.
func (v *variant) set(a any) error {
	switch a := a.(type) {
	case string:
		in := utf16.Encode([]rune(a))
		var first *uint16
		if len(in) > 0 {
			first = &in[0]
		}
		s, _, _ := procSysAllocString.Call(uintptr(unsafe.Pointer(first)), uintptr(len(in)))
		if s == 0 {
			return syscall.ENOMEM
		}
		v.kind, v.value = vtBSTR, uint64(s)
	case int:
		v.kind, v.value = vtI4, uint64(uint32(int32(a)))
	case bool:
		v.kind = vtBool
		if a {
			v.value = 0xFFFF
		}
	case *Object:
		v.kind, v.value = vtDispatch, uint64(uintptr(unsafe.Pointer(a)))
	default:
		return errUnknownKindValue
	}
	return nil
}

const (
	callMethod  = 1
	getProperty = 2
)

// Get reads a property. The answer is nil, a bool, an int, a string or an
// *Object, which the caller releases.
func (o *Object) Get(name string) (any, error) { return o.invoke(name, getProperty, nil) }

// Call calls a method, or reads a property that takes arguments: which of
// the two a name is differs from object to object, and callers in other
// languages do not tell them apart either. The answer is as with Get.
func (o *Object) Call(name string, args ...any) (any, error) {
	return o.invoke(name, callMethod|getProperty, args)
}

func (o *Object) invoke(name string, how uintptr, args []any) (any, error) {
	wide, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	var none syscall.GUID
	var id int32
	const anyLanguage = 0
	r := o.com().call(fnGetIDsOfNames, uintptr(unsafe.Pointer(&none)), uintptr(unsafe.Pointer(&wide)), 1, anyLanguage, uintptr(unsafe.Pointer(&id)))
	if err := result(r); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	in := make([]variant, len(args))
	defer func() {
		for i := range in {
			if in[i].kind == vtBSTR {
				in[i].clear()
			}
		}
	}()
	for i, a := range args {
		if err := in[len(args)-1-i].set(a); err != nil { // the last one goes first
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	params := struct {
		args         *variant
		named        *int32
		count, names uint32
	}{count: uint32(len(in))}
	if len(in) > 0 {
		params.args = &in[0]
	}
	var out variant
	var ex struct {
		code, _                   uint16
		source, description, help *uint16
		context                   uint32
		_, fill                   uintptr
		result                    int32
	}
	var wrong uint32
	r = o.com().call(fnInvoke, uintptr(id), uintptr(unsafe.Pointer(&none)), anyLanguage, how, uintptr(unsafe.Pointer(&params)),
		uintptr(unsafe.Pointer(&out)), uintptr(unsafe.Pointer(&ex)), uintptr(unsafe.Pointer(&wrong)))
	runtime.KeepAlive(args)
	if err := result(r); err != nil {
		if err == resultException {
			text, _ := bstr(ex.description)
			for _, s := range []*uint16{ex.source, ex.description, ex.help} {
				procSysFreeString.Call(uintptr(unsafe.Pointer(s)))
			}
			err = &Exception{Result: Result(uint32(ex.result)), Text: strings.TrimSpace(text)}
		}
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	a, err := out.take()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return a, nil
}

// Object is Call for a property or a method whose answer is an object.
// Without one it is nil.
func (o *Object) Object(name string, args ...any) (*Object, error) {
	return as[*Object](o.Call(name, args...))
}

// Text reads a property that is a string.
func (o *Object) Text(name string) (string, error) { return as[string](o.Get(name)) }

// Bool reads a property that is true or false.
func (o *Object) Bool(name string) (bool, error) { return as[bool](o.Get(name)) }

// Int reads a property that is a whole number.
func (o *Object) Int(name string) (int, error) { return as[int](o.Get(name)) }

// as is a as a T; no answer at all is T's zero value.
func as[T any](a any, err error) (T, error) {
	var none T
	if err != nil || a == nil {
		return none, err
	}
	t, ok := a.(T)
	if !ok {
		if o, is := a.(*Object); is {
			o.Release()
		}
		return none, errOtherKind
	}
	return t, nil
}
