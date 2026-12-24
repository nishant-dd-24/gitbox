package winsys

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

// This file starts a program as os/exec cannot: in an AppContainer, in a
// job from its first instruction, with a security descriptor of its own,
// and with no handle but those named (WINDOWS.md §6.1).

var (
	// Not one of the DLLs that always come from Windows' own folder.
	userenv = syscall.NewLazyDLL(SystemDirectory() + `\userenv.dll`)

	procCreateContainer    = userenv.NewProc("CreateAppContainerProfile")
	procContainerFolder    = userenv.NewProc("GetAppContainerFolderPath")
	procCreateMutex        = kernel32.NewProc("CreateMutexW")
	procReleaseMutex       = kernel32.NewProc("ReleaseMutex")
	procDeleteContainer    = userenv.NewProc("DeleteAppContainerProfile")
	procContainerSID       = userenv.NewProc("DeriveAppContainerSidFromAppContainerName")
	procFreeSID            = advapi32.NewProc("FreeSid")
	procSetEntries         = advapi32.NewProc("SetEntriesInAclW")
	procSetSecurityInfo    = advapi32.NewProc("SetSecurityInfo")
	procDuplicateToken     = advapi32.NewProc("DuplicateTokenEx")
	procSetObjectRights    = advapi32.NewProc("SetKernelObjectSecurity")
	procSetThreadToken     = advapi32.NewProc("SetThreadToken")
	procSetTokenInfo       = advapi32.NewProc("SetTokenInformation")
	procGetSDDacl          = advapi32.NewProc("GetSecurityDescriptorDacl")
	procCreateProcessAs    = advapi32.NewProc("CreateProcessAsUserW")
	procInitAttributeList  = kernel32.NewProc("InitializeProcThreadAttributeList")
	procUpdateAttribute    = kernel32.NewProc("UpdateProcThreadAttribute")
	procDeleteAttributeLst = kernel32.NewProc("DeleteProcThreadAttributeList")
)

// Access lists for a process, its threads and its token. Windows itself
// may do anything. The entry for the owner is needed, because an owner that
// no entry names may change the list (F-W8).
const (
	// NoRights: other programs of the same user can wait for its end and
	// nothing else.
	NoRights = "D:P(A;;GA;;;SY)(A;;0x100000;;;OW)"
	// CopyToken is for a token: it can be read and copied, not changed.
	// Windows' own code inside the process has to read it to look up a
	// name (F-W35). Others cannot get at it, as that takes a right to the
	// process.
	CopyToken = "D:P(A;;GA;;;SY)(A;;0x2000A;;;OW)"
	// OwnerOnly is about what Windows gives an ordinary process.
	OwnerOnly = "D:P(A;;GA;;;SY)(A;;GA;;;OW)"
)

// Container is an AppContainer: a program in it reaches no file and no
// other program of the user's, but for what Windows opens to all of them.
type Container struct{ sid *syscall.SID }

// OpenContainer returns the AppContainer called name, which it registers
// for this user the first time: Windows starts no program in one that is
// not registered. While one is being registered again, starting in it
// fails (F-W34), so that is done once, and one Gitbox waits for another.
func OpenContainer(name, description string) (*Container, error) {
	n, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	d, err := syscall.UTF16PtrFromString(description)
	if err != nil {
		return nil, err
	}
	c := &Container{}
	r, _, _ := procContainerSID.Call(uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(&c.sid)))
	if err := result(r); err != nil {
		return nil, err
	}
	defer oneAtATime(name)()
	if c.registered() {
		return c, nil
	}
	var again *syscall.SID
	r, _, _ = procCreateContainer.Call(uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(d)), 0, 0, uintptr(unsafe.Pointer(&again)))
	const already = Result(0x800700B7)
	if err := result(r); err != nil && err != already {
		c.Close()
		return nil, err
	}
	if again != nil {
		procFreeSID.Call(uintptr(unsafe.Pointer(again)))
	}
	return c, nil
}

