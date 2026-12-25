//go:build !linux || !(arm64 || amd64)

package main

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Pengganti soket_linux.go dengan cara biasa, supaya ujinya bisa dijalankan di komputer pengembang.

type saluran struct {
	soket net.Conn
	batas time.Time
}

func (s *saluran) pasang(c net.Conn) error {
	s.soket = c
	return nil
}

func (s *saluran) baca(b []byte) (int, error) { return s.soket.Read(b) }

func (s *saluran) tulis(lama time.Duration, p ...[]byte) error {
	for _, b := range p {
		if len(b) == 0 {
			continue
		}
		if lama > 0 {
			_ = s.soket.SetWriteDeadline(time.Now().Add(lama))
		}
		if _, err := s.soket.Write(b); err != nil {
			return err
		}
	}
	return nil
}

// titip langsung mengirim. Galatnya terlihat lagi oleh pembacaan berikutnya.
func (s *saluran) titip(b []byte) { _ = s.tulis(maksDiam, b) }

func (s *saluran) intip() (bool, error) { return false, nil }

// terbaca: tidak bisa diketahui, jadi sambungan ke pekerja PHP hanya dipakai sekali.
func (s *saluran) terbaca() bool { return false }

func (s *saluran) tungguTerbaca(time.Duration) bool { return false }

func letakDisk(folder, jalur string) (nama string, sah bool) {
	n := strings.TrimPrefix(jalur, "/")
	if n == "" {
		return folder, true
	}
	n, err := filepath.Localize(strings.TrimSuffix(n, "/"))
	return filepath.Join(folder, n), err == nil
}

func tanyaBerkas(nama string, ikuti bool) keterangan {
	baca := os.Stat
	if !ikuti {
		baca = os.Lstat
	}
	st, err := baca(nama)
	if err != nil {
		return keterangan{}
	}
	return keterangan{true, st.Mode(), st.Size(), st.ModTime()}
}

type berkas struct{ *os.File }

func bukaBerkas(nama string) (berkas, keterangan, error) {
	f, err := os.Open(nama)
	if err != nil {
		return berkas{}, keterangan{}, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return berkas{}, keterangan{}, err
	}
	return berkas{f}, keterangan{true, st.Mode(), st.Size(), st.ModTime()}, nil
}

func (b berkas) tutup() { _ = b.Close() }

func (b berkas) baca(tempat []byte, dari int64) error {
	n, err := b.ReadAt(tempat, dari)
	if n == len(tempat) {
		return nil
	}
	return err
}

func (b berkas) alirkan(s *saluran, dari, sisa int64, lama time.Duration) error {
	_ = s.soket.SetWriteDeadline(time.Now().Add(lama))
	_, err := io.CopyN(s.soket, io.NewSectionReader(b, dari, sisa), sisa)
	return err
}
