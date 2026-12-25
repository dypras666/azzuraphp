package main

import (
	"bufio"
	"bytes"
	"cmp"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// mentah adalah satu sambungan TCP yang isinya ditulis langsung oleh ujinya.
type mentah struct {
	net.Conn
	*bufio.Reader
}

func (m mentah) Read(b []byte) (int, error) { return m.Reader.Read(b) }

func sambungMentah(t *testing.T, u string) mentah {
	t.Helper()
	c, err := net.Dial("tcp", strings.TrimPrefix(u, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	return mentah{c, bufio.NewReader(c)}
}

// jawab membaca satu jawaban sampai habis. Isinya bisa dibaca lagi dari r.Body.
func (m mentah) jawab(t *testing.T, metode string) *http.Response {
	t.Helper()
	r, err := http.ReadResponse(m.Reader, &http.Request{Method: metode})
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	r.Body = io.NopCloser(bytes.NewReader(b))
	return r
}

func isiJawaban(r *http.Response) string {
	b, _ := io.ReadAll(r.Body)
	return string(b)
}

func (m mentah) tutup(t *testing.T) {
	t.Helper()
	if b, err := io.ReadAll(m.Reader); err != nil || len(b) > 0 {
		t.Errorf("sambungannya harus ditutup: %q %v", b, err)
	}
}

// TestPermintaanMeragukan: yang bisa dibaca dengan dua cara ditolak, dan sambungannya ditutup.
func TestPermintaanMeragukan(t *testing.T) {
	t.Parallel()
	s, _ := situsUji(t, 1, "web/a.txt")
	u := s.buka(t)
	besar := strings.Repeat("a", 1000)
	for _, x := range []struct {
		teks string
		kode int
	}{
		{"GET /a.txt HTTP/1.1\r\n\r\n", 400}, // tanpa Host
		{"GET /a.txt HTTP/1.1\r\nHost: a\r\nHost: a\r\n\r\n", 400},
		{"GET /a.txt HTTP/1.1\r\nHost: a/b\r\n\r\n", 400},
		{"GET /a.txt HTTP/1.1\r\nHost: a b\r\n\r\n", 400},
		{"GET /a.txt HTTP/1.1\r\nHost: a:b\r\n\r\n", 400},
		{"GET /a.txt HTTP/1.1\r\nHost: a:1:2\r\n\r\n", 400},
		{"GET /a.txt HTTP/1.1\r\nHost: a%\r\n\r\n", 400},
		{"GET /a.txt HTTP/1.1\r\nHost: [a]\r\n\r\n", 400},
		{"GET /a.txt HTTP/1.1\r\nHost: [::1]a\r\n\r\n", 400},
		{"GET /a.txt HTTP/1.1\nHost: a\n\n", 400},
		{"GET /a.txt HTTP/1.1\r\nHost: a\nX: 1\r\n\r\n", 400},
		{"GET /a.txt HTTP/1.1\r\nHost: a\r\nX: 1\r2\r\n\r\n", 400},
		{"GET /a.txt HTTP/1.1\r\nHost: a\r\nX: 1\x002\r\n\r\n", 400},
		{"GET /a.txt HTTP/1.1\r\nHost: a\r\nX : 1\r\n\r\n", 400},
		{"GET /a.txt HTTP/1.1\r\nHost: a\r\n X: 1\r\n\r\n", 400}, // baris lanjutan
		{"GET /a.txt HTTP/1.1\r\nHost: a\r\nX: 1\r\n\tb\r\n\r\n", 400},
		{"GET /a.txt HTTP/1.1\r\nHost: a\r\nX\r\n\r\n", 400},
		{"GET /a.txt HTTP/1.1\r\nHost: a\r\n: 1\r\n\r\n", 400},
		{"GET /a.txt HTTP/1.1\r\nHost: a\r\nX\xc3\xa9: 1\r\n\r\n", 400},
		{"GET  /a.txt HTTP/1.1\r\nHost: a\r\n\r\n", 400},
		{"GET /a.txt  HTTP/1.1\r\nHost: a\r\n\r\n", 400},
		{"GET /a.txt\r\nHost: a\r\n\r\n", 400},
		{"GET /a b HTTP/1.1\r\nHost: a\r\n\r\n", 400},
		{"GET a.txt HTTP/1.1\r\nHost: a\r\n\r\n", 400},
		{"GET /%zz HTTP/1.1\r\nHost: a\r\n\r\n", 400},
		{"GET /%4 HTTP/1.1\r\nHost: a\r\n\r\n", 400},
		{"GET /a%00.txt HTTP/1.1\r\nHost: a\r\n\r\n", 400},
		{"G@T /a.txt HTTP/1.1\r\nHost: a\r\n\r\n", 400},
		{"GET ftp://a/a.txt HTTP/1.1\r\nHost: a\r\n\r\n", 400},
		{"GET http:///a.txt HTTP/1.1\r\nHost: a\r\n\r\n", 400},
		{"GET http://x@a/a.txt HTTP/1.1\r\nHost: a\r\n\r\n", 400},
		{"CONNECT a:443 HTTP/1.1\r\nHost: a\r\n\r\n", 400},
		{"GET /a.txt HTTP/2.0\r\nHost: a\r\n\r\n", 505},
		{"PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n", 505},
		{"GET /a.txt http/1.1\r\nHost: a\r\n\r\n", 400},
		{"POST /a.txt HTTP/1.1\r\nHost: a\r\nContent-Length: 3\r\nContent-Length: 3\r\n\r\nabc", 400},
		{"POST /a.txt HTTP/1.1\r\nHost: a\r\nContent-Length: 3, 3\r\n\r\nabc", 400},
		{"POST /a.txt HTTP/1.1\r\nHost: a\r\nContent-Length: +3\r\n\r\nabc", 400},
		{"POST /a.txt HTTP/1.1\r\nHost: a\r\nContent-Length: 0x3\r\n\r\nabc", 400},
		{"POST /a.txt HTTP/1.1\r\nHost: a\r\nContent-Length: -1\r\n\r\nabc", 400},
		{"POST /a.txt HTTP/1.1\r\nHost: a\r\nContent-Length:\r\n\r\nabc", 400},
		{"POST /a.txt HTTP/1.1\r\nHost: a\r\nContent-Length: 99999999999999999999\r\n\r\nabc", 400},
		{"POST /a.txt HTTP/1.1\r\nHost: a\r\nContent-Length: 3\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n", 400},
		{"POST /a.txt HTTP/1.1\r\nHost: a\r\nTransfer-Encoding: chunked\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n", 400},
		{"POST /a.txt HTTP/1.1\r\nHost: a\r\nTransfer-Encoding: gzip, chunked\r\n\r\n0\r\n\r\n", 501},
		{"POST /a.txt HTTP/1.1\r\nHost: a\r\nTransfer-Encoding: xchunked\r\n\r\n0\r\n\r\n", 501},
		{"POST /a.txt HTTP/1.1\r\nHost: a\r\nTransfer-Encoding: chun\u212aed\r\n\r\n0\r\n\r\n", 501}, // huruf K dari Unicode
		{"POST /a.txt HTTP/1.0\r\nHost: a\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n", 400},
		{"POST /a.txt HTTP/1.1\r\nHost: a\r\nExpect: lain\r\n\r\n", 417},
		{"GET /" + strings.Repeat(besar, 40) + " HTTP/1.1\r\nHost: a\r\n\r\n", 431},
		{"GET /a.txt HTTP/1.1\r\nHost: a\r\n" + strings.Repeat("X: 1\r\n", maksBaris+1) + "\r\n", 431},
	} {
		c := sambungMentah(t, u)
		_, _ = c.Write([]byte(x.teks + "GET /a.txt HTTP/1.1\r\nHost: a\r\n\r\n")) // yang diselipkan tidak boleh dijawab
		r := c.jawab(t, "GET")
		if r.StatusCode != x.kode || !r.Close {
			t.Errorf("%.80q: %d, harusnya %d", x.teks, r.StatusCode, x.kode)
		}
		c.tutup(t)
	}
}

// TestSambungan: satu sambungan dipakai untuk banyak permintaan, termasuk yang dikirim sekaligus.
func TestSambungan(t *testing.T) {
	t.Parallel()
	s, _ := situsUji(t, 2, "web/index.php", "web/a.txt")
	s.tiruFPM(t, func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if r.URL.Path == "/panjang" {
			_, _ = w.Write(bytes.Repeat([]byte("x"), 100_000))
			return
		}
		fmt.Fprintf(w, "%s %s %d %q %v", r.Method, r.URL.RequestURI(), r.ContentLength, b, err)
	})
	c := sambungMentah(t, s.buka(t))
	kirim := func(l ...string) {
		t.Helper()
		if _, err := c.Write([]byte(strings.Join(l, ""))); err != nil {
			t.Fatal(err)
		}
	}
	cek := func(metode string, kode int, mau string) {
		t.Helper()
		if r := c.jawab(t, metode); r.StatusCode != kode || isiJawaban(r) != mau || r.Header.Get("Date") == "" || r.Close {
			t.Errorf("%d %v, harusnya %d %q", r.StatusCode, r, kode, mau)
		}
	}
	const a, isiA = "GET /a.txt HTTP/1.1\r\nHost: a\r\n\r\n", "isi web/a.txt"
	kirim(a, a, "\r\n", a) // baris kosong di antaranya dibiarkan
	for range 3 {
		cek("GET", 200, isiA)
	}
	kirim("POST /x?1 HTTP/1.1\r\nHost: a\r\nContent-Length: 5\r\n\r\nhalo\n", "HEAD /y HTTP/1.1\r\nhost: a\r\n\r\n", "POST /z HTTP/1.1\r\nHOST: a\r\nContent-Length: 0\r\n\r\n", a)
	cek("POST", 200, `POST /x?1 5 "halo\n" <nil>`)
	cek("HEAD", 200, "")
	cek("POST", 200, `POST /z 0 "" <nil>`)
	cek("GET", 200, isiA)

	// Kepala yang datang sedikit demi sedikit, dan nama situs di alamatnya.
	for _, x := range strings.SplitAfter("GET http://b.test/b?c HTTP/1.1\r\nHost: a\r\nX: 1\r\n\r\n", "\r") {
		kirim(x)
		time.Sleep(5 * time.Millisecond)
	}
	cek("GET", 200, `GET /b?c 0 "" <nil>`)

	// Kiriman berpotongan, dengan tambahan yang boleh ada menurut aturannya.
	potong := "POST /p HTTP/1.1\r\nHost: a\r\nTransfer-Encoding: Chunked\r\n\r\n"
	kirim(potong, "4;x=y\r\nabcd\r\n00A\r\n0123456789\r\n0\r\nX-Ekor: 1\r\n\r\n", a)
	cek("POST", 200, `POST /p 14 "abcd0123456789" <nil>`)
	cek("GET", 200, isiA)
	for x := range strings.SplitSeq(potong+"3\r\nabc\r\n0\r\n\r\n", "") {
		kirim(x)
	}
	cek("POST", 200, `POST /p 3 "abc" <nil>`)

	// Kiriman yang tidak dipakai jawabannya dibuang, dan tidak dikira permintaan berikutnya.
	kirim("POST /a.txt HTTP/1.1\r\nHost: a\r\nContent-Length: ", fmt.Sprint(len(a)), "\r\n\r\n", a, a)
	cek("POST", 405, "Alamat ini hanya bisa dibaca.\n")
	cek("GET", 200, isiA)

	// Pengunjung yang menunggu izin baru mengirim isinya setelah diizinkan.
	kirim("POST /i HTTP/1.1\r\nHost: a\r\nExpect: 100-continue\r\nContent-Length: 2\r\n\r\n")
	if r := c.jawab(t, "POST"); r.StatusCode != 100 {
		t.Fatalf("%d", r.StatusCode)
	}
	kirim("ok")
	cek("POST", 200, `POST /i 2 "ok" <nil>`)

	// Yang panjangnya tidak diketahui dikirim berpotongan.
	kirim("GET /panjang HTTP/1.1\r\nHost: a\r\n\r\n")
	if r := c.jawab(t, "GET"); r.ContentLength != -1 || !slices.Equal(r.TransferEncoding, []string{"chunked"}) || len(isiJawaban(r)) != 100_000 {
		t.Errorf("%+v", r)
	}
	kirim("GET /a.txt HTTP/1.1\r\nHost: a\r\nConnection: x, Close\r\n\r\n")
	if r := c.jawab(t, "GET"); r.StatusCode != 200 || !r.Close {
		t.Errorf("%+v", r)
	}
	c.tutup(t)
}

// TestSambunganPutus: keadaan yang membuat sambungannya tidak bisa dipakai lagi.
func TestSambunganPutus(t *testing.T) {
	t.Parallel()
	s, log := situsUji(t, 2, "web/index.php", "web/a.txt")
	s.tiruFPM(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/kurang":
			w.Header().Set("Content-Length", "10")
			_, _ = w.Write([]byte("abc"))
		case "/lebih":
			w.Header().Set("Content-Length", "3")
			_, _ = w.Write([]byte("abcdef"))
		default:
			_, _ = w.Write(bytes.Repeat([]byte("x"), 100_000))
		}
	})
	u := s.buka(t)
	for _, x := range []struct {
		nama, teks string
		kode       int
		isi        string
	}{
		{"HTTP/1.0", "GET /a.txt HTTP/1.0\r\n\r\n", 200, "isi web/a.txt"},
		{"HTTP/1.0 yang panjangnya tidak diketahui", "GET /panjang HTTP/1.0\r\nConnection: keep-alive\r\n\r\n", 200, strings.Repeat("x", 100_000)},
		{"izin yang tidak pernah diberikan", "POST /a.txt HTTP/1.1\r\nHost: a\r\nExpect: 100-continue\r\nContent-Length: 2\r\n\r\n", 405, "Alamat ini hanya bisa dibaca.\n"},
		{"kiriman yang terlalu banyak untuk dibuang", "POST /a.txt HTTP/1.1\r\nHost: a\r\nContent-Length: 1000000\r\n\r\nabc", 405, "Alamat ini hanya bisa dibaca.\n"},
		{"kiriman berpotongan yang tidak dibaca", "POST /a.txt HTTP/1.1\r\nHost: a\r\nTransfer-Encoding: chunked\r\n\r\n26\r\nGET /a.txt HTTP/1.1\r\nHost: menyusup\r\n\r\n\r\n0\r\n\r\nGET /a.txt HTTP/1.1\r\nHost: a\r\n\r\n", 405, "Alamat ini hanya bisa dibaca.\n"},
		{"potongan yang salah", "POST /b HTTP/1.1\r\nHost: a\r\nTransfer-Encoding: chunked\r\n\r\n3\r\nabcd\r\n0\r\n\r\n", 400, "Kiriman terputus.\n"},
		{"potongan dengan baris yang salah", "POST /b HTTP/1.1\r\nHost: a\r\nTransfer-Encoding: chunked\r\n\r\n3\nabc\r\n0\r\n\r\n", 400, "Kiriman terputus.\n"},
		{"potongan bertanda", "POST /b HTTP/1.1\r\nHost: a\r\nTransfer-Encoding: chunked\r\n\r\n+3\r\nabc\r\n0\r\n\r\n", 400, "Kiriman terputus.\n"},
		{"potongan tanpa ukuran", "POST /b HTTP/1.1\r\nHost: a\r\nTransfer-Encoding: chunked\r\n\r\n;a\r\nabc\r\n0\r\n\r\n", 400, "Kiriman terputus.\n"},
		{"potongan yang terlalu besar", "POST /b HTTP/1.1\r\nHost: a\r\nTransfer-Encoding: chunked\r\n\r\nfffffffffffffffff\r\nabc\r\n0\r\n\r\n", 400, "Kiriman terputus.\n"},
		{"baris ukuran yang terlalu panjang", "POST /b HTTP/1.1\r\nHost: a\r\nTransfer-Encoding: chunked\r\n\r\n3;" + strings.Repeat("a", 9000) + "\r\nabc\r\n0\r\n\r\n", 400, "Kiriman terputus.\n"},
		{"PHP menulis lebih banyak daripada yang disebutnya", "GET /lebih HTTP/1.1\r\nHost: a\r\n\r\n", 200, "abc"},
	} {
		c := sambungMentah(t, u)
		_, _ = c.Write([]byte(x.teks))
		if r := c.jawab(t, "GET"); r.StatusCode != x.kode || isiJawaban(r) != x.isi || !r.Close && !strings.HasPrefix(x.nama, "PHP") {
			t.Errorf("%s: %+v", x.nama, r)
		}
		c.tutup(t)
	}
	c := sambungMentah(t, u)
	_, _ = c.Write([]byte("GET /kurang HTTP/1.1\r\nHost: a\r\n\r\n"))
	r, err := http.ReadResponse(c.Reader, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(r.Body); err != io.ErrUnexpectedEOF || string(b) != "abc" {
		t.Errorf("jawaban yang kurang harus terlihat putus: %q %v", b, err)
	}
	if strings.Contains(log.String(), "galat di dalam program") {
		t.Error(log)
	}

	// Sambungan HTTP/1.0 bisa dipakai lagi kalau diminta.
	c = sambungMentah(t, u)
	for range 2 {
		_, _ = c.Write([]byte("GET /a.txt HTTP/1.0\r\nConnection: Keep-Alive\r\n\r\n"))
		if r := c.jawab(t, "GET"); r.Proto != "HTTP/1.0" || r.Header.Get("Connection") != "keep-alive" || isiJawaban(r) != "isi web/a.txt" {
			t.Errorf("%+v", r)
		}
	}
}

// TestKirimanLambat: yang terus mengalir tetap diterima walaupun lama, sedangkan yang sengaja menetes diputus.
func TestKirimanLambat(t *testing.T) {
	semula := lamaKiriman
	t.Cleanup(func() { lamaKiriman = semula }) // didaftarkan sebelum pelayannya dibuka, jadi berjalan sesudah pelayannya berhenti
	lamaKiriman = 600 * time.Millisecond
	s, _ := situsUji(t, 1, "web/index.php")
	s.tiruFPM(t, func(w http.ResponseWriter, r *http.Request) {
		n, err := io.Copy(io.Discard, r.Body)
		fmt.Fprint(w, n, err)
	})
	u := s.buka(t)
	for _, x := range []struct {
		potong, kode int
		isi          string
	}{{16 << 10, 200, "327680 <nil>"}, {10, 400, "Kiriman terputus.\n"}} {
		c, mulai := sambungMentah(t, u), time.Now()
		fmt.Fprintf(c.Conn, "POST / HTTP/1.1\r\nHost: a\r\nContent-Length: %d\r\n\r\n", 20*x.potong)
		go func() {
			for range 20 {
				if time.Sleep(60 * time.Millisecond); time.Since(mulai) < 5*time.Second {
					_, _ = c.Conn.Write(make([]byte, x.potong))
				}
			}
		}()
		if r := c.jawab(t, "POST"); r.StatusCode != x.kode || isiJawaban(r) != x.isi || time.Since(mulai) < lamaKiriman {
			t.Errorf("%d byte tiap 60 ms: %d setelah %v", x.potong, r.StatusCode, time.Since(mulai))
		}
	}
}

// TestSambunganPenuh: kalau batasnya tercapai, yang menganggur mengalah, dan yang sedang dilayani tidak diputus.
func TestSambunganPenuh(t *testing.T) {
	t.Parallel()
	s, _ := situsUji(t, 1, "web/index.php", "web/a.txt")
	s.tiruFPM(t, func(w http.ResponseWriter, r *http.Request) { n, _ := io.Copy(io.Discard, r.Body); fmt.Fprint(w, n) })
	u := s.lewat(t, "", 3)
	baca := func(c mentah) {
		t.Helper()
		_, _ = c.Write([]byte("GET /a.txt HTTP/1.1\r\nHost: a\r\n\r\n"))
		if r := c.jawab(t, "GET"); r.StatusCode != 200 {
			t.Errorf("%+v", r)
		}
	}
	for range 10 { // masing-masing dibiarkan terbuka sesudah dijawab
		baca(sambungMentah(t, u))
	}
	var sibuk []mentah
	for range 3 {
		c := sambungMentah(t, u)
		_, _ = c.Write([]byte("POST / HTTP/1.1\r\nHost: a\r\nContent-Length: 4\r\n\r\nab"))
		sibuk = append(sibuk, c)
	}
	time.Sleep(300 * time.Millisecond) // semuanya sudah diterima, dan yang menganggur sudah diputus
	baru, dapat := sambungMentah(t, u), make(chan bool)
	go func() { baca(baru); close(dapat) }()
	select {
	case <-dapat:
		t.Error("batasnya dilewati")
	case <-time.After(200 * time.Millisecond):
	}
	for _, c := range sibuk {
		_, _ = c.Write([]byte("cd"))
		if r := c.jawab(t, "POST"); r.StatusCode != 200 || isiJawaban(r) != "4" {
			t.Errorf("%+v", r)
		}
	}
	<-dapat
}

// TestRAMSambungan: kiriman yang berhenti di tengah jalan tidak menahan banyak RAM, sebanyak apa pun sambungannya.
func TestRAMSambungan(t *testing.T) {
	s, _ := situsUji(t, 1, "web/index.php")
	u := s.buka(t)
	ukur := func() int64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc + m.StackInuse)
	}
	const banyak = 100
	for _, x := range []struct {
		kuki, panjang, kirim, maks int
	}{{100, 65_536, 1_000, 40 << 10}, {20 << 10, 65_000, 64_000, 160 << 10}, {32<<10 - 100, 65_536, 65_535, 160 << 10}, {32<<10 - 100, -1, 65_535, 160 << 10}, {20 << 10, 1_000_000, 100_000, 120 << 10}} {
		teks := "POST / HTTP/1.1\r\nHost: a\r\nCookie: " + strings.Repeat("a", x.kuki) + "\r\n"
		if x.panjang < 0 {
			teks += fmt.Sprintf("Transfer-Encoding: chunked\r\n\r\n%x\r\n", x.kirim+1)
		} else {
			teks += fmt.Sprintf("Content-Length: %d\r\n\r\n", x.panjang)
		}
		teks += strings.Repeat("x", x.kirim)
		awal := ukur()
		var l []mentah
		for range banyak {
			c := sambungMentah(t, u)
			_, _ = io.WriteString(c.Conn, teks)
			l = append(l, c)
		}
		time.Sleep(500 * time.Millisecond)
		n := int((ukur() - awal) / banyak)
		for i := 0; i < 40 && n > x.maks; i++ { // disknya bisa sedang lambat
			time.Sleep(250 * time.Millisecond)
			n = int((ukur() - awal) / banyak)
		}
		if t.Logf("%d dari %d byte: %d KB untuk satu sambungan", x.kirim, x.panjang, n>>10); n > x.maks {
			t.Errorf("harusnya paling banyak %d KB", x.maks>>10)
		}
		for _, c := range l {
			_ = c.Close()
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// TestBerkas membandingkan jawaban untuk berkas biasa dengan http.ServeContent.
func TestBerkas(t *testing.T) {
	t.Parallel()
	s, _ := situsUji(t, 1, "web/a.txt", "web/kosong.txt", "web/besar.bin")
	waktu := time.Date(2026, 5, 6, 7, 8, 9, 123456789, time.UTC)
	isi := map[string][]byte{"a.txt": []byte("0123456789"), "kosong.txt": nil, "besar.bin": bytes.Repeat([]byte("0123456789abcdef"), 100_000)}
	for n, b := range isi {
		f := filepath.Join(filepath.FromSlash(s.folder), n)
		if err := cmp.Or(os.WriteFile(f, b, 0o644), os.Chtimes(f, waktu, waktu)); err != nil {
			t.Fatal(err)
		}
	}
	etag := map[string]string{}
	banding := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := r.URL.Path[1:]
		w.Header().Set("Etag", etag[n])
		w.Header().Set("Content-Type", (&aturan{}).jenis2(n))
		http.ServeContent(w, r, "", waktu, bytes.NewReader(isi[n]))
	}))
	defer banding.Close()
	u := s.buka(t)
	for n := range isi {
		r, _ := minta(t, "HEAD", u+"/"+n, nil)
		if etag[n] = r.Header.Get("Etag"); etag[n] == "" || r.ContentLength != int64(len(isi[n])) {
			t.Fatalf("%s: %+v", n, r)
		}
	}
	const pas, lama, baru = "Wed, 06 May 2026 07:08:09 GMT", "Wed, 06 May 2026 07:08:08 GMT", "Wed, 06 May 2026 07:08:10 GMT"
	kepala := [][]string{nil, {"If-None-Match", "{e}"}, {"If-None-Match", `"x", W/{e}`}, {"If-None-Match", `"x"`}, {"If-None-Match", "*"},
		{"If-Modified-Since", pas}, {"If-Modified-Since", lama}, {"If-Modified-Since", baru}, {"If-Modified-Since", "kapan"}, {"If-Modified-Since", pas, "If-None-Match", `"x"`},
		{"If-Match", "{e}"}, {"If-Match", `"x"`}, {"If-Match", "*"}, {"If-Match", "W/{e}"}, {"If-Unmodified-Since", lama}, {"If-Unmodified-Since", pas},
		{"Range", "bytes=0-0"}, {"Range", "bytes=2-5"}, {"Range", "bytes=5-"}, {"Range", "bytes=-3"}, {"Range", "bytes=-99999999"}, {"Range", "bytes=3-99999999"}, {"Range", "bytes=99999999-"},
		{"Range", "bytes=40000-1500000"}, {"Range", "bytes=1-2", "If-Range", "{e}"}, {"Range", "bytes=1-2", "If-Range", `"x"`},
		{"Range", "bytes=1-2", "If-Range", pas}, {"Range", "bytes=1-2", "If-Range", lama}, {"Range", "bytes=1-2", "If-None-Match", "{e}"}}
	for n := range isi {
		for _, metode := range []string{"GET", "HEAD"} {
			for _, k := range kepala {
				if len(k) > 0 && k[0] == "Range" && (metode == "HEAD" || len(isi[n]) == 0 && strings.HasPrefix(k[1], "bytes=-")) {
					continue // Range hanya berlaku untuk GET, dan net/http salah menjawab bagian akhir berkas kosong
				}
				k = slices.Clone(k)
				for i := range k {
					k[i] = strings.ReplaceAll(k[i], "{e}", etag[n])
				}
				a, isiA := minta(t, metode, u+"/"+n, nil, k...)
				b, isiB := minta(t, metode, banding.URL+"/"+n, nil, k...)
				if a.StatusCode != b.StatusCode || a.StatusCode < 400 && (isiA != isiB || a.ContentLength != b.ContentLength) {
					t.Errorf("%s %s %q: %d dengan %d byte, harusnya %d dengan %d byte", metode, n, k, a.StatusCode, len(isiA), b.StatusCode, len(isiB))
				}
				for _, x := range []string{"Etag", "Last-Modified", "Content-Range", "Accept-Ranges", "Content-Type"} {
					if a.StatusCode < 400 && a.Header.Get(x) != b.Header.Get(x) {
						t.Errorf("%s %s %q: %s %q, harusnya %q", metode, n, k, x, a.Header.Get(x), b.Header.Get(x))
					}
				}
			}
		}
	}
	// Beberapa bagian sekaligus dan permintaan yang salah dijawab dengan seluruh berkasnya.
	for _, x := range []string{"bytes=0-1,3-4", "bytes=5-2", "bytes=a-b", "bytes=-", "bytes=", "baris=1-2"} {
		if r, b := minta(t, "GET", u+"/a.txt", nil, "Range", x); r.StatusCode != 200 || b != "0123456789" {
			t.Errorf("%s: %d %q", x, r.StatusCode, b)
		}
	}
}

