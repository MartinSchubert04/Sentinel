package sysinfo

import (
	"encoding/binary"
	"strconv"
	"syscall"
	"unsafe"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// Discos fijos: espacio y sistema de archivos (GetDiskFreeSpaceEx, GetVolumeInformation) y
// lectura/escritura por segundo de IOCTL_DISK_PERFORMANCE sobre el volumen (\\.\C:), que
// se abre sin permisos de lectura ni escritura, así que no hace falta ser administrador.
// Los handles quedan abiertos mientras se pide el detalle.

const (
	ioctlDiskPerformance     = 0x70020  // IOCTL_DISK_PERFORMANCE
	ioctlStorageDeviceNumber = 0x2D1080 // IOCTL_STORAGE_GET_DEVICE_NUMBER
)

type diskStat struct {
	h      syscall.Handle
	dev    string // "disco 0": el disco físico del volumen
	rd, wr uint64 // bytes leídos y escritos (acumulados) en la lectura anterior
	ok     bool
}

func openDisk(letter byte) *diskStat {
	p, _ := syscall.UTF16PtrFromString(`\\.\` + string(letter) + ":")
	h, err := syscall.CreateFile(p, 0, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		return &diskStat{h: syscall.InvalidHandle}
	}
	d := &diskStat{h: h}
	var num [12]byte // STORAGE_DEVICE_NUMBER: DeviceType, DeviceNumber, PartitionNumber
	var n uint32
	if syscall.DeviceIoControl(h, ioctlStorageDeviceNumber, nil, 0, &num[0], uint32(len(num)), &n, nil) == nil {
		d.dev = "disco " + strconv.Itoa(int(binary.LittleEndian.Uint32(num[4:])))
	}
	return d
}

func (d *diskStat) close() {
	if d != nil && d.h != syscall.InvalidHandle {
		syscall.CloseHandle(d.h)
		d.h = syscall.InvalidHandle
	}
}

// counters lee DISK_PERFORMANCE: BytesRead y BytesWritten son los primeros dos LARGE_INTEGER.
func (d *diskStat) counters() (rd, wr uint64, ok bool) {
	if d.h == syscall.InvalidHandle {
		return 0, 0, false
	}
	var perf [88]byte
	var n uint32
	if syscall.DeviceIoControl(d.h, ioctlDiskPerformance, nil, 0, &perf[0], uint32(len(perf)), &n, nil) != nil || n < 16 {
		return 0, 0, false
	}
	return binary.LittleEndian.Uint64(perf[0:]), binary.LittleEndian.Uint64(perf[8:]), true
}

// readDisks actualiza los contadores de cada disco fijo y, si out no es nil, agrega los discos
// con su espacio y lectura/escritura en bytes/s desde la lectura anterior (dt segundos).
func readDisks(d *detail, out *core.HostDetail, dt float64) {
	if d.disks == nil {
		d.disks = map[byte]*diskStat{}
	}
	mask, _, _ := procGetLogicalDrives.Call()
	for i := 0; i < 26; i++ {
		letter := byte('A' + i)
		root := [4]uint16{uint16(letter), ':', '\\', 0}
		if mask&(1<<i) == 0 {
			if ds := d.disks[letter]; ds != nil {
				ds.close()
				delete(d.disks, letter)
			}
			continue
		}
		if t, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(&root[0]))); t != 3 { // DRIVE_FIXED
			continue
		}
		ds := d.disks[letter]
		if ds == nil {
			ds = openDisk(letter)
			d.disks[letter] = ds
		}
		rd, wr, ok := ds.counters()
		var rRate, wRate float64
		if ok && ds.ok && dt > 0 {
			rRate, wRate = rate(rd, ds.rd, dt), rate(wr, ds.wr, dt)
		}
		ds.rd, ds.wr, ds.ok = rd, wr, ok
		if out == nil {
			continue
		}
		mount := string(letter) + ":"
		total, free, ok := diskSpace(mount + `\`)
		if !ok {
			continue
		}
		var fs [32]uint16
		procGetVolumeInfoW.Call(uintptr(unsafe.Pointer(&root[0])), 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&fs[0])), uintptr(len(fs)))
		dev := ds.dev
		if dev == "" {
			dev = mount
		}
		out.Disks = append(out.Disks, core.Disk{Mount: mount, Dev: dev, FS: syscall.UTF16ToString(fs[:]), Total: total, Used: total - free,
			Read: round1(rRate), Write: round1(wRate)})
	}
}
