package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// pekerjaTiru berperilaku seperti pekerja PHP-FPM: mengerjakan satu sambungan sampai ditutup, dan baru membaca rekaman kosong di ujung
// permintaan setelah semua pekerjaannya selesai.
type pekerjaTiru struct {
	sambungan, kini, puncak atomic.Int32
	maks                    atomic.Int32 // permintaan untuk satu sambungan. Nol: tanpa batas
}

// terbuka memberi banyaknya sambungan ke PHP, termasuk yang sedang dipakai.
func (s *situs) terbuka() int {
	s.kunciPHP.Lock()
	defer s.kunciPHP.Unlock()
	return s.bukaPHP
}

func (p *pekerjaTiru) layani(t *testing.T, s *situs, banyak int) {
	t.Helper()
	l, err := net.Listen("unix", s.soket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	for range banyak {
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				p.sambungan.Add(1)
				n := p.kini.Add(1)
				for x := p.puncak.Load(); n > x && !p.puncak.CompareAndSwap(x, n); x = p.puncak.Load() {
				}
				p.satu(c.(*net.UnixConn))
				p.kini.Add(-1)
			}
		}()
	}
}

func (p *pekerjaTiru) satu(c *net.UnixConn) {
	defer c.Close()
	k := make([]byte, 8)
	rekaman := func() (jenis byte, isi []byte, err error) {
		if _, err = io.ReadFull(c, k); err != nil {
			return 0, nil, err
		}
		jenis, isi = k[1], make([]byte, binary.BigEndian.Uint16(k[4:]))
		_, err = io.ReadFull(c, isi)
		return jenis, isi, err
	}
	for n := int32(1); ; n++ {
		jenis, isi, err := rekaman()
		for err == nil && jenis == cgiMasuk && len(isi) == 0 {
			jenis, isi, err = rekaman()
		}
		if err != nil {
			return
		}
		if jenis != cgiMulai {
			panic(fmt.Sprintf("rekaman %d di awal permintaan", jenis))
		}
		tetap, param := isi[2]&1 == 1, ""
		for {
			if jenis, isi, err = rekaman(); err != nil || jenis != cgiParam {
				panic(fmt.Sprintf("rekaman %d %v", jenis, err))
			}
			if len(isi) == 0 {
				break
			}
			param += string(isi)
		}
		_, uri, _ := strings.Cut(param, "REQUEST_URI")
		uri, _, _ = strings.Cut(uri, "QUERY_STRING")
		uri = uri[:len(uri)-2] // dua byte panjang di depan QUERY_STRING
		jawab := func(s string) { _, _ = c.Write(tambahRekaman(nil, cgiKeluar, []byte(s))[:8+len(s)]) }
		jawab("Content-Type: text/plain\r\n\r\n" + uri)
		_, _ = c.Write([]byte{1, cgiSelesai, 0, 1, 0, 8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
		switch uri {
		case "/susul":
			time.Sleep(5 * time.Millisecond)
			jawab("menyasar")
		case "/lama":
			time.Sleep(300 * time.Millisecond)
		case "/putus":
			return
		}
		if !tetap || n == p.maks.Load() { // seperti pm.max_requests: menunggu sampai sambungannya ditutup dari seberang
			_ = c.CloseWrite()
			_, _ = io.Copy(io.Discard, c)
			return
		}
	}
}

func TestSambunganPHP(t *testing.T) {
	t.Parallel()
	s, log := situsUji(t, 1, "web/index.php")
	p := &pekerjaTiru{}
	p.layani(t, s, 1)
	u := s.buka(t)
	cek := func(jalur string) {
		t.Helper()
		if r, isi := minta(t, "GET", u+jalur, nil); r.StatusCode != 200 || isi != jalur {
			t.Errorf("%s: %d %q", jalur, r.StatusCode, isi)
		}
	}
	for i := range 50 {
		cek(fmt.Sprintf("/a%d", i))
	}
	if n := p.sambungan.Load(); n != 1 {
		t.Errorf("50 permintaan memakai %d sambungan", n)
	}
	// Tulisan yang datang sesudah jawabannya selesai tidak boleh masuk ke jawaban berikutnya.
	for i := range 10 {
		cek("/susul")
		time.Sleep(time.Duration(i) * time.Millisecond)
		cek("/a")
	}
	// Pekerja yang sambungannya ditutup sendiri, atau sudah waktunya diganti.
	for range 5 {
		cek("/putus")
		cek("/a")
	}
	s.sapuPHP(0)
	p.maks.Store(3)
	for range 10 {
		cek("/a")
	}
	if n := s.terbuka(); n > 1 {
		t.Errorf("%d sambungan terbuka untuk satu pekerja", n)
	}
	s.sapuPHP(0)
	for n := 0; p.kini.Load() > 0; n++ {
		if time.Sleep(10 * time.Millisecond); n > 200 {
			t.Fatal("pekerja yang menganggur tidak dilepas")
		}
	}
	if x := log.String(); x != "" {
		t.Error(x)
	}
}

// TestBadanTanpaSimpan: sambungan yang membawa isi permintaan tidak boleh dipakai lagi (CVE-2026-129289).
func TestBadanTanpaSimpan(t *testing.T) {
	t.Parallel()
	s, _ := situsUji(t, 1, "web/index.php")
	l, err := net.Listen("unix", s.soket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	simpan := make(chan bool, 9)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				mulai, tetap := false, false
				for k := make([]byte, 8); ; {
					if _, err := io.ReadFull(c, k); err != nil {
						return
					}
					n := int(binary.BigEndian.Uint16(k[4:]))
					isi := make([]byte, n+int(k[6]))
					_, _ = io.ReadFull(c, isi)
					switch {
					case k[1] == cgiMulai:
						mulai, tetap = true, isi[2]&1 == 1
						simpan <- tetap
					case k[1] == cgiMasuk && n == 0 && mulai:
						mulai = false
						_, _ = c.Write(tambahRekaman(nil, cgiKeluar, []byte("Content-Type: text/plain\r\n\r\nok")))
						_, _ = c.Write([]byte{1, cgiSelesai, 0, 1, 0, 8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
						if !tetap {
							return
						}
					}
				}
			}()
		}
	}()
	u := s.buka(t)
	for _, x := range []struct {
		metode string
		besar  int
		mau    bool
	}{{"GET", 0, true}, {"POST", 0, true}, {"POST", 5, false}, {"GET", 5, false}, {"POST", 8400, false}, {"POST", maksBadanRAM + 1, false}, {"GET", 0, true}} {
		if r, isi := minta(t, x.metode, u+"/", strings.NewReader(strings.Repeat("A", x.besar))); r.StatusCode != 200 || isi != "ok" {
			t.Errorf("%d %q", r.StatusCode, isi)
		}
		if y := <-simpan; y != x.mau {
			t.Errorf("%s dengan %d byte: sambungannya disimpan %v", x.metode, x.besar, y)
		}
	}
}

func TestSambunganPHPSibuk(t *testing.T) {
	t.Parallel()
	s, log := situsUji(t, 4, "web/index.php")
	p := &pekerjaTiru{}
	p.maks.Store(25)
	p.layani(t, s, 4)
	u := s.buka(t)
	// Pekerja yang masih sibuk sesudah menjawab tidak menahan permintaan berikutnya.
	for range 3 {
		minta(t, "GET", u+"/lama", nil)
	}
	mulai := time.Now()
	if _, isi := minta(t, "GET", u+"/a", nil); isi != "/a" || time.Since(mulai) > 200*time.Millisecond {
		t.Errorf("%q setelah %v", isi, time.Since(mulai))
	}
	var g sync.WaitGroup
	for i := range 40 {
		g.Go(func() {
			for n := range 50 {
				jalur := fmt.Sprintf("/%d-%d", i, n)
				if n == i {
					jalur = "/susul"
				}
				if r, isi := minta(t, "GET", u+jalur, nil); r.StatusCode != 200 || isi != jalur {
					t.Errorf("%s: %d %q", jalur, r.StatusCode, isi)
				}
			}
		})
	}
	g.Wait()
	if n := p.sambungan.Load(); n > 200 { // 80 karena umurnya habis, dan 40 karena ada tulisan yang menyasar
		t.Errorf("2.000 permintaan memakai %d sambungan", n)
	}
	if n := s.terbuka(); n > 4 {
		t.Errorf("%d sambungan terbuka untuk empat pekerja", n)
	}

	// Kalau semua pekerja masih mengerjakan hal lain, permintaan berikutnya menunggu tanpa membuka sambungan baru.
	p.maks.Store(0)
	s.sapuPHP(0)
	for range 4 {
		g.Go(func() { minta(t, "GET", u+"/lama", nil) })
	}
	g.Wait()
	n := p.sambungan.Load()
	mulai = time.Now()
	if _, isi := minta(t, "GET", u+"/b", nil); isi != "/b" || time.Since(mulai) < 100*time.Millisecond || time.Since(mulai) > time.Second {
		t.Errorf("%q setelah %v", isi, time.Since(mulai))
	}
	if m := p.sambungan.Load(); m != n {
		t.Errorf("membuka %d sambungan baru yang tidak ada pekerjanya", m-n)
	}
	if x := log.String(); x != "" {
		t.Error(x)
	}
}
