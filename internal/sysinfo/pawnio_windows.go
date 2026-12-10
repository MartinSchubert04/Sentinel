package sysinfo

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

// Temperatura y potencia de la CPU (MSR de Intel) y ventilador de CPU (chip ITE de la placa),
// leídos por el driver PawnIO, el mismo que usan FanControl y LibreHardwareMonitor.
// Solo se lee: las curvas las maneja FanControl o la BIOS. Hace falta correr como
// administrador o LocalSystem; si algo falta, esos datos quedan sin valor.

const (
	pawnLoadBinary = 41394<<16 | 0x821<<2
	pawnExecute    = 41394<<16 | 0x841<<2
)

var (
	procCreateMutexW             = kernel32.NewProc("CreateMutexW")
	procWaitForSingleObject      = kernel32.NewProc("WaitForSingleObject")
	procReleaseMutex             = kernel32.NewProc("ReleaseMutex")
	procInitSecurityDescriptor   = advapi32.NewProc("InitializeSecurityDescriptor")
	procSetSecurityDescriptorDcl = advapi32.NewProc("SetSecurityDescriptorDacl")
)

// pawnModule es un módulo de PawnIO cargado en un handle propio del driver.
type pawnModule struct{ h syscall.Handle }

func loadPawnModule(path string) (*pawnModule, error) {
	blob, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dev, _ := syscall.UTF16PtrFromString(`\\?\GLOBALROOT\Device\PawnIO`)
	h, err := syscall.CreateFile(dev, syscall.GENERIC_READ|syscall.GENERIC_WRITE, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, fmt.Errorf("driver PawnIO: %w", err)
	}
	var n uint32
	if err := syscall.DeviceIoControl(h, pawnLoadBinary, &blob[0], uint32(len(blob)), nil, 0, &n, nil); err != nil {
		syscall.CloseHandle(h)
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return &pawnModule{h}, nil
}

// exec llama a una función del módulo: el pedido es el nombre (32 bytes) seguido de los argumentos.
func (m *pawnModule) exec(name string, out []uint64, in ...uint64) error {
	buf := make([]byte, 32+8*len(in))
	copy(buf[:31], name)
	for i, v := range in {
		binary.LittleEndian.PutUint64(buf[32+8*i:], v)
	}
	var outp *byte
	if len(out) > 0 {
		outp = (*byte)(unsafe.Pointer(&out[0]))
	}
	var n uint32
	if err := syscall.DeviceIoControl(m.h, pawnExecute, &buf[0], uint32(len(buf)), outp, uint32(8*len(out)), &n, nil); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if int(n) < 8*len(out) {
		return fmt.Errorf("%s: respuesta incompleta", name)
	}
	return nil
}

func (m *pawnModule) call(name string, in ...uint64) (uint64, error) {
	var out [1]uint64
	err := m.exec(name, out[:], in...)
	return out[0], err
}

// sensorSample lleva -1 en lo que no se pudo leer.
type sensorSample struct {
	CPUTemp float64 // °C del paquete
	CPUPkgW float64 // potencia del paquete (RAPL)
	FanRPM  float64 // ventilador de CPU
	FanPct  float64 // -1 también cuando lo maneja la BIOS, que no informa el porcentaje
}

var sinSensores = sensorSample{-1, -1, -1, -1}

type sensores struct {
	msr        *pawnModule
	tjMax      float64
	energyUnit float64 // joules por cuenta del contador RAPL
	lastEnergy uint32
	lastAt     time.Time

	lpc    *pawnModule
	ecAddr uint16         // puerto base del controlador de entorno del chip ITE
	isaBus syscall.Handle // mutex que comparten los programas que tocan el bus ISA
}

const (
	msrTempTarget    = 0x1A2
	msrPkgThermal    = 0x1B1
	msrRaplPowerUnit = 0x606
	msrPkgEnergy     = 0x611

	iteChipIT8689E = 0x8689
	iteFanTach     = 0x0d // byte bajo del tacómetro del ventilador 1
	iteFanTachExt  = 0x18 // byte alto
	iteFanCtrl     = 0x15 // bit 7: lo maneja el chip (automático)
	iteFanPwm      = 0x63 // 0..255 cuando lo maneja un programa
)

// openSensores carga los módulos de dir (IntelMSR.bin y LpcIO.bin, de PawnIO.Modules).
// Lo que no se pueda abrir queda sin leer; devuelve nil si no hay nada.
func openSensores(dir string) *sensores {
	s := &sensores{}
	// Sin los módulos no se avisa: PawnIO es opcional (sin él, la temperatura y la potencia
	// salen de los contadores de Windows, ver perf_windows.go).
	if m, err := loadPawnModule(filepath.Join(dir, "IntelMSR.bin")); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			logf("sensores: PawnIO sin temperatura ni potencia de CPU: %v", err)
		}
	} else if unit, err := m.call("ioctl_read_msr", msrRaplPowerUnit); err != nil {
		logf("sensores: sin temperatura ni potencia de CPU: %v", err)
	} else {
		s.msr, s.tjMax, s.energyUnit = m, 100, 1/float64(uint64(1)<<(unit>>8&0x1f))
		if v, err := m.call("ioctl_read_msr", msrTempTarget); err == nil && v>>16&0xff != 0 {
			s.tjMax = float64(v >> 16 & 0xff)
		}
	}
	if m, err := loadPawnModule(filepath.Join(dir, "LpcIO.bin")); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			logf("sensores: PawnIO sin ventilador de CPU: %v", err)
		}
	} else if err := s.findITE(m); err != nil {
		logf("sensores: sin ventilador de CPU: %v", err)
		syscall.CloseHandle(m.h)
	} else {
		s.lpc = m
	}
	if s.msr == nil && s.lpc == nil {
		return nil
	}
	return s
}