func (a *aturan) jenis2(nama string) string {
	x, _ := a.jenisBerkas(nama)
	return x
}

// FuzzPermintaan: yang diterima harus dibaca sama persis oleh net/http.
func FuzzPermintaan(f *testing.F) {
	for _, x := range []string{"GET / HTTP/1.1\r\nHost: a\r\n", "POST /a%20b?c=%zz#d HTTP/1.0\r\nContent-Length: 12\r\nA: b\r\na:\tc \r\n", "GET http://a.b:80/c?d HTTP/1.1\r\nHost: x\r\nConnection: close, x\r\n",
		"PUT //a/../b HTTP/1.1\r\nhost: [::1]:80\r\nTransfer-Encoding: chunked\r\nExpect: 100-continue\r\n", "OPTIONS * HTTP/1.1\r\nHost:\r\nCookie: a=1\r\nCookie: b=2\r\n"} {
		f.Add(x)
	}
	f.Fuzz(func(t *testing.T, teks string) {
		if strings.Contains(teks, "\r\n\r\n") || !strings.HasSuffix(teks, "\r\n") || strings.HasPrefix(teks, "\r\n") || strings.Contains(strings.ReplaceAll(teks, "\r\n", ""), "\n") {
			return // tidak pernah sampai ke pengurai
		}
		var r permintaan
		if r.urai(teks) != 0 {
			return
		}
		b, err := http.ReadRequest(bufio.NewReader(strings.NewReader(teks + "\r\n")))
		if err != nil {
			t.Fatalf("net/http menolak %q: %v", teks, err)
		}
		if r.metode != b.Method || r.alamat != b.RequestURI || r.protokol != b.Proto || r.args != b.URL.RawQuery || r.host != b.Host || r.panjang != b.ContentLength || r.tutup != b.Close {
			t.Errorf("%q:\n%+v\n%+v", teks, r, b)
		}
		if mau := cmp.Or(b.URL.Path, "/"); r.jalur != mau {
			t.Errorf("%q: %q, harusnya %q", teks, r.jalur, mau)
		}
		for _, x := range r.kepala {
			if mau := b.Header.Values(x.nama); !slices.Equal(r.kepala.semua(x.nama), mau) {
				t.Errorf("%q: %s %q, harusnya %q", teks, x.nama, r.kepala.semua(x.nama), mau)
			}
		}
	})
}

