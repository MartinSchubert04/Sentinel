package sysinfo

import (
	"syscall"
	"unsafe"
)

// pfile es un archivo de /proc o /sys que queda abierto y se relee con pread(2) desde el
// principio: el kernel regenera el contenido en cada lectura en el offset 0. Ahorra el
// open/close de cada tick y no asigna nada.
type pfile struct {
	path string
	fd   int
}

func newPfile(path string) *pfile { return &pfile{path: path, fd: -1} }

// read lee el archivo entero en *bp (que crece si no alcanza) y devuelve lo leído.
func (f *pfile) read(bp *[]byte) ([]byte, bool) {
	if f == nil {
		return nil, false
	}
	if f.fd < 0 {
		fd, err := syscall.Open(f.path, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
		if err != nil {
			return nil, false
		}
		f.fd = fd
	}
	for {
		buf := *bp
		n, err := syscall.Pread(f.fd, buf, 0)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			// El archivo desapareció (hwmon que se fue, interfaz) o cambió: se reabre la próxima vez.
			f.close()
			return nil, false
		}
		if n == len(buf) && len(buf) < 4<<20 {
			*bp = make([]byte, 2*len(buf))
			continue
		}
		return buf[:n], true
	}
}

func (f *pfile) close() {
	if f != nil && f.fd >= 0 {
		syscall.Close(f.fd)
		f.fd = -1
	}
}

// readOnce lee un archivo entero en *bp sin dejarlo abierto (para los del detalle, que
// cambian: procesos, cgroups).
func readOnce(path string, bp *[]byte) ([]byte, bool) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, false
	}
	defer syscall.Close(fd)
	n := 0
	for {
		buf := *bp
		m, err := syscall.Read(fd, buf[n:])
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return nil, false
		}
		if m == 0 {
			return buf[:n], true
		}
		n += m
		if n == len(buf) {
			if len(buf) >= 4<<20 {
				return buf[:n], true
			}
			nb := make([]byte, 2*len(buf))
			copy(nb, buf)
			*bp = nb
		}
	}
}

// scanDir llama a fn con el nombre y si es carpeta, para cada entrada de dir (sin "." ni
// ".."). Lee las entradas crudas con getdents64 en buf: no asigna un string por entrada
// como os.ReadDir. name apunta dentro de buf: copiarlo si hace falta guardarlo.
func scanDir(dir string, buf []byte, fn func(name []byte, isDir bool)) bool {
	fd, err := syscall.Open(dir, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer syscall.Close(fd)
	for {
		n, err := syscall.ReadDirent(fd, buf)
		if err == syscall.EINTR {
			continue
		}
		if err != nil || n <= 0 {
			return err == nil
		}
		// linux_dirent64: ino u64, off i64, reclen u16, type u8, name[] terminado en 0
		for off := 0; off+19 < n; {
			reclen := int(*(*uint16)(unsafe.Pointer(&buf[off+16])))
			if reclen == 0 || off+reclen > n {
				break
			}
			typ := buf[off+18]
			name := buf[off+19 : off+reclen]
			for i, c := range name {
				if c == 0 {
					name = name[:i]
					break
				}
			}
			off += reclen
			if len(name) == 0 || name[0] == '.' && (len(name) == 1 || len(name) == 2 && name[1] == '.') {
				continue
			}
			fn(name, typ == syscall.DT_DIR)
		}
	}
}