func (c *Container) registered() bool {
	id, err := c.ID()
	if err != nil {
		return false
	}
	p, err := syscall.UTF16PtrFromString(id)
	if err != nil {
		return false
	}
	var folder uintptr
	if r, _, _ := procContainerFolder.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&folder))); result(r) != nil {
		return false
	}
	procCoTaskMemFree.Call(folder)
	return true
}

// oneAtATime lets one process of this user's after another do what name
// stands for, until the function it returns is called. It waits 10 seconds
// at most and then goes on.
func oneAtATime(name string) (done func()) {
	runtime.LockOSThread() // the mutex belongs to the thread
	me, _ := UserSID()
	p, err := syscall.UTF16PtrFromString(`Global\` + name + "." + me)
	if err != nil {
		return runtime.UnlockOSThread
	}
	m, _, _ := procCreateMutex.Call(0, 0, uintptr(unsafe.Pointer(p)))
	if m == 0 {
		return runtime.UnlockOSThread
	}
	const abandoned = 0x80
	s, _ := syscall.WaitForSingleObject(syscall.Handle(m), 10000)
	return func() {
		if s == syscall.WAIT_OBJECT_0 || s == abandoned {
			procReleaseMutex.Call(m)
		}
		syscall.CloseHandle(syscall.Handle(m))
		runtime.UnlockOSThread()
	}
}

// DeleteContainer takes back OpenContainer's registration.
func DeleteContainer(name string) error {
	n, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	r, _, _ := procDeleteContainer.Call(uintptr(unsafe.Pointer(n)))
	return result(r)
}

// ID is the container's SID in Windows' text form.
func (c *Container) ID() (string, error) { return c.sid.String() }

// everyContainer is the group that all AppContainers belong to. Windows
// lets it read what lies in "Program Files".
const everyContainer = "S-1-15-2-1"

// CanRun is whether a program in the container can be started from the
// file name, as far as the file's access list says.
func (c *Container) CanRun(name string) (bool, error) {
	h, err := openForRights(name, ReadControl)
	if err != nil {
		return false, err
	}
	defer syscall.CloseHandle(h)
	id, err := c.ID()
	if err != nil {
		return false, err
	}
	s, err := FileSecurity(h)
	switch {
	case errors.Is(err, errNoSecurityDescription):
		return true, nil
	case err != nil:
		return false, err
	}
	for _, g := range s.Grants {
		if (g.SID == id || g.SID == everyContainer) && g.Mask&(FileReadData|FileExecute) == FileReadData|FileExecute {
			return true, nil
		}
	}
	return s.Open, nil
}

// LetRun lets programs in this container, and no other, read and run the
// file name.
func (c *Container) LetRun(name string) error {
	h, err := openForRights(name, ReadControl|WriteDAC)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(h)
	var old, acl *aclHeader
	var sd syscall.Handle
	if r, _, _ := procGetSecurityInfo.Call(uintptr(h), seFileObject, daclInformation, 0, 0, uintptr(unsafe.Pointer(&old)), 0, uintptr(unsafe.Pointer(&sd))); r != 0 {
		return syscall.Errno(r)
	}
	defer syscall.LocalFree(sd)
	const readAndRun, grant = 0x1200A9, 1 // FILE_GENERIC_READ|FILE_GENERIC_EXECUTE, GRANT_ACCESS
	entry := struct {
		access, mode, inherit uint32
		several               uintptr
		how, form, kind       uint32 // 0: a SID
		sid                   *syscall.SID
	}{access: readAndRun, mode: grant, sid: c.sid}
	if r, _, _ := procSetEntries.Call(1, uintptr(unsafe.Pointer(&entry)), uintptr(unsafe.Pointer(old)), uintptr(unsafe.Pointer(&acl))); r != 0 {
		return syscall.Errno(r)
	}
	defer syscall.LocalFree(syscall.Handle(unsafe.Pointer(acl)))
	if r, _, _ := procSetSecurityInfo.Call(uintptr(h), seFileObject, daclInformation, 0, 0, uintptr(unsafe.Pointer(acl)), 0); r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

func openForRights(name string, access uint32) (syscall.Handle, error) {
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	return syscall.CreateFile(p, access, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_EXISTING, 0, 0)
}

// Close frees c; the registration stays.
func (c *Container) Close() { procFreeSID.Call(uintptr(unsafe.Pointer(c.sid))) }

// InternetClient is the capability of a container that may make
// connections to the internet, and take none.
const InternetClient = "S-1-15-3-1"

// OwnToken is a copy of this process's token for a process to be started
// with it. rights is the access list of what that process then creates
// without naming one.
func OwnToken(rights string) (syscall.Token, error) {
	me, err := syscall.GetCurrentProcess()
	if err != nil {
		return 0, err
	}
	var own, t syscall.Token
	if err := syscall.OpenProcessToken(me, syscall.TOKEN_DUPLICATE|syscall.TOKEN_QUERY|syscall.TOKEN_ASSIGN_PRIMARY, &own); err != nil {
		return 0, err
	}
	defer own.Close()
	sa, free, err := Attributes(OwnerOnly)
	if err != nil {
		return 0, err
	}
	defer free()
	const impersonation, primary = 2, 1 // SecurityImpersonation, TokenPrimary
	if r, _, e := procDuplicateToken.Call(uintptr(own), syscall.TOKEN_ALL_ACCESS, uintptr(unsafe.Pointer(sa)), impersonation, primary, uintptr(unsafe.Pointer(&t))); r == 0 {
		return 0, fmt.Errorf("DuplicateTokenEx: %w", e)
	}
	if err := setLater(t, rights); err != nil {
		t.Close()
		return 0, err
	}
	return t, nil
}

// setLater makes rights the access list of what the process with token t
// creates from now on without naming one.
func setLater(t syscall.Token, rights string) error {
	sa, free, err := Attributes(rights)
	if err != nil {
		return err
	}
	defer free()
	var present, defaulted uint32
	var acl uintptr
	if r, _, e := procGetSDDacl.Call(sa.SecurityDescriptor, uintptr(unsafe.Pointer(&present)), uintptr(unsafe.Pointer(&acl)), uintptr(unsafe.Pointer(&defaulted))); r == 0 || present == 0 {
		return fmt.Errorf("GetSecurityDescriptorDacl: %w", e)
	}
	const tokenDefaultDACL = 6
	if r, _, e := procSetTokenInfo.Call(uintptr(t), tokenDefaultDACL, uintptr(unsafe.Pointer(&acl)), unsafe.Sizeof(acl)); r == 0 {
		return fmt.Errorf("SetTokenInformation: %w", e)
	}
	return nil
}

// boxEntry is the entry that an access list needs besides the owner's if
// the process with token t is in a container: there both must allow it.
// Windows adds one to its own lists.
func boxEntry(t syscall.Token) (string, error) {
	const tokenAppContainer = 31
	b := make([]uintptr, 32) // a pointer, and the SID that it points to
	var n uint32
	if err := syscall.GetTokenInformation(t, tokenAppContainer, (*byte)(unsafe.Pointer(&b[0])), uint32(len(b))*uint32(unsafe.Sizeof(b[0])), &n); err != nil {
		return "", fmt.Errorf("the container of a token: %w", err)
	}
	sid := *(**syscall.SID)(unsafe.Pointer(&b[0]))
	if sid == nil {
		return "", nil
	}
	id, err := sid.String()
	runtime.KeepAlive(b)
	return "(A;;GA;;;" + id + ")", err
}

// WithLaterRights runs do on a thread whose own access list for what it
// creates is rights, while the rest of the process keeps its list.
func WithLaterRights(rights string, do func() error) error {
	me, err := syscall.GetCurrentProcess()
	if err != nil {
		return err
	}
	var own, t syscall.Token
	if err := syscall.OpenProcessToken(me, syscall.TOKEN_DUPLICATE|syscall.TOKEN_QUERY, &own); err != nil {
		return fmt.Errorf("own token: %w", err)
	}
	defer own.Close()
	box, err := boxEntry(own)
	if err != nil {
		return err
	}
	sa, free, err := Attributes(rights + box) // the thread opens it itself
	if err != nil {
		return err
	}
	defer free()
	const asAnother, forThread = 2, 2 // SecurityImpersonation, TokenImpersonation
	const adjustDefault = 0x80
	if r, _, e := procDuplicateToken.Call(uintptr(own), syscall.TOKEN_QUERY|syscall.TOKEN_IMPERSONATE|adjustDefault, uintptr(unsafe.Pointer(sa)), asAnother, forThread, uintptr(unsafe.Pointer(&t))); r == 0 {
		return fmt.Errorf("DuplicateTokenEx: %w", e)
	}
	defer t.Close()
	if err := setLater(t, rights+box); err != nil {
		return err
	}
	runtime.LockOSThread() // Go starts no thread from a locked one
	defer runtime.UnlockOSThread()
	if r, _, e := procSetThreadToken.Call(0, uintptr(t)); r == 0 {
		return fmt.Errorf("SetThreadToken: %w", e)
	}
	defer func() {
		if r, _, _ := procSetThreadToken.Call(0, 0); r == 0 {
			runtime.LockOSThread() // for good: the thread ends with its goroutine
		}
	}()
	return do()
}

// protect sets the access lists of a process that has not run yet, but for
// those it was made with.
func (p *Program) protect(process syscall.Handle) error {
	const adjustDefault = 0x80
	var t syscall.Token
	if err := syscall.OpenProcessToken(process, syscall.TOKEN_QUERY|adjustDefault|WriteDAC, &t); err != nil {
		return fmt.Errorf("its token: %w", err)
	}
	defer t.Close()
	box, err := boxEntry(t)
	if err != nil {
		return err
	}
	if p.LaterRights != "" {
		if err := setLater(t, p.LaterRights+box); err != nil {
			return err
		}
	}
	if p.TokenRights != "" {
		sa, free, err := Attributes(p.TokenRights + box)
		if err != nil {
			return err
		}
		defer free()
		if r, _, e := procSetObjectRights.Call(uintptr(t), daclInformation, sa.SecurityDescriptor); r == 0 {
			return fmt.Errorf("SetKernelObjectSecurity: %w", e)
		}
	}
	return nil
}

// Pipe makes a pipe between this process and one that it is about to
// start: reads says that the other reads from it. Only the other's end can
// be inherited; close it here once the other runs.
func Pipe(reads bool) (mine *os.File, other syscall.Handle, err error) {
	// The second end is opened by name, which a tight default access list
	// would forbid even to this process.
	sa, free, err := Attributes("D:P(A;;GA;;;SY)(A;;GA;;;OW)")
	if err != nil {
		return nil, 0, err
	}
	defer free()
	var r, w syscall.Handle
	if err := syscall.CreatePipe(&r, &w, sa, 0); err != nil {
		return nil, 0, fmt.Errorf("CreatePipe: %w", err)
	}
	my, name := r, "from the other process"
	other = w
	if reads {
		my, other, name = w, r, "to the other process"
	}
	if err := syscall.SetHandleInformation(other, syscall.HANDLE_FLAG_INHERIT, syscall.HANDLE_FLAG_INHERIT); err != nil {
		syscall.CloseHandle(r)
		syscall.CloseHandle(w)
		return nil, 0, err
	}
	return os.NewFile(uintptr(my), name), other, nil
}

// Program is what Spawn starts.
type Program struct {
	Path string // absolute
	Args []string
	Dir  string
	Env  []string // all of it: nothing of this process's is added
	// The standard handles, which must be inheritable; 0 is none. The
	// program gets no other handle.
	Stdin, Stdout, Stderr syscall.Handle

	Token        syscall.Token // 0 is this process's own
	Container    *Container    // nil is none
	Capabilities []string      // of the container
	Job          syscall.Handle
	// Access lists; "" is the usual one. Rights are those of the process
	// and its first thread. LaterRights are those of what it creates
	// without naming one, above all the threads that Go starts by itself
	// (F-W17). TokenRights are those of its token (F-W18). They hold
	// before its first instruction. With them, Token must allow its owner
	// everything, as OwnToken's does.
	Rights, LaterRights, TokenRights string
	// NoConsole starts it without one, not even a hidden one: a program
	// with a tight OwnToken ends at once if it is to get a console.
	NoConsole bool
	// HiddenConsole gives it a console of its own without a window, which
	// what it starts then uses too.
	HiddenConsole bool
}

type startupInfoEx struct {
	syscall.StartupInfo
	attributes unsafe.Pointer
}

type sidAndAttributes struct {
	sid        *syscall.SID
	attributes uint32
}

type securityCapabilities struct {
	container    *syscall.SID
	capabilities *sidAndAttributes
	count, _     uint32
}

// attributes is a PROC_THREAD_ATTRIBUTE_LIST. It holds pointers to its
// values, which stay in place until it is deleted.
type attributes struct {
	list []byte
	pin  runtime.Pinner
}

func newAttributes(count uint32) (*attributes, error) {
	var size uintptr
	procInitAttributeList.Call(0, uintptr(count), 0, uintptr(unsafe.Pointer(&size)))
	if size == 0 || size > 1<<16 {
		return nil, errors.New("InitializeProcThreadAttributeList gave no size")
	}
	a := &attributes{list: make([]byte, size)}
	a.pin.Pin(&a.list[0])
	if r, _, e := procInitAttributeList.Call(uintptr(unsafe.Pointer(&a.list[0])), uintptr(count), 0, uintptr(unsafe.Pointer(&size))); r == 0 {
		a.pin.Unpin()
		return nil, fmt.Errorf("InitializeProcThreadAttributeList: %w", e)
	}
	return a, nil
}

func (a *attributes) set(which uintptr, value unsafe.Pointer, size uintptr) error {
	a.pin.Pin(value)
	if r, _, e := procUpdateAttribute.Call(uintptr(unsafe.Pointer(&a.list[0])), 0, which, uintptr(value), size, 0, 0); r == 0 {
		return fmt.Errorf("UpdateProcThreadAttribute %#x: %w", which, e)
	}
	return nil
}

func (a *attributes) free() {
	procDeleteAttributeLst.Call(uintptr(unsafe.Pointer(&a.list[0])))
	a.pin.Unpin()
}

const (
	attributeHandles   = 0x00020002
	attributeContainer = 0x00020009
	attributeJobs      = 0x0002000D

	createSuspended   = 0x00000004
	detachedProcess   = 0x00000008
	createUnicodeEnv  = 0x00000400
	createExtended    = 0x00080000
	createNoWindow    = 0x08000000
	groupEnabled      = 0x4
	useStandardHandle = 0x100
)

// Spawn starts p. The handle it returns can do anything to the process;
// keep one that can do less (Limited) and close it.
func Spawn(p *Program) (process syscall.Handle, pid uint32, err error) {
	path, err := syscall.UTF16PtrFromString(p.Path)
	if err != nil {
		return 0, 0, err
	}
	words := []string{syscall.EscapeArg(p.Path)}
	for _, a := range p.Args {
		words = append(words, syscall.EscapeArg(a))
	}
	line, err := syscall.UTF16PtrFromString(strings.Join(words, " "))
	if err != nil {
		return 0, 0, err
	}
	for _, kv := range p.Env {
		if strings.ContainsRune(kv, 0) {
			return 0, 0, errors.New("a variable holds a NUL")
		}
	}
	env := utf16.Encode([]rune(strings.Join(p.Env, "\x00") + "\x00\x00"))
	var dir *uint16
	if p.Dir != "" {
		if dir, err = syscall.UTF16PtrFromString(p.Dir); err != nil {
			return 0, 0, err
		}
	}
	a, err := newAttributes(3)
	if err != nil {
		return 0, 0, err
	}
	defer a.free()
	var handles []syscall.Handle
	for _, h := range []syscall.Handle{p.Stdin, p.Stdout, p.Stderr} {
		dup := h == 0
		for _, have := range handles {
			dup = dup || have == h
		}
		if !dup {
			handles = append(handles, h)
		}
	}
	if len(handles) > 0 {
		if err := a.set(attributeHandles, unsafe.Pointer(&handles[0]), uintptr(len(handles))*unsafe.Sizeof(handles[0])); err != nil {
			return 0, 0, err
		}
	}
	if p.Container != nil {
		caps := make([]sidAndAttributes, 0, len(p.Capabilities)+1)
		for _, c := range p.Capabilities {
			sid, err := syscall.StringToSid(c)
			if err != nil {
				return 0, 0, err
			}
			a.pin.Pin(sid)
			caps = append(caps, sidAndAttributes{sid, groupEnabled})
		}
		sc := &securityCapabilities{container: p.Container.sid, count: uint32(len(caps))}
		if len(caps) > 0 {
			a.pin.Pin(&caps[0])
			sc.capabilities = &caps[0]
		}
		if err := a.set(attributeContainer, unsafe.Pointer(sc), unsafe.Sizeof(*sc)); err != nil {
			return 0, 0, err
		}
	}
	if p.Job != 0 {
		job := new(syscall.Handle)
		*job = p.Job
		if err := a.set(attributeJobs, unsafe.Pointer(job), unsafe.Sizeof(*job)); err != nil {
			return 0, 0, err
		}
	}
	var sa *syscall.SecurityAttributes
	if p.Rights != "" {
		var free func()
		if sa, free, err = Attributes(p.Rights); err != nil {
			return 0, 0, err
		}
		defer free()
	}
	si := &startupInfoEx{attributes: unsafe.Pointer(&a.list[0])}
	si.Cb = uint32(unsafe.Sizeof(*si))
	si.Flags = useStandardHandle // without it the console's would be passed on (F-W16)
	si.StdInput, si.StdOutput, si.StdErr = p.Stdin, p.Stdout, p.Stderr
	flags := uintptr(createUnicodeEnv | createExtended)
	frozen := p.LaterRights != "" || p.TokenRights != ""
	if frozen {
		flags |= createSuspended
	}
	if p.NoConsole {
		flags |= detachedProcess
	}
	if p.HiddenConsole {
		flags |= createNoWindow
	}
	inherit := uintptr(0)
	if len(handles) > 0 {
		inherit = 1
	}
	// Token 0 is a copy of this process's own.
	var pi syscall.ProcessInformation
	r, _, e := procCreateProcessAs.Call(uintptr(p.Token), uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(line)),
		uintptr(unsafe.Pointer(sa)), uintptr(unsafe.Pointer(sa)), inherit, flags, uintptr(unsafe.Pointer(&env[0])),
		uintptr(unsafe.Pointer(dir)), uintptr(unsafe.Pointer(si)), uintptr(unsafe.Pointer(&pi)))
	runtime.KeepAlive(handles)
	if r == 0 {
		return 0, 0, fmt.Errorf("CreateProcessAsUser: %w", e)
	}
	defer syscall.CloseHandle(pi.Thread)
	if frozen {
		err := p.protect(pi.Process)
		if err == nil {
			if n, _, e := procResumeThread.Call(uintptr(pi.Thread)); int32(n) < 0 {
				err = e
			}
		}
		if err != nil {
			syscall.TerminateProcess(pi.Process, 1)
			syscall.CloseHandle(pi.Process)
			return 0, 0, err
		}
	}
	return pi.Process, pi.ProcessId, nil
}

// Limited replaces a handle to a process with one that can wait for its
// end, end it, and ask for its exit status.
func Limited(process syscall.Handle) (syscall.Handle, error) {
	defer syscall.CloseHandle(process)
	me, err := syscall.GetCurrentProcess()
	if err != nil {
		return 0, err
	}
	var h syscall.Handle
	err = syscall.DuplicateHandle(me, process, me, &h, Synchronize|syscall.PROCESS_TERMINATE|ProcessQueryLimitedInformation, false, 0)
	return h, err
}