// kepalaPeramban adalah kepala yang lazim dikirim peramban lewat Cloudflare Tunnel.
const kepalaPeramban = "GET /produk/12?warna=biru HTTP/1.1\r\nHost: toko.test\r\nUser-Agent: Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Mobile Safari/537.36\r\n" +
	"Accept: text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8\r\nAccept-Encoding: gzip, br\r\nAccept-Language: id-ID,id;q=0.9,en;q=0.8\r\nCache-Control: max-age=0\r\n" +
	"Cdn-Loop: cloudflare; loops=1\r\nCf-Connecting-Ip: 203.0.113.7\r\nCf-Ipcountry: ID\r\nCf-Ray: 8f1c2d3e4a5b6c7d-CGK\r\nCf-Visitor: {\"scheme\":\"https\"}\r\nCf-Warp-Tag-Id: 00000000-0000-0000-0000-000000000000\r\n" +
	"Connection: keep-alive\r\nCookie: sesi=0123456789abcdef0123456789abcdef; tema=gelap\r\nDnt: 1\r\nPriority: u=0, i\r\nReferer: https://toko.test/\r\nSec-Ch-Ua: \"Chromium\";v=\"143\"\r\n" +
	"Sec-Ch-Ua-Mobile: ?1\r\nSec-Ch-Ua-Platform: \"Android\"\r\nSec-Fetch-Dest: document\r\nSec-Fetch-Mode: navigate\r\nSec-Fetch-Site: same-origin\r\nSec-Fetch-User: ?1\r\nUpgrade-Insecure-Requests: 1\r\n" +
	"X-Forwarded-For: 203.0.113.7\r\nX-Forwarded-Proto: https\r\n"

