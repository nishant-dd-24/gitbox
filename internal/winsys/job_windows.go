package winsys

import (
	"syscall"
	"unsafe"
)

var (
	procCreateJobObject    = kernel32.NewProc("CreateJobObjectW")
	procSetJobInfo         = kernel32.NewProc("SetInformationJobObject")
	procQueryJobInfo       = kernel32.NewProc("QueryInformationJobObject")
	procTerminateJobObject = kernel32.NewProc("TerminateJobObject")
	procResumeThread       = kernel32.NewProc("ResumeThread")
)

// Limits of a job (JOBOBJECT_BASIC_LIMIT_INFORMATION).
const (
	JobActiveProcesses   = 0x0008 // at most so many processes at a time
	JobMemory            = 0x0200 // at most so much memory for all of them
	JobNoErrorDialogs    = 0x0400 // a crash ends the process, without a window
	JobKillOnClose       = 0x2000 // the job's end, or ours, ends them all
	jobExtendedLimitInfo = 9
	jobAccountingInfo    = 1
)

type jobLimits struct {
	ProcessUserTime, JobUserTime int64
	Flags                        uint32
	MinWorkingSet, MaxWorkingSet uintptr
	ActiveProcesses              uint32
	Affinity                     uintptr
	PriorityClass, Scheduling    uint32
	IO                           [6]uint64
	ProcessMemory, JobMemory     uintptr
	PeakProcess, PeakJob         uintptr
}

// CreateJob makes a job object: a group of processes that are limited and
// ended together. What they start belongs to it too, and none can leave.
// processes and memory count only with their flags.
func CreateJob(flags, processes uint32, memory uintptr) (syscall.Handle, error) {
	r, _, e := procCreateJobObject.Call(0, 0)
	if r == 0 {
		return 0, e
	}
	h := syscall.Handle(r)
	l := jobLimits{Flags: flags, ActiveProcesses: processes, JobMemory: memory}
	if r, _, e := procSetJobInfo.Call(uintptr(h), jobExtendedLimitInfo, uintptr(unsafe.Pointer(&l)), unsafe.Sizeof(l)); r == 0 {
		syscall.CloseHandle(h)
		return 0, e
	}
	return h, nil
}

// EndJob ends every process of a job.
func EndJob(job syscall.Handle, code uint32) error {
	if r, _, e := procTerminateJobObject.Call(uintptr(job), uintptr(code)); r == 0 {
		return e
	}
	return nil
}

// JobProcesses is how many processes of a job are running.
func JobProcesses(job syscall.Handle) (int, error) {
	var a struct {
		TotalUser, TotalKernel, PeriodUser, PeriodKernel int64
		PageFaults, Total, Active, Terminated            uint32
	}
	if r, _, e := procQueryJobInfo.Call(uintptr(job), jobAccountingInfo, uintptr(unsafe.Pointer(&a)), unsafe.Sizeof(a), 0); r == 0 {
		return 0, e
	}
	return int(a.Active), nil
}
