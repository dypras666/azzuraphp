package main

import (
	"os"
	"time"
)

// keterangan adalah jawaban disk tentang satu berkas. Yang kosong berarti berkasnya tidak ada.
type keterangan struct {
	ada   bool
	mode  os.FileMode
	besar int64
	ubah  time.Time
}

func (k keterangan) biasa() bool  { return k.ada && k.mode.IsRegular() }
func (k keterangan) folder() bool { return k.mode.IsDir() }

// batasi memasang batas waktu baca sepanjang lama. Yang sisanya masih di atas cukup dibiarkan, supaya tidak dipasang ulang terus.
func (s *saluran) batasi(kini time.Time, cukup, lama time.Duration) {
	if sisa := s.batas.Sub(kini); sisa < cukup || sisa > lama {
		s.batas = kini.Add(lama)
		_ = s.soket.SetReadDeadline(s.batas)
	}
}
