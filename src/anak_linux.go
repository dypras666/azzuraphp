package main

import (
	"os"
	"syscall"
)

// aturAnak memberi PHP-FPM kelompok proses sendiri, dan membuatnya berhenti kalau azzuraphp mati mendadak. Ctrl+C di terminal
// jadi hanya sampai ke azzuraphp, yang menyelesaikan permintaan yang sedang dikerjakan dulu.
func aturAnak() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
}

// sapu menghentikan pekerja yang tertinggal, misalnya karena PHP-FPM mati mendadak.
func sapu(pid int) { _ = syscall.Kill(-pid, syscall.SIGKILL) }

// kunciFolder mencegah systemd-tmpfiles menghapus isi folder yang lama tidak disentuh. Di /tmp batasnya sepuluh hari.
func kunciFolder(f *os.File) { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_SH) }
