package conpty

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// JOBOBJECT_ASSOCIATE_COMPLETION_PORT and JOBOBJECT_BASIC_ACCOUNTING_INFORMATION, which x/sys lacks.
type (
	associatePort struct {
		key  uintptr
		port windows.Handle
	}
	accounting struct {
		userTime, kernelTime, periodUserTime, periodKernelTime int64
		pageFaults, processes, active, terminated              uint32
	}
)

// Windows does not promise to deliver a job's messages, so a wait for one gives up and reads the count again.
const lostMessageMillis = 100

var isProcessInJob = windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")

// killOnCloseJob gives a job and the port it reports to, which hears of nothing that happened before this.
func killOnCloseJob() (job, port windows.Handle, err error) {
	if job, err = windows.CreateJobObject(nil, nil); err != nil {
		return 0, 0, fmt.Errorf("conpty: create job object: %w", err)
	}
	defer func() {
		if err != nil {
			_ = windows.CloseHandle(job)
			if port != 0 {
				_ = windows.CloseHandle(port)
			}
			job, port = 0, 0
		}
	}()
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE},
	}
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return job, port, fmt.Errorf("conpty: set job object limits: %w", err)
	}
	if port, err = windows.CreateIoCompletionPort(windows.InvalidHandle, 0, 0, 1); err != nil {
		return job, port, fmt.Errorf("conpty: create completion port: %w", err)
	}
	associate := associatePort{port: port}
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectAssociateCompletionPortInformation,
		uintptr(unsafe.Pointer(&associate)), uint32(unsafe.Sizeof(associate))); err != nil {
		return job, port, fmt.Errorf("conpty: associate completion port: %w", err)
	}
	return job, port, nil
}

// emptyJob ends every process of the job and returns once none is left.
func emptyJob(job, port windows.Handle) {
	for {
		// The count may drop before a process has finished exiting, so its own handle says when it has.
		running := openProcesses(job)
		err := windows.TerminateJobObject(job, 1)
		for _, process := range running {
			if err == nil {
				_, _ = windows.WaitForSingleObject(process, windows.INFINITE)
			}
			_ = windows.CloseHandle(process)
		}
		if err != nil {
			return
		}
		var info accounting
		if windows.QueryInformationJobObject(job, windows.JobObjectBasicAccountingInformation,
			uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil) != nil || info.active == 0 {
			return
		}
		// Any message means look again; one sent since the count was read is queued, not missed.
		var message uint32
		var key, pid uintptr // the port gives a process id where a pointer goes, which Go must not take for one
		if err := windows.GetQueuedCompletionStatus(port, &message, &key,
			(**windows.Overlapped)(unsafe.Pointer(&pid)), lostMessageMillis); err != nil && !errors.Is(err, windows.WAIT_TIMEOUT) {
			return
		}
	}
}

// openProcesses opens those of the job's processes that can be opened.
func openProcesses(job windows.Handle) (processes []windows.Handle) {
	for n := 64; ; n *= 2 {
		// Two 32-bit counts, which fill the first element on a 64-bit Windows, then the ids.
		list := make([]uintptr, n+1)
		err := windows.QueryInformationJobObject(job, windows.JobObjectBasicProcessIdList,
			uintptr(unsafe.Pointer(&list[0])), uint32(len(list))*uint32(unsafe.Sizeof(list[0])), nil)
		if errors.Is(err, windows.ERROR_MORE_DATA) {
			continue
		}
		if err != nil {
			return nil
		}
		listed := (*[2]uint32)(unsafe.Pointer(&list[0]))[1]
		for _, id := range list[1 : 1+listed] {
			process, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(id))
			if err != nil {
				continue
			}
			// The id could have passed to another process since the list was read.
			var member int32
			ok, _, _ := isProcessInJob.Call(uintptr(process), uintptr(job), uintptr(unsafe.Pointer(&member)))
			if ok == 0 || member == 0 {
				_ = windows.CloseHandle(process)
				continue
			}
			processes = append(processes, process)
		}
		return processes
	}
}
