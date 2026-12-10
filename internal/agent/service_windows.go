package agent

import (
	"context"
	"syscall"
	"unsafe"
)

// Protocolo de servicio de Windows por llamadas directas a advapi32 (sin x/sys/windows).
// El servicio se crea con deploy/install-agent.ps1.

const serviceName = "SentinelAgent"

var (
	advapi32 = syscall.NewLazyDLL("advapi32.dll")

	procStartServiceCtrlDispatcherW = advapi32.NewProc("StartServiceCtrlDispatcherW")
	procRegisterServiceCtrlHandlerW = advapi32.NewProc("RegisterServiceCtrlHandlerExW")
	procSetServiceStatus            = advapi32.NewProc("SetServiceStatus")

	svc struct {
		handle uintptr
		run    func(context.Context)
		cancel context.CancelFunc
	}
)

const (
	svcStopped      = 1
	svcStopPending  = 3
	svcRunning      = 4
	acceptStop      = 1
	acceptShutdown  = 4
	ctrlStop        = 1
	ctrlInterrogate = 4
	ctrlShutdown    = 5
)

type serviceStatus struct {
	ServiceType, CurrentState, ControlsAccepted, Win32ExitCode, SpecificExitCode, CheckPoint, WaitHint uint32
}

func setServiceState(state, accepted, waitHint uint32) {
	st := serviceStatus{ServiceType: 0x10, CurrentState: state, ControlsAccepted: accepted, WaitHint: waitHint} // SERVICE_WIN32_OWN_PROCESS
	procSetServiceStatus.Call(svc.handle, uintptr(unsafe.Pointer(&st)))
}

func serviceHandler(control, eventType, eventData, context uintptr) uintptr {
	switch control {
	case ctrlStop, ctrlShutdown:
		setServiceState(svcStopPending, 0, 5000)
		svc.cancel() // el loop termina, serviceMain avisa SERVICE_STOPPED
	case ctrlInterrogate:
	}
	return 0
}

func serviceMain(argc, argv uintptr) uintptr {
	name, _ := syscall.UTF16PtrFromString(serviceName)
	svc.handle, _, _ = procRegisterServiceCtrlHandlerW.Call(uintptr(unsafe.Pointer(name)), syscall.NewCallback(serviceHandler), 0)
	if svc.handle == 0 {
		return 0
	}
	ctx, cancel := context.WithCancel(context.Background())
	svc.cancel = cancel
	setServiceState(svcRunning, acceptStop|acceptShutdown, 0)
	go func() {
		svc.run(ctx)
		setServiceState(svcStopped, 0, 0) // el dispatcher retorna y Main termina
	}()
	return 0
}

// runAsService corre run bajo el administrador de servicios y vuelve cuando el servicio se
// detiene. Devuelve false enseguida si el proceso no fue lanzado como servicio (consola).
func runAsService(run func(context.Context)) bool {
	svc.run = run
	name, _ := syscall.UTF16PtrFromString(serviceName)
	table := [2]struct {
		name *uint16
		proc uintptr
	}{{name, syscall.NewCallback(serviceMain)}}
	rc, _, _ := procStartServiceCtrlDispatcherW.Call(uintptr(unsafe.Pointer(&table[0])))
	return rc != 0
}