// BenchmarkSatuPermintaan mengukur pekerjaan untuk satu halaman PHP, tanpa jaringan dan PHP-nya.
func BenchmarkSatuPermintaan(b *testing.B) {
	s := &situs{folder: filepath.ToSlash(b.TempDir()), log: io.Discard}
	tulisBerkas(b, s.folder+"/index.php", "")
	tulisBerkas(b, s.folder+"/.htaccess", "RewriteEngine On\nRewriteCond %{REQUEST_FILENAME} !-f\nRewriteRule ^ index.php [L]\n")
	const kepalaJawaban = "X-Powered-By: PHP/8.3\r\nCache-Control: no-store\r\nServer-Timing: total;dur=12.3, db;dur=9.8, kueri;dur=8\r\nContent-type: application/json; charset=utf-8\r\n\r\n"
	r, tempat := permintaan{ip: "127.0.0.1", port: "1234", sini: "127.0.0.1", portSini: "80"}, make([]byte, 0, 8<<10)
	k := &sambungan{p: &pelayan{}}
	k.j.k, k.j.r = k, &r
	bagian := func(nama string, f func()) {
		b.Run(nama, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				f()
			}
		})
	}
	var t tujuan
	urai := func() { r.urai(kepalaPeramban) }
	cari := func() {
		jalur := rapikan(r.jalur)
		p := &putaran{s: s, r: &r, asal: asalnya(&r), jejak: s.telusuri(jalur), ditelusuri: true}
		t = p.jalankan(jalur, r.args, 200)
		t.env, t.aturan, t.asal = p.env, p.at, &p.asal
	}
	param := func() { tempat = s.param(tempat[:0], &r, &t, 0) }
	balas := func() { k.j.siapkan(); status, _, _ := kepalaPHP(&k.j.kepala, kepalaJawaban); k.j.susun(status, 1000) }
	bagian("urai", urai)
	bagian("cari", cari)
	bagian("param", param)
	bagian("balas", balas)
	bagian("semua", func() { urai(); cari(); param(); balas() })
}
