package main

import (
	"cmp"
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
	maks                    atomic.Int32  // permintaan untuk satu sambungan. Nol: tanpa batas
	lepas                   chan struct{} // ditunggu pekerja yang sudah menjawab /tahan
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
		case "/tahan":
			<-p.lepas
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
	cek("/a") // di mesin yang sangat sibuk, pekerjanya bisa terlambat menerima sambungan pertama
	awal := p.sambungan.Load()
	for i := range 50 {
		cek(fmt.Sprintf("/a%d", i))
	}
	if n := p.sambungan.Load() - awal; n != 0 {
		t.Errorf("50 permintaan berikutnya membuka %d sambungan lagi", n)
	}
	// Tulisan yang datang sesudah jawabannya selesai tidak boleh masuk ke jawaban berikutnya.
	for i := range 10 {
		cek("/susul")
		time.Sleep(time.Duration(i) * time.Millisecond)
		cek("/a")
	}
	// Selama masih ada sambungan yang disimpan, sapuannya harus sudah dijadwalkan. Sapuan bisa datang selagi pekerjanya ditunggu.
	var g sync.WaitGroup
	for range 3 {
		g.Go(func() { cek("/lama") })
	}
	for range 500 {
		s.sapuPHP(lamaSimpan)
		s.kunciPHP.Lock()
		tertinggal := len(s.php) > 0 && s.sapu == nil
		s.kunciPHP.Unlock()
		if tertinggal {
			t.Error("sambungan yang disimpan tidak akan disapu")
			break
		}
		time.Sleep(time.Millisecond)
	}
	g.Wait()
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
	for n := 0; p.kini.Load() > 0; n++ {
		s.sapuPHP(0) // diulang, karena jawabannya sampai sedikit sebelum sambungannya disimpan
		if time.Sleep(10 * time.Millisecond); n > 200 {
			t.Fatal("pekerja yang menganggur tidak dilepas")
		}
	}
	if x := log.String(); x != "" {
		t.Error(x)
	}
}

// TestBadanTanpaSimpan: sambungan yang membawa isi permintaan hanya dipakai lagi kalau PHP-FPM-nya sudah diperbaiki (CVE-2026-129289).
func TestBadanTanpaSimpan(t *testing.T) {
	t.Parallel()
	for _, x := range []struct {
		jawab string // kosong: pekerjanya mati saat pertama kali ditanya
		aman  bool
	}{{"Content-Type: text/html\r\n\r\n8.3.38", true}, {"Content-Type: text/html\r\n\r\n8.3.36", false}, {"Status: 404 Not Found\r\nContent-Type: text/html\r\n\r\n8.3.38", false}, {"", false}} {
		badanTanpaSimpan(t, x.jawab, x.aman)
	}
}

func badanTanpaSimpan(t *testing.T, versi string, aman bool) {
	s, log := situsUji(t, 1, "web/index.php", "web/blog/wp-cron.php")
	s.amanIsi.Store(nil)
	var ditanya atomic.Int32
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
				mulai, tetap, param := false, false, ""
				for k := make([]byte, 8); ; {
					if _, err := io.ReadFull(c, k); err != nil {
						return
					}
					n := int(binary.BigEndian.Uint16(k[4:]))
					isi := make([]byte, n+int(k[6]))
					_, _ = io.ReadFull(c, isi)
					switch {
					case k[1] == cgiMulai:
						mulai, tetap, param = true, isi[2]&1 == 1, ""
					case k[1] == cgiParam:
						param += string(isi)
					case k[1] == cgiMasuk && n == 0 && mulai:
						mulai = false
						jawab := "Content-Type: text/plain\r\n\r\nok"
						if strings.Contains(param, "AZZURA_VERSI") {
							if ditanya.Add(1) == 1 && versi == "" {
								return
							}
							jawab = cmp.Or(versi, "Content-Type: text/html\r\n\r\n8.3.38")
						} else {
							simpan <- tetap
						}
						_, _ = c.Write(tambahRekaman(nil, cgiKeluar, []byte(jawab)))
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
		metode, jalur string
		besar         int
		mau           bool
	}{{"GET", "/", 0, true}, {"POST", "/", 0, true}, {"POST", "/", maksBadanRAM + 1, false}, {"POST", "/", 5, aman}, {"GET", "/", 5, aman}, {"POST", "/", 8400, aman},
		{"POST", "/", maksBadanRAM + 1, false}, {"POST", "/blog/wp-cron.php?doing_wp_cron=1", 0, false}, {"GET", "/", 0, true}} {
		if r, isi := minta(t, x.metode, u+x.jalur, strings.NewReader(strings.Repeat("A", x.besar))); r.StatusCode != 200 || isi != "ok" {
			t.Errorf("%d %q", r.StatusCode, isi)
		}
		if y := <-simpan; y != x.mau {
			t.Errorf("%s %s dengan %d byte: sambungannya disimpan %v", x.metode, x.jalur, x.besar, y)
		}
	}
	if n := ditanya.Load(); n != 1 {
		t.Errorf("versinya ditanyakan %d kali", n)
	}
	if n := strings.Count(log.String(), "versi PHP tidak bisa ditanyakan"); n > 1 || (n == 0) != strings.HasPrefix(versi, "Content-Type") {
		t.Errorf("log: %s", log)
	}
	if versi == "" { // semenit kemudian
		s.amanIsi.Store(&amanIsi{lagi: time.Now()})
		if r, _ := minta(t, "POST", u+"/", strings.NewReader("A")); r.StatusCode != 200 || !<-simpan || ditanya.Load() != 2 {
			t.Errorf("%d, versinya ditanyakan %d kali", r.StatusCode, ditanya.Load())
		}
	}
}

func TestSambunganPHPSibuk(t *testing.T) {
	t.Parallel()
	s, log := situsUji(t, 4, "web/index.php")
	p := &pekerjaTiru{lepas: make(chan struct{})}
	p.maks.Store(25)
	p.layani(t, s, 4)
	u := s.buka(t)
	mulai := func(jalur string) (selesai chan struct{}) {
		selesai = make(chan struct{})
		go func() {
			defer close(selesai)
			if _, isi := minta(t, "GET", u+jalur, nil); isi != jalur {
				t.Errorf("%s: %q", jalur, isi)
			}
		}()
		return selesai
	}
	tunggu := func(selesai chan struct{}) {
		t.Helper()
		select {
		case <-selesai:
		case <-time.After(maksUji):
			t.Error("tidak dijawab, padahal ada pekerja yang bebas")
		}
	}
	// Pekerja yang masih sibuk sesudah menjawab tidak menahan permintaan berikutnya.
	for range 3 {
		minta(t, "GET", u+"/tahan", nil)
	}
	tunggu(mulai("/a"))
	for range 3 {
		p.lepas <- struct{}{}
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
		g.Go(func() { minta(t, "GET", u+"/tahan", nil) })
	}
	g.Wait()
	n := p.sambungan.Load()
	b := mulai("/b")
	select {
	case <-b:
		t.Error("dijawab, padahal semua pekerja masih sibuk")
	case <-time.After(100 * time.Millisecond):
	}
	for range 4 {
		p.lepas <- struct{}{}
	}
	tunggu(b)
	if m := p.sambungan.Load(); m != n {
		t.Errorf("membuka %d sambungan baru yang tidak ada pekerjanya", m-n)
	}
	if x := log.String(); x != "" {
		t.Error(x)
	}
}