// lockISA toma el mutex del bus ISA en el hilo actual, que queda fijado hasta unlockISA.
// Sin él, una lectura intercalada con una escritura de FanControl le cambiaría el registro.
func (s *sensores) lockISA(ms uint32) bool {
	if s.isaBus == 0 {
		// Descriptor con DACL nula, para que lo abra cualquier programa, como hace LibreHardwareMonitor.
		var sd [5]uint64 // SECURITY_DESCRIPTOR
		procInitSecurityDescriptor.Call(uintptr(unsafe.Pointer(&sd[0])), 1)
		procSetSecurityDescriptorDcl.Call(uintptr(unsafe.Pointer(&sd[0])), 1, 0, 0)
		sa := syscall.SecurityAttributes{SecurityDescriptor: uintptr(unsafe.Pointer(&sd[0]))}
		sa.Length = uint32(unsafe.Sizeof(sa))
		name, _ := syscall.UTF16PtrFromString(`Global\Access_ISABUS.HTP.Method`)
		h, _, _ := procCreateMutexW.Call(uintptr(unsafe.Pointer(&sa)), 0, uintptr(unsafe.Pointer(name)))
		if h == 0 {
			return false
		}
		s.isaBus = syscall.Handle(h)
	}
	runtime.LockOSThread()
	// 0 es WAIT_OBJECT_0 y 0x80 WAIT_ABANDONED: en los dos casos el mutex quedó tomado.
	if rc, _, _ := procWaitForSingleObject.Call(uintptr(s.isaBus), uintptr(ms)); rc != 0 && rc != 0x80 {
		runtime.UnlockOSThread()
		return false
	}
	return true
}

func (s *sensores) unlockISA() {
	procReleaseMutex.Call(uintptr(s.isaBus))
	runtime.UnlockOSThread()
}

