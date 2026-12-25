//go:build arm64 || amd64

package main

import (
	"errors"
	"io"
	"net"
	"os"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// saluran membaca dan menulis satu soket dengan panggilan sistem langsung. Panggilan sistem biasa di Go membangunkan pengawas di
// dalam Go, yang lalu bangun puluhan kali untuk tiap permintaan. Di STB itu lebih mahal daripada meneruskan permintaannya.
// Soketnya tidak pernah menahan utas, jadi pengawas itu tidak diperlukan.
//
// Nomor soketnya dipakai langsung, jadi hanya pemiliknya yang boleh menutupnya. Goroutine lain cukup memasang batas waktu.
type saluran struct {
	soket  net.Conn
	mentah syscall.RawConn
	fd     uintptr
	batas  time.Time // batas waktu baca yang terpasang

	masuk   []byte // tempat hasil baca
	n       int
	galat   error
	titipan []byte // dikirim oleh pembacaan berikutnya

	keluar     [][]byte // yang belum terkirim, paling banyak sebanyak iov
	maju       int      // banyaknya byte yang sudah terkirim
	galatTulis error
	pesan      syscall.Msghdr
	iov        [4]syscall.Iovec

	fBaca, fTulis func(uintptr) bool // dibuat sekali, supaya tiap pemakaian tidak menambah sampah
}

func (s *saluran) pasang(c net.Conn) error {
	m, err := c.(syscall.Conn).SyscallConn()
	if err != nil {
		return err
	}
	s.soket, s.mentah = c, m
	s.fBaca, s.fTulis = s.cobaBaca, s.lanjutTulis
	return m.Control(func(fd uintptr) { s.fd = fd })
}

// baca menunggu sampai ada isinya. io.EOF: sudah ditutup di seberang.
func (s *saluran) baca(b []byte) (int, error) {
	s.masuk = b
	err := s.mentah.Read(s.fBaca)
	s.masuk = nil
	if err == nil && s.galat == errPenuh { // titipannya tidak muat sekaligus
		if err = s.habiskanTulis(maksDiam); err == nil {
			return s.baca(b)
		}
	}
	if err != nil {
		return 0, err
	}
	return s.n, s.galat
}

var errPenuh = errors.New("soketnya penuh")

// titip menunda pengiriman sampai pembacaan berikutnya, yang mengirimnya setelah Go siap menerima kabar dari kernel. Balasannya
// pasti belum ada, jadi tidak perlu dicoba dibaca dulu.
func (s *saluran) titip(b []byte) { s.titipan = b }

func (s *saluran) cobaBaca(fd uintptr) bool {
	if s.titipan != nil {
		s.siapkanTulis(s.titipan)
		s.titipan = nil
		if s.n, s.galat = 0, errPenuh; s.cobaTulis(fd) {
			s.galat = s.galatTulis
		}
		return s.galat != nil
	}
	for {
		n, _, e := syscall.RawSyscall6(syscall.SYS_RECVFROM, fd, uintptr(unsafe.Pointer(unsafe.SliceData(s.masuk))), uintptr(len(s.masuk)), syscall.MSG_DONTWAIT, 0, 0)
		switch e {
		case 0:
			if s.n, s.galat = int(n), nil; n == 0 {
				s.galat = io.EOF
			}
			return true
		case syscall.EINTR:
		case syscall.EAGAIN:
			return false
		default:
			s.n, s.galat = 0, e
			return true
		}
	}
}

// tulis mengirim semua potongan sekaligus. lama adalah batas waktu setiap kali seberangnya berhenti membaca. Nol: tanpa batas.
func (s *saluran) tulis(lama time.Duration, p ...[]byte) error {
	s.siapkanTulis(p...)
	return s.habiskanTulis(lama)
}

func (s *saluran) siapkanTulis(p ...[]byte) { s.keluar, s.galatTulis = append(s.keluar[:0], p...), nil }

func (s *saluran) habiskanTulis(lama time.Duration) error {
	for !s.cobaTulis(s.fd) {
		if lama > 0 {
			_ = s.soket.SetWriteDeadline(time.Now().Add(lama))
		}
		if err := s.mentah.Write(s.fTulis); err != nil {
			s.galatTulis = err
			break
		}
	}
	clear(s.keluar)
	return s.galatTulis
}

// cobaTulis mengirim sebanyak yang ditampung kernel. benar: semuanya terkirim, atau gagal.
func (s *saluran) cobaTulis(fd uintptr) bool {
	for s.galatTulis == nil {
		n := 0
		for _, b := range s.keluar {
			if len(b) > 0 && n < len(s.iov) {
				s.iov[n].Base = unsafe.SliceData(b)
				s.iov[n].SetLen(len(b))
				n++
			}
		}
		if n == 0 {
			return true
		}
		s.pesan.Iov, s.pesan.Iovlen = &s.iov[0], uint64(n)
		m, _, e := syscall.RawSyscall(syscall.SYS_SENDMSG, fd, uintptr(unsafe.Pointer(&s.pesan)), syscall.MSG_NOSIGNAL|syscall.MSG_DONTWAIT)
		switch e {
		case 0:
			s.lewati(int(m))
		case syscall.EINTR:
		case syscall.EAGAIN:
			return false
		default:
			s.galatTulis = e
		}
	}
	return true
}

// lanjutTulis juga berhenti kalau baru sebagian yang terkirim, supaya batas waktunya diperpanjang.
func (s *saluran) lanjutTulis(fd uintptr) bool {
	maju := s.maju
	return s.cobaTulis(fd) || s.maju != maju
}

func (s *saluran) lewati(n int) {
	s.maju += n
	for i := range s.keluar {
		m := min(n, len(s.keluar[i]))
		s.keluar[i], n = s.keluar[i][m:], n-m
	}
}

// intip melihat apakah ada isi yang belum dibaca, tanpa mengambilnya. io.EOF: sudah ditutup di seberang.
func (s *saluran) intip() (ada bool, err error) {
	var b [1]byte
	for {
		n, _, e := syscall.RawSyscall6(syscall.SYS_RECVFROM, s.fd, uintptr(unsafe.Pointer(&b)), 1, syscall.MSG_PEEK|syscall.MSG_DONTWAIT, 0, 0)
		switch {
		case e == syscall.EINTR:
		case e == syscall.EAGAIN:
			return false, nil
		case e != 0:
			return false, e
		case n == 0:
			return false, io.EOF
		default:
			return true, nil
		}
	}
}

// terbaca menjawab apakah semua kiriman di soket Unix ini sudah dibaca seberangnya.
func (s *saluran) terbaca() bool {
	var n int32
	_, _, e := syscall.RawSyscall(syscall.SYS_IOCTL, s.fd, syscall.TIOCOUTQ, uintptr(unsafe.Pointer(&n)))
	return e == 0 && n == 0
}

// tungguTerbaca menunggu paling lama selama lama. Kernel memberi kabar setiap kali seberangnya selesai membaca.
func (s *saluran) tungguTerbaca(lama time.Duration) bool {
	_ = s.soket.SetWriteDeadline(time.Now().Add(lama))
	err := s.mentah.Write(func(uintptr) bool { return s.terbaca() })
	_ = s.soket.SetWriteDeadline(time.Time{})
	return err == nil
}

// ---- berkas ----

// Nomor panggilan sistem newfstatat dan preadv2.
var nomorStat, nomorBaca = nomorSistem()

func nomorSistem() (stat, baca uintptr) {
	if runtime.GOARCH == "amd64" {
		return 262, 327
	}
	return 79, 286
}

const (
	dariSini    = ^uintptr(99) // AT_FDCWD
	jangan      = 0x100        // AT_SYMLINK_NOFOLLOW
	tanpaTunggu = 8            // RWF_NOWAIT
)

// letakDisk menerima alamat yang sudah dirapikan.
func letakDisk(folder, jalur string) (nama string, sah bool) {
	return folder + jalur, strings.IndexByte(jalur, 0) < 0
}

func jalurC(b []byte, nama string) []byte { return append(append(b, nama...), 0) }

func tanyaBerkas(nama string, ikuti bool) keterangan {
	var tempat [512]byte
	var st syscall.Stat_t
	bendera := uintptr(jangan)
	if ikuti {
		bendera = 0
	}
	n := jalurC(tempat[:0], nama)
	for {
		_, _, e := syscall.RawSyscall6(nomorStat, dariSini, uintptr(unsafe.Pointer(unsafe.SliceData(n))), uintptr(unsafe.Pointer(&st)), bendera, 0, 0)
		switch e {
		case 0:
			return dariStat(&st)
		case syscall.EINTR:
		default:
			return keterangan{}
		}
	}
}

func dariStat(st *syscall.Stat_t) keterangan {
	k := keterangan{ada: true, mode: os.FileMode(st.Mode & 0o777), besar: st.Size, ubah: time.Unix(st.Mtim.Unix())}
	switch st.Mode & syscall.S_IFMT {
	case syscall.S_IFREG:
	case syscall.S_IFDIR:
		k.mode |= os.ModeDir
	case syscall.S_IFLNK:
		k.mode |= os.ModeSymlink
	default:
		k.mode |= os.ModeIrregular
	}
	return k
}

// berkas adalah satu berkas yang sedang dikirim.
type berkas struct{ fd uintptr }

func bukaBerkas(nama string) (berkas, keterangan, error) {
	var tempat [512]byte
	var st syscall.Stat_t
	n := jalurC(tempat[:0], nama)
	// O_NONBLOCK: pipa yang kebetulan ada di folder web tidak boleh menahan seluruh pelayan.
	fd, e := uintptr(0), syscall.EINTR
	for e == syscall.EINTR { // terpotong sinyal, misalnya di folder jaringan
		fd, _, e = syscall.RawSyscall6(syscall.SYS_OPENAT, dariSini, uintptr(unsafe.Pointer(unsafe.SliceData(n))), syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0, 0, 0)
	}
	if e != 0 {
		return berkas{}, keterangan{}, e
	}
	b := berkas{fd}
	if _, _, e = syscall.RawSyscall(syscall.SYS_FSTAT, fd, uintptr(unsafe.Pointer(&st)), 0); e != 0 {
		b.tutup()
		return berkas{}, keterangan{}, e
	}
	return b, dariStat(&st), nil
}

func (b berkas) tutup() { _, _, _ = syscall.RawSyscall(syscall.SYS_CLOSE, b.fd, 0, 0) }

// baca mengisi tempat sampai penuh. Yang sudah ada di RAM diambil dengan panggilan langsung. Yang masih di disk dibaca dengan cara
// biasa, karena bisa lama dan tidak boleh menahan permintaan lain.
func (b berkas) baca(tempat []byte, dari int64) error {
	if len(tempat) == 0 {
		return nil
	}
	iov := syscall.Iovec{Base: unsafe.SliceData(tempat)}
	iov.SetLen(len(tempat))
	if n, _, e := syscall.RawSyscall6(nomorBaca, b.fd, uintptr(unsafe.Pointer(&iov)), 1, uintptr(dari), 0, tanpaTunggu); e == 0 && int(n) == len(tempat) {
		return nil
	}
	for len(tempat) > 0 {
		n, err := syscall.Pread(int(b.fd), tempat, dari)
		switch {
		case err == syscall.EINTR:
			continue
		case err != nil:
			return err
		case n == 0:
			return io.ErrUnexpectedEOF // berkasnya dipendekkan selagi dibaca
		}
		tempat, dari = tempat[n:], dari+int64(n)
	}
	return nil
}

// alirkan mengirim isi berkas langsung dari disk ke soketnya, tanpa lewat RAM program ini.
func (b berkas) alirkan(s *saluran, dari, sisa int64, lama time.Duration) (err error) {
	for sisa > 0 && err == nil {
		_ = s.soket.SetWriteDeadline(time.Now().Add(lama))
		maju := false
		if e := s.mentah.Write(func(fd uintptr) bool {
			for sisa > 0 {
				n, e := syscall.Sendfile(int(fd), int(b.fd), &dari, int(min(sisa, 1<<20)))
				switch {
				case e == syscall.EINTR:
				case e == syscall.EAGAIN:
					return maju
				case e != nil:
					err = e
					return true
				case n == 0:
					err = io.ErrUnexpectedEOF
					return true
				default:
					sisa, maju = sisa-int64(n), true
				}
			}
			return true
		}); e != nil {
			return e
		}
	}
	return err
}