// findITE busca el chip en el puerto 0x2E y guarda la dirección de su controlador de entorno.
func (s *sensores) findITE(m *pawnModule) error {
	if !s.lockISA(100) {
		return errors.New("bus ISA ocupado")
	}
	defer s.unlockISA()
	if err := m.exec("ioctl_select_slot", nil, 0); err != nil {
		return err
	}
	for _, b := range []uint64{0x87, 0x01, 0x55, 0x55} { // entra al modo de configuración
		if err := m.exec("ioctl_pio_outb", nil, 0x2e, b); err != nil {
			return err
		}
	}
	defer func() { // sale del modo de configuración
		m.exec("ioctl_pio_outb", nil, 0x2e, 0x02)
		m.exec("ioctl_pio_outb", nil, 0x2f, 0x02)
	}()
	id, err := m.call("ioctl_superio_inw", 0x20)
	if err != nil {
		return err
	}
	if id != iteChipIT8689E {
		return fmt.Errorf("chip de la placa no soportado (id 0x%04X); solo ITE IT8689E", id)
	}
	if err := m.exec("ioctl_find_bars", nil); err != nil {
		return err
	}
	if err := m.exec("ioctl_superio_outb", nil, 0x07, 0x04); err != nil { // dispositivo lógico: controlador de entorno
		return err
	}
	addr, err := m.call("ioctl_superio_inw", 0x60)
	if err != nil {
		return err
	}
	time.Sleep(time.Millisecond)
	if verify, err := m.call("ioctl_superio_inw", 0x60); err != nil || verify != addr || addr < 0x100 || addr&0xf007 != 0 {
		return fmt.Errorf("dirección inválida del controlador (0x%X)", addr)
	}
	s.ecAddr = uint16(addr)
	return nil
}

// ecRead lee un registro del controlador de entorno; ok es false si otro programa movió el índice.
func (s *sensores) ecRead(reg uint64) (v uint64, ok bool) {
	idx, data := uint64(s.ecAddr)+5, uint64(s.ecAddr)+6
	if s.lpc.exec("ioctl_pio_outb", nil, idx, reg) != nil {
		return 0, false
	}
	v, err := s.lpc.call("ioctl_pio_inb", data)
	if err != nil {
		return 0, false
	}
	back, err := s.lpc.call("ioctl_pio_inb", idx)
	return v & 0xff, err == nil && back&0xff == reg
}

func (s *sensores) read() sensorSample {
	out := sinSensores
	if s == nil {
		return out
	}
	if s.msr != nil {
		// Bit 31: lectura válida; bits 16-22: grados por debajo de TjMax.
		if v, err := s.msr.call("ioctl_read_msr", msrPkgThermal); err == nil && v>>31&1 == 1 {
			out.CPUTemp = s.tjMax - float64(v>>16&0x7f)
		}
		if v, err := s.msr.call("ioctl_read_msr", msrPkgEnergy); err == nil {
			now, e := time.Now(), uint32(v)
			if dt := now.Sub(s.lastAt).Seconds(); !s.lastAt.IsZero() && dt > 0.5 && dt < 60 {
				out.CPUPkgW = float64(e-s.lastEnergy) * s.energyUnit / dt // la resta absorbe la vuelta del contador
			}
			s.lastEnergy, s.lastAt = e, now
		}
	}
	if s.lpc != nil && s.lockISA(10) {
		lo, ok1 := s.ecRead(iteFanTach)
		hi, ok2 := s.ecRead(iteFanTachExt)
		if n := hi<<8 | lo; ok1 && ok2 && n > 0x3f {
			out.FanRPM = 0 // 0xffff es el ventilador detenido
			if n < 0xffff {
				out.FanRPM = 1.35e6 / float64(n*2)
			}
		}
		if ctrl, ok := s.ecRead(iteFanCtrl); ok && ctrl&0x80 == 0 {
			if pwm, ok := s.ecRead(iteFanPwm); ok {
				out.FanPct = float64(pwm) * 100 / 255
			}
		}
		s.unlockISA()
	}
	return out
}

// close libera los handles del driver.
func (s *sensores) close() {
	if s == nil {
		return
	}
	if s.msr != nil {
		syscall.CloseHandle(s.msr.h)
	}
	if s.lpc != nil {
		syscall.CloseHandle(s.lpc.h)
	}
	if s.isaBus != 0 {
		syscall.CloseHandle(s.isaBus)
	}
}

// logf avisa por stderr lo que no se pudo abrir (una vez, al arrancar).
func logf(format string, a ...any) { fmt.Fprintf(os.Stderr, "sysinfo: "+format+"\n", a...) }
