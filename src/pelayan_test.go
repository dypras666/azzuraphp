package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/fcgi"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// situsUji membuat folder web dengan isi tertentu. PHP-FPM-nya ditiru di soket itu.
func situsUji(t *testing.T, pekerja int, isi ...string) (*situs, *catatanUji) {
	t.Helper()
	d, err := os.MkdirTemp("", "php") // nama soket paling panjang 107 huruf, jadi bukan t.TempDir
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	for _, n := range append(isi, "tmp/ada") {
		f := filepath.Join(d, filepath.FromSlash(n))
		if err := errors.Join(os.MkdirAll(filepath.Dir(f), 0o755), os.WriteFile(f, []byte("isi "+n), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	log := &catatanUji{}
	s := &situs{folder: filepath.ToSlash(filepath.Join(d, "web")), soket: filepath.Join(d, "s"), sementara: filepath.Join(d, "tmp"), maksUnggah: 100 << 20, pekerja: make(chan struct{}, pekerja), log: log}
	s.amanIsi.Store(new(amanIsi)) // PHP tiruan tidak ditanyai versinya
	return s, log
}

func (s *situs) buka(t *testing.T) (alamat string) {
	t.Helper()
	return s.lewat(t, "")
}

// lewat membuka pintu yang pengunjungnya terlihat datang dari alamat tertentu. maks: batas sambungannya.
func (s *situs) lewat(t *testing.T, dari string, maks ...int) (alamat string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	alamat = "http://" + l.Addr().String()
	if dari != "" {
		l = pintuLain{l, net.TCPAddrFromAddrPort(netip.MustParseAddrPort(dari))}
	}
	p := buatPelayan(s, l)
	p.maks = append(maks, 0)[0]
	selesai := make(chan error, 1)
	go func() { selesai <- p.layani() }()
	t.Cleanup(func() {
		p.hentikan(time.Minute) // disknya bisa sedang lambat
		if err := <-selesai; err != nil || len(p.semua) > 0 {
			t.Errorf("pelayan berhenti dengan %v, sambungan tertinggal %d", err, len(p.semua))
		}
		s.sapuPHP(0)
		if s.bukaPHP != 0 {
			t.Errorf("%d sambungan ke PHP tertinggal", s.bukaPHP)
		}
	})
	return alamat
}

type pintuLain struct {
	net.Listener
	dari net.Addr
}

type tamuLain struct {
	*net.TCPConn
	dari net.Addr
}

func (p pintuLain) Accept() (net.Conn, error) {
	c, err := p.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return tamuLain{c.(*net.TCPConn), p.dari}, nil
}

func (c tamuLain) RemoteAddr() net.Addr { return c.dari }

func tulisRekaman(b *bytes.Buffer, jenis byte, isi []byte) { b.Write(tambahRekaman(nil, jenis, isi)) }

// tiruFPM melayani soketnya dengan FastCGI bawaan Go, jadi yang diuji bukan kode ini melawan dirinya sendiri.
func (s *situs) tiruFPM(t *testing.T, f http.HandlerFunc) {
	t.Helper()
	l, err := net.Listen("unix", s.soket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() { _ = fcgi.Serve(l, f) }()
}

// bacaMinta membaca satu permintaan sampai habis, seperti pekerja PHP. Rekaman kosong di depannya dilewati. tetap: sambungannya
// diminta tetap terbuka. Pekerja sungguhan tidak menutupnya tiba-tiba sesudah menjawab, jadi yang tiruan juga tidak boleh.
func bacaMinta(c net.Conn) (param []byte, tetap bool, err error) {
	mulai := false
	for k := make([]byte, 8); ; {
		if _, err = io.ReadFull(c, k); err != nil {
			return nil, false, err
		}
		isi := make([]byte, int(binary.BigEndian.Uint16(k[4:]))+int(k[6]))
		if _, err = io.ReadFull(c, isi); err != nil {
			return nil, false, err
		}
		isi = isi[:binary.BigEndian.Uint16(k[4:])]
		switch {
		case k[1] == 1:
			mulai, tetap = true, isi[2]&1 == 1
		case k[1] == 4:
			param = append(param, isi...)
		case k[1] == 5 && len(isi) == 0 && mulai:
			return param, tetap, nil
		}
	}
}

// tiruMentah menjawab dengan rekaman yang disusun ujinya. Yang jawabannya tidak lengkap langsung ditutup.
func (s *situs) tiruMentah(t *testing.T, jawab func(b *bytes.Buffer)) {
	t.Helper()
	l, err := net.Listen("unix", s.soket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				for {
					_, tetap, err := bacaMinta(c)
					if err != nil {
						return
					}
					var b bytes.Buffer
					jawab(&b)
					_, _ = c.Write(b.Bytes())
					if !tetap || !bytes.Contains(b.Bytes(), []byte{1, cgiSelesai, 0, 1, 0, 8}) {
						return
					}
				}
			}()
		}
	}()
}

type catatanUji struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (c *catatanUji) Write(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.b.Write(b)
}

func (c *catatanUji) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.b.String()
}

func minta(t *testing.T, metode, alamat string, isi io.Reader, kepala ...string) (*http.Response, string) {
	t.Helper()
	r, err := http.NewRequest(metode, alamat, isi)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(kepala); i += 2 {
		if r.Header[kepala[i]] = []string{kepala[i+1]}; kepala[i] == "Host" { // apa adanya, termasuk nama yang tidak lazim
			r.Host = kepala[i+1]
		}
	}
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(b)
}

func TestCari(t *testing.T) {
	t.Parallel()
	s, _ := situsUji(t, 1, ".env", "web/index.php", "web/info.php", "web/aset/a.css", "web/.env", "web/.git/config", "web/blog/index.php", "web/blog/index.html",
		"web/produk/index.html", "web/kode.phtml", "web/kode.php.bak", "web/Kode.PHP~", "web/lama.inc", "web/.well-known/acme-challenge/kunci", "web/.well-known/.rahasia",
		"web/vendor/a/jalan.php", "web/vendor/a/a.js", "web/vendor/b/index.php", "web/aneh.php/isi.txt",
		"web/composer.json", "web/composer.lock", "web/auth.json", "web/vendor/composer/installed.json", "web/api/auth.json")
	berkas := func(n string) tujuan {
		return tujuan{berkas: filepath.Join(filepath.FromSlash(s.folder), filepath.FromSlash(n))}
	}
	cari := func(jalur string) tujuan {
		if jalur = rapikan(jalur); tertutup(jalur) {
			return tujuan{status: 404}
		}
		x := s.cari(jalur, "a=1", s.telusuri(jalur))
		x.berkas = filepath.FromSlash(x.berkas)
		return x
	}
	for jalur, mau := range map[string]tujuan{
		"/":                                 {skrip: "/index.php"},
		"/index.php":                        {skrip: "/index.php"},
		"/info.php":                         {skrip: "/info.php"},
		"/composer.json":                    {status: 404},
		"/composer.lock":                    {status: 404},
		"/auth.json":                        {status: 404},
		"/api/auth.json":                    berkas("api/auth.json"),
		"/vendor/composer/installed.json":   {status: 404},
		"/info.php/":                        {skrip: "/info.php", sisa: "/"},
		"/info.php/a/b":                     {skrip: "/info.php", sisa: "/a/b"},
		"/index.php/produk/1/":              {skrip: "/index.php", sisa: "/produk/1/"},
		"/produk/baru":                      {skrip: "/index.php"}, // alamat yang diatur kodenya sendiri
		"/aset":                             {skrip: "/index.php"}, // folder tanpa halaman depan: isinya tidak dibeberkan
		"/aset/":                            {skrip: "/index.php"},
		"/aset/a.css":                       berkas("aset/a.css"),
		"/aset/a.css/":                      {skrip: "/index.php"},
		"/blog":                             {status: 301, alih: "/blog/?a=1"},
		"/blog/":                            {skrip: "/blog/index.php"},
		"/produk":                           {status: 301, alih: "/produk/?a=1"},
		"/produk/":                          berkas("produk/index.html"),
		"/aneh.php/isi.txt":                 berkas("aneh.php/isi.txt"),
		"/aneh.php":                         {skrip: "/index.php"}, // folder
		"/wp-login.php":                     {status: 404},
		"/a/xmlrpc.php":                     {status: 404},
		"/.env":                             {status: 404},
		"/../.env":                          {status: 404},
		"/aset/../.env":                     {status: 404},
		"/.git/config":                      {status: 404},
		"/blog/.git/":                       {status: 404},
		"/kode.phtml":                       {status: 404},
		"/kode.php.bak":                     {status: 404},
		"/Kode.PHP~":                        {status: 404},
		"/lama.inc":                         {status: 404},
		"/vendor/a/jalan.php":               {status: 404},
		"/vendor/a/jalan.php/x":             {status: 404},
		"/vendor/b/":                        {status: 404},
		"/vendor/a/a.js":                    berkas("vendor/a/a.js"),
		"/.well-known/acme-challenge/kunci": berkas(".well-known/acme-challenge/kunci"),
		"/.well-known/.rahasia":             {status: 404},
	} {
		if x := cari(jalur); !reflect.DeepEqual(x, mau) {
			t.Errorf("%q: dapat %+v, harusnya %+v", jalur, x, mau)
		}
	}
	if err := os.Remove(filepath.Join(filepath.FromSlash(s.folder), "index.php")); err != nil {
		t.Fatal(err)
	}
	if x := cari("/tidak/ada"); x.status != 404 {
		t.Errorf("tanpa index.php harus tidak ditemukan: %+v", x)
	}
}

func TestPelayan(t *testing.T) {
	t.Parallel()
	s, log := situsUji(t, 2, "web/index.php", "web/info.php", "web/aset/a.css", "web/aset/data")
	besar := bytes.Repeat([]byte("0123456789abcdef"), 40_000) // 640 KB, jauh di atas satu rekaman
	s.tiruFPM(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/besar":
			w.Header().Set("Content-Type", "application/x-uji")
			_, _ = w.Write(besar)
		case "/buat":
			b, err := io.ReadAll(r.Body)
			h := sha256.Sum256(b)
			w.Header()["Set-Cookie"] = []string{"a=1", "b=2"}
			w.Header().Set("Location", "/hasil")
			w.WriteHeader(http.StatusCreated)
			fmt.Fprintf(w, "%s %d %d %x %v", r.Header.Get("Content-Type"), r.ContentLength, len(b), h[:4], err)
		case "/kosong":
			w.WriteHeader(http.StatusNoContent)
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"cgi": fcgi.ProcessEnv(r), "alamat": r.URL.RequestURI(), "host": r.Host, "aman": r.TLS != nil, "dari": r.RemoteAddr, "kepala": r.Header})
		}
	})
	u := s.buka(t)
	lihat := func(isi string) (m struct {
		CGI          map[string]string
		Alamat, Host string
		Aman         bool
		Dari         string
		Kepala       http.Header
	}) {
		if err := json.Unmarshal([]byte(isi), &m); err != nil {
			t.Fatalf("%v: %s", err, isi)
		}
		return m
	}

	r, isi := minta(t, "GET", u+"/info.php/a%20b?x=1&y=%2F", nil, "Cookie", "a=1", "X-Uji", "ya", "X_Real_IP", "192.0.2.1", "X.Real.IP", "192.0.2.1", "Proxy", "http://192.0.2.1")
	m := lihat(isi)
	for k, v := range map[string]string{"SCRIPT_FILENAME": s.folder + "/info.php", "DOCUMENT_ROOT": s.folder, "DOCUMENT_URI": "/info.php/a b", "REDIRECT_STATUS": "200", "SERVER_SOFTWARE": namaPelayan} {
		if m.CGI[k] != v {
			t.Errorf("%s: %q, harusnya %q", k, m.CGI[k], v)
		}
	}
	if r.StatusCode != 200 || !strings.HasPrefix(m.Dari, "127.0.0.1:") || m.Alamat != "/info.php/a%20b?x=1&y=%2F" || m.Host != strings.TrimPrefix(u, "http://") || m.Aman || m.CGI["HTTPS"] != "" {
		t.Errorf("%d %+v", r.StatusCode, m)
	}
	if m.Kepala.Get("X-Uji") != "ya" || m.Kepala.Get("Cookie") != "a=1" || m.Kepala.Get("X-Real-Ip") != "" || m.Kepala.Get("Proxy") != "" || strings.Contains(isi, "192.0.2.1") {
		t.Errorf("kepala: %v", m.Kepala)
	}

	// Lewat Cloudflare Tunnel, yang menghubungi dari mesin yang sama: alamat dan skema aslinya dipakai.
	_, isi = minta(t, "GET", u+"/", nil, "Cf-Connecting-Ip", "203.0.113.7", "X-Forwarded-Proto", "https")
	if m := lihat(isi); m.Dari != "203.0.113.7:0" || !m.Aman || m.CGI["SERVER_PORT"] != "443" {
		t.Errorf("lewat tunnel: %+v", m)
	}
	// Dari mesin lain kepala yang sama bisa dikarang, jadi diabaikan.
	_, isi = minta(t, "GET", s.lewat(t, "192.0.2.9:4321")+"/", nil, "Cf-Connecting-Ip", "203.0.113.7", "X-Forwarded-Proto", "https")
	if m := lihat(isi); m.Dari != "192.0.2.9:4321" || m.Aman {
		t.Errorf("dari mesin lain: %+v", m)
	}
	// Pustaka Go tidak meneruskan PATH_INFO, jadi dicari di isi rekamannya: panjang nama, panjang nilai, lalu keduanya.
	if b := s.param(nil, &permintaan{}, &tujuan{skrip: "/info.php", sisa: "/a b"}, 0); !bytes.Contains(b, []byte("\x09\x04PATH_INFO/a b")) {
		t.Errorf("%q", b)
	}

	for _, n := range []int{0, 10, maksBadanRAM, maksBadanRAM + 1, len(besar)} {
		h := sha256.Sum256(besar[:n])
		r, isi := minta(t, "POST", u+"/buat", bytes.NewReader(besar[:n]), "Content-Type", "text/x-uji")
		if mau := fmt.Sprintf("text/x-uji %d %d %x <nil>", n, n, h[:4]); r.StatusCode != 201 || isi != mau || len(r.Header["Set-Cookie"]) != 2 || r.Header.Get("Location") != "/hasil" {
			t.Errorf("kiriman %d byte: %d %q, harusnya %q", n, r.StatusCode, isi, mau)
		}
	}
	// Panjangnya tidak disebut di depan.
	if r, isi := minta(t, "POST", u+"/buat", io.MultiReader(bytes.NewReader(besar[:100]), bytes.NewReader(besar[:50])), "Content-Type", "x/y"); r.StatusCode != 201 || !strings.HasPrefix(isi, "x/y 150 150 ") {
		t.Errorf("%d %q", r.StatusCode, isi)
	}
	if l, _ := os.ReadDir(s.sementara); len(l) != 1 {
		t.Errorf("kiriman besar tertinggal di disk: %v", l)
	}
	if r, isi := minta(t, "GET", u+"/besar", nil); isi != string(besar) || r.Header.Get("Content-Type") != "application/x-uji" {
		t.Errorf("jawaban besar tidak utuh: %d byte", len(isi))
	}
	if r, isi := minta(t, "HEAD", u+"/besar", nil); r.StatusCode != 200 || isi != "" {
		t.Errorf("%d %q", r.StatusCode, isi)
	}
	if r, _ := minta(t, "GET", u+"/kosong", nil); r.StatusCode != 204 {
		t.Errorf("%d", r.StatusCode)
	}
	if r, _ := minta(t, "GET", u+"/", nil); r.ContentLength <= 0 {
		t.Error("jawaban pendek harus menyebut panjangnya")
	}

	r, isi = minta(t, "GET", u+"/aset/a.css", nil)
	if r.StatusCode != 200 || isi != "isi web/aset/a.css" || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/css") {
		t.Errorf("%d %q %v", r.StatusCode, isi, r.Header)
	}
	if r, _ := minta(t, "GET", u+"/aset/a.css", nil, "If-None-Match", r.Header.Get("Etag")); r.StatusCode != 304 {
		t.Errorf("berkas yang sama tidak perlu dikirim lagi: %d", r.StatusCode)
	}
	if r, _ := minta(t, "GET", u+"/aset/data", nil); r.Header.Get("Content-Type") != "application/octet-stream" {
		t.Errorf("jenis berkas tidak boleh ditebak: %v", r.Header)
	}
	if r, _ := minta(t, "POST", u+"/aset/a.css", nil); r.StatusCode != 405 {
		t.Errorf("%d", r.StatusCode)
	}
	if r, _ := minta(t, "GET", u+"/.env", nil); r.StatusCode != 404 {
		t.Errorf("%d", r.StatusCode)
	}
	x := sambungMentah(t, u)
	fmt.Fprintf(x, "POST /buat HTTP/1.1\r\nHost: a\r\nContent-Length: %d\r\n\r\nabc", s.maksUnggah+1)
	if r := x.jawab(t, "POST"); r.StatusCode != 413 || !r.Close || !strings.Contains(log.String(), "POST /buat: kiriman lebih dari 100 MB") {
		t.Errorf("%d %s", r.StatusCode, log)
	}
}

// TestKirimanDitahan: pengunjung yang membuka banyak kiriman besar lalu menahannya tidak boleh memenuhi disk.
func TestKirimanDitahan(t *testing.T) {
	t.Parallel()
	s, log := situsUji(t, 1, "web/index.php")
	s.maksUnggah = 1 << 20
	s.tiruFPM(t, func(w http.ResponseWriter, r *http.Request) {
		n, err := io.Copy(io.Discard, r.Body)
		fmt.Fprint(w, n, err)
	})
	u := s.buka(t)
	const isi = 900 << 10
	ditampung := func(mau int64) {
		t.Helper()
		for i := 0; s.ditampung.Load() != mau; i++ {
			if time.Sleep(5 * time.Millisecond); i > 2000 {
				t.Fatalf("yang ditampung %d, harusnya %d", s.ditampung.Load(), mau)
			}
		}
	}
	tahan := []mentah{}
	for i := range kaliUnggah {
		x := sambungMentah(t, u)
		fmt.Fprintf(x, "POST /buat HTTP/1.1\r\nHost: a\r\nContent-Length: %d\r\n\r\n%s", isi+1, strings.Repeat("a", isi))
		ditampung(int64(i+1) * isi)
		tahan = append(tahan, x)
	}
	lebih := func() int {
		r, _ := minta(t, "POST", u+"/buat", bytes.NewReader(make([]byte, 1<<20)))
		return r.StatusCode
	}
	if k := lebih(); k != 503 || !strings.Contains(log.String(), "terlalu banyak kiriman besar") {
		t.Errorf("%d %s", k, log)
	}
	ditampung(kaliUnggah * isi)
	fmt.Fprint(tahan[0], "a") // yang sudah ditampung tetap bisa diselesaikan
	if r := tahan[0].jawab(t, "POST"); r.StatusCode != 200 {
		t.Errorf("%d", r.StatusCode)
	}
	if k := lebih(); k != 200 {
		t.Errorf("tempatnya sudah ada lagi: %d", k)
	}
	for _, x := range tahan[1:] {
		x.Close()
	}
	ditampung(0)
}

func TestJawaban(t *testing.T) {
	t.Parallel()
	for nama, x := range map[string]struct {
		jawab        func(b *bytes.Buffer)
		status       int
		isi, catatan string
	}{
		"rekaman lain dilewati": {func(b *bytes.Buffer) {
			tulisRekaman(b, 7, []byte("pesan galat bukan untuk pengunjung"))
			b.Write([]byte{1, cgiKeluar, 0, 1, 0, 35, 5, 0}) // 35 byte isi, lalu 5 byte penggenap
			b.WriteString("Status: 500 X\r\nX-Uji: 1\r\n\r\ngalat+++12345")
			tulisRekaman(b, cgiSelesai, make([]byte, 8))
		}, 500, "galat+++", ""},
		"pekerja mati sebelum menjawab": {func(b *bytes.Buffer) {}, 502, "PHP berhenti sebelum menjawab.\n", "pekerja PHP mati di tengah jalan"},
		"bukan jawaban CGI": {func(b *bytes.Buffer) {
			tulisRekaman(b, cgiKeluar, []byte("tanpa kepala"))
			tulisRekaman(b, cgiSelesai, make([]byte, 8))
		}, 502, "PHP berhenti sebelum menjawab.\n", "GET /: PHP berhenti sebelum menjawab"},
	} {
		t.Run(nama, func(t *testing.T) {
			t.Parallel()
			s, log := situsUji(t, 1, "web/index.php")
			s.tiruMentah(t, x.jawab)
			r, isi := minta(t, "GET", s.buka(t)+"/", nil)
			if r.StatusCode != x.status || isi != x.isi || !strings.Contains(log.String(), x.catatan) {
				t.Errorf("%d %q, catatan %q", r.StatusCode, isi, log)
			}
			if _, ada := r.Header["Content-Type"]; ada && x.status == 500 {
				t.Errorf("jenis isinya ditebak: %q", r.Header)
			}
		})
	}

	// Jawaban yang terpotong harus terlihat putus, bukan seperti halaman yang lengkap.
	s, _ := situsUji(t, 1, "web/index.php")
	s.tiruMentah(t, func(b *bytes.Buffer) {
		tulisRekaman(b, cgiKeluar, append([]byte("Content-Type: text/html\r\n\r\n"), bytes.Repeat([]byte("x"), 100_000)...))
	})
	r, err := http.Get(s.buka(t) + "/")
	if err == nil {
		_, err = io.ReadAll(r.Body)
		r.Body.Close()
	}
	if err == nil {
		t.Error("jawaban terpotong dikira lengkap")
	}

	mati, _ := situsUji(t, 1, "web/index.php")
	if r, _ := minta(t, "GET", mati.buka(t)+"/", nil); r.StatusCode != 502 || mati.siap() {
		t.Errorf("PHP-FPM belum jalan: %d", r.StatusCode)
	}
}

// TestTutupPelan: kalau PHP mati di tengah jawaban, jawaban sebelumnya dan bagian yang sudah ditulisnya tetap sampai ke pengunjung yang
// lambat, walaupun di belakangnya masih ada kiriman yang belum dibaca.
func TestTutupPelan(t *testing.T) {
	t.Parallel()
	s, _ := situsUji(t, 1, "web/index.php")
	lengkap := strings.Repeat("isi ", 64<<10)
	var ke atomic.Int32
	s.tiruMentah(t, func(b *bytes.Buffer) {
		if ke.Add(1) > 1 {
			tulisRekaman(b, cgiKeluar, []byte("Content-Type: text/plain\r\nX-Accel-Buffering: no\r\n\r\nsatu"))
			return
		}
		tulisRekaman(b, cgiKeluar, []byte("Content-Type: text/plain\r\n\r\n"+lengkap))
		tulisRekaman(b, cgiSelesai, make([]byte, 8))
	})
	c := sambungMentah(t, s.buka(t))
	_ = c.Conn.(*net.TCPConn).SetReadBuffer(8 << 10)
	go func() {
		minta := "GET / HTTP/1.1\r\nHost: a\r\n\r\n"
		_, _ = io.WriteString(c.Conn, minta+minta+"POST / HTTP/1.1\r\nHost: a\r\nContent-Length: 300000\r\n\r\n"+strings.Repeat("a", 200_000))
	}()
	b := bufio.NewReader(bacaPelan{c.Conn})
	for i, mau := range []string{lengkap, "satu"} {
		r, err := http.ReadResponse(b, &http.Request{Method: "GET"})
		if err != nil {
			t.Fatalf("jawaban %d: %v", i, err)
		}
		if isi, err := io.ReadAll(r.Body); string(isi) != mau || (err != nil) != (i > 0) {
			t.Errorf("jawaban %d: %d byte dari %d, %v", i, len(isi), len(mau), err)
		}
	}
}

type bacaPelan struct{ net.Conn }

func (c bacaPelan) Read(b []byte) (int, error) {
	time.Sleep(time.Millisecond)
	return c.Conn.Read(b[:min(len(b), 16<<10)])
}

func (s *situs) menunggu() int {
	s.kunciAntre.Lock()
	defer s.kunciAntre.Unlock()
	return len(s.antrean)
}

func TestAntre(t *testing.T) {
	t.Parallel()
	s, _ := situsUji(t, 2, "web/index.php")
	var kini, puncak atomic.Int32
	s.tiruFPM(t, func(w http.ResponseWriter, _ *http.Request) {
		n := kini.Add(1)
		for p := puncak.Load(); n > p && !puncak.CompareAndSwap(p, n); p = puncak.Load() {
		}
		time.Sleep(20 * time.Millisecond)
		kini.Add(-1)
		_, _ = w.Write([]byte("ok"))
	})
	u := s.buka(t)
	var g sync.WaitGroup
	for range 12 {
		g.Go(func() {
			if r, isi := minta(t, "GET", u+"/", nil); r.StatusCode != 200 || isi != "ok" {
				t.Errorf("%d %s", r.StatusCode, isi)
			}
		})
	}
	g.Wait()
	if puncak.Load() != 2 || s.menunggu() != 0 {
		t.Errorf("paling banyak %d permintaan bersamaan, sisa antrean %d", puncak.Load(), s.menunggu())
	}
	// Semua pekerja sibuk: yang pengunjungnya pergi tidak ikut dikerjakan, dan antreannya ada batasnya.
	s.pekerja <- struct{}{}
	s.pekerja <- struct{}{}
	if x := sambungMentah(t, u); runtime.GOOS == "linux" { // di sistem lain tidak diketahui
		fmt.Fprint(x, "GET / HTTP/1.1\r\nHost: a\r\n\r\n")
		x.Close()
		for n := 0; s.menunggu() == 0 && n < 100; n++ {
			time.Sleep(10 * time.Millisecond)
		}
		for n := 0; s.menunggu() > 0; n++ {
			if time.Sleep(20 * time.Millisecond); n > 150 {
				t.Fatal("yang sudah pergi masih mengantre")
			}
		}
	}
	s.kunciAntre.Lock()
	s.antrean = make([]chan struct{}, maksAntre)
	s.kunciAntre.Unlock()
	if r, _ := minta(t, "GET", u+"/", nil); r.StatusCode != 503 || r.Header.Get("Retry-After") == "" {
		t.Errorf("%d", r.StatusCode)
	}
}

// sambunganUji memberi satu pengunjung yang tersambung, beserta ujung miliknya.
func sambunganUji(t *testing.T) (*sambungan, net.Conn) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	a, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	b, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	k := &sambungan{}
	if err := k.pasang(b); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = a.Close(), b.Close() })
	return k, a
}

// TestAntreUrut: yang datang lebih dulu dilayani lebih dulu, juga kalau antreannya lebih lama daripada pemeriksaan tiap detik.
func TestAntreUrut(t *testing.T) {
	t.Parallel()
	s := &situs{pekerja: make(chan struct{}, 1)}
	s.pekerja <- struct{}{}
	dapat := make(chan int, 9)
	for i := range 6 {
		k, tamu := sambunganUji(t)
		go func() {
			if err := s.tunggu(k); err != nil {
				dapat <- -i
				return
			}
			time.Sleep(20 * time.Millisecond)
			dapat <- i
			s.lepas()
		}()
		for s.menunggu() != i+1 {
			time.Sleep(time.Millisecond)
		}
		if i == 2 {
			_ = tamu.Close()
		}
		time.Sleep(250 * time.Millisecond)
	}
	urut, mau := []int{}, []int{0, 1, 2, 3, 4, 5}
	if runtime.GOOS == "linux" { // di sistem lain tidak diketahui kalau pengunjungnya pergi
		urut, mau = append(urut, <-dapat), []int{-2, 0, 1, 3, 4, 5}
	}
	s.lepas()
	for range 6 - len(urut) {
		urut = append(urut, <-dapat)
	}
	if !slices.Equal(urut, mau) {
		t.Errorf("urutannya %v, harusnya %v", urut, mau)
	}

	// Tidak ada tempat yang hilang atau dipakai dua kali, walaupun banyak yang pergi tepat saat gilirannya tiba.
	ramai := &situs{pekerja: make(chan struct{}, 3)}
	var kini, puncak, pergi atomic.Int32
	var g sync.WaitGroup
	var k [120]*sambungan
	var tamu [120]net.Conn
	for i := range k { // disiapkan dulu, supaya antreannya panjang juga di mesin yang lambat
		k[i], tamu[i] = sambunganUji(t)
	}
	for i := range k {
		g.Go(func() {
			if i%3 == 0 {
				time.AfterFunc(time.Duration(i)*10*time.Millisecond, func() { _ = tamu[i].Close() })
			}
			if ramai.tunggu(k[i]) != nil {
				pergi.Add(1)
				return
			}
			n := kini.Add(1)
			for p := puncak.Load(); n > p && !puncak.CompareAndSwap(p, n); p = puncak.Load() {
			}
			time.Sleep(50 * time.Millisecond)
			kini.Add(-1)
			ramai.lepas()
		})
	}
	g.Wait()
	if len(ramai.pekerja) != 0 || len(ramai.antrean) != 0 || puncak.Load() != 3 {
		t.Errorf("tempat terpakai %d, antrean %d, puncak %d", len(ramai.pekerja), len(ramai.antrean), puncak.Load())
	}
	if runtime.GOOS == "linux" && pergi.Load() == 0 {
		t.Error("tidak ada yang pergi, jadi ujinya tidak berarti")
	}
}

// TestTanyaGagal: PHP yang sedang bermasalah tidak boleh terbaca sebagai sandi yang salah, dan pesan galatnya bukan isi setelan.
func TestTanyaGagal(t *testing.T) {
	t.Parallel()
	s, log := situsUji(t, 1, "web/index.php", "web/x/a.txt")
	tulisBerkas(t, s.folder+"/pw", "budi:$2y$10$abc\n")
	tulisBerkas(t, s.folder+"/x/.htaccess", "AuthType Basic\nAuthName a\nAuthUserFile "+s.folder+"/pw\nRequire valid-user\n")
	tulisBerkas(t, s.folder+"/.htaccess", "php_value memory_limit 64M\n")
	var jawab atomic.Value
	jawab.Store("")
	s.tiruMentah(t, func(b *bytes.Buffer) {
		if x := jawab.Load().(string); x != "" {
			tulisRekaman(b, cgiKeluar, []byte(x))
			tulisRekaman(b, cgiSelesai, make([]byte, 8))
		}
	})
	u := s.buka(t)
	for _, x := range []struct {
		jawab string
		kode  int
	}{
		{"Status: 404 Not Found\r\nContent-Type: text/html\r\n\r\nFile not found.\n", 503},
		{"tanpa kepala", 503},
		{"", 503},
		{"Content-Type: text/html\r\n\r\ntidak", 401},
		{"Content-Type: text/html\r\n\r\nya", 200},
		{"", 200}, // sudah diingat
	} {
		jawab.Store(x.jawab)
		if r, _ := minta(t, "GET", u+"/x/a.txt", nil, "Authorization", "Basic YnVkaTphYmM="); r.StatusCode != x.kode {
			t.Errorf("%q: %d, harusnya %d", x.jawab, r.StatusCode, x.kode)
		}
	}
	jawab.Store("Status: 404 Not Found\r\nContent-Type: text/html\r\n\r\nFile not found.\n")
	minta(t, "GET", u+"/", nil)
	if len(s.iniAsli) != 0 || !strings.Contains(log.String(), "php_value tidak bisa dipasang: PHP menjawab dengan status 404") {
		t.Errorf("%v %s", s.iniAsli, log)
	}
}

func TestVersiAman(t *testing.T) {
	for v, mau := range map[string]bool{"8.2.35": false, "8.2.36": true, "8.3.6": false, "8.3.36": false, "8.3.37": true, "8.3.38": true, "8.4.27": false, "8.4.28": true,
		"8.4.28-1+deb13u1": true, "8.4.21-1+deb13u1": false, "8.5.12": false, "8.5.13": true, "8.6.0": true, "8.6.0RC5": false, "8.6.0-dev": false, "8.7.1": true, "9.0.0": true,
		"8.1.34": false, "7.4.33": false, "9.3.1": true, "8.3": false, "": false, "ya": false, "8.3.37\nx": false} {
		if versiAman(v) != mau {
			t.Errorf("%q: %v", v, !mau)
		}
	}
}

func TestPilihan(t *testing.T) {
	d := t.TempDir()
	for _, n := range []string{"laravel/public/index.php", "laravel/index.php", "wp/index.php", "statis/public/index.html", "lain/web/index.php", "kosong/src/a.php", "cake/.htaccess", "cake/webroot/index.php", "laravel/.htaccess"} {
		f := filepath.Join(d, filepath.FromSlash(n))
		if err := errors.Join(os.MkdirAll(filepath.Dir(f), 0o755), os.WriteFile(f, nil, 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PORT", "3005")
	for _, x := range []struct {
		arg        string
		web, galat string
	}{
		{"laravel", "laravel/public", ""},
		{"wp", "wp", ""},
		{"statis", "statis/public", ""},
		{"-web web lain", "lain/web", ""},
		{"cake", "cake", ""},
		{"-web . laravel", "laravel", ""},
		{"-web . cake", "cake", ""},
		{"lain", "", "tidak ketemu index.php"},
		{"-web web laravel", "", "folder web web tidak berisi index.php"},
		{"-web ../wp laravel", "", "harus di dalam folder aplikasi"},
		{"", "", "sebutkan satu folder aplikasi"},
		{"wp statis", "", "sebutkan satu folder aplikasi"},
		{"-port 70000 wp", "", "port 70000 tidak sah"},
		{"-pekerja 0 wp", "", "pekerja harus"},
		{"-memori 8 wp", "", "memori paling kecil"},
	} {
		arg := strings.Fields(x.arg)
		for i := range arg {
			if _, err := os.Stat(filepath.Join(d, arg[i])); err == nil && (i == 0 || arg[i-1] != "-web") {
				arg[i] = filepath.Join(d, arg[i])
			}
		}
		s, err := bacaPilihan(arg)
		switch {
		case x.galat == "" && (err != nil || s.web != filepath.Join(d, filepath.FromSlash(x.web)) || s.port != 3005):
			t.Errorf("%s: %+v %v", x.arg, s, err)
		case x.galat != "" && (err == nil || !strings.Contains(err.Error(), x.galat)):
			t.Errorf("%s: %v, harusnya memuat %q", x.arg, err, x.galat)
		}
	}
	if s, err := bacaPilihan([]string{"-versi"}); s != nil || err != nil {
		t.Errorf("%v %v", s, err)
	}
}

func TestSetelan(t *testing.T) {
	for _, x := range []struct {
		memori int
		tz     string
		mau    []string
	}{
		{256, "Asia/Jayapura", []string{`date.timezone="Asia/Jayapura"`, `memory_limit="128M"`, `opcache.memory_consumption="64"`, `opcache.interned_strings_buffer="8"`, `session.save_path="/x/sesi"`, `post_max_size="100M"`}},
		{64, "tidak/ada\"\nextension=x", []string{`date.timezone="UTC"`, `memory_limit="32M"`, `opcache.memory_consumption="16"`, `opcache.interned_strings_buffer="4"`}},
		{4096, "UTC", []string{`memory_limit="512M"`, `opcache.memory_consumption="128"`}},
	} {
		t.Setenv("TZ", x.tz)
		l := strings.Join((&setelan{memori: x.memori, unggah: 100, ini: []string{"memory_limit=1G"}}).setelanPHP("/x"), " ")
		for _, y := range x.mau {
			if !strings.Contains(l, "-d "+y+" ") {
				t.Errorf("%+v: tidak ada %s di %s", x, y, l)
			}
		}
		if !strings.HasSuffix(l, " -d memory_limit=1G") {
			t.Errorf("setelan tambahan harus paling akhir supaya menang: %s", l)
		}
	}
	if x := setelanFPM("/tmp/a/fpm.sock", 7); !strings.Contains(x, "\npm.max_children = 7\n") || !strings.Contains(x, "\nlisten = /tmp/a/fpm.sock\n") {
		t.Error(x)
	}
}

func TestIntiPelayan(t *testing.T) {
	for _, x := range []struct {
		pekerja, ada int
		diatur       bool
		mau          int
	}{{1, 4, false, 1}, {8, 4, false, 1}, {9, 4, false, 2}, {256, 4, false, 4}, {6, 1, false, 1}, {6, 3, true, 3}} {
		if n := intiPelayan(x.pekerja, x.ada, x.diatur); n != x.mau {
			t.Errorf("%d pekerja di %d inti (diatur sendiri: %v) memakai %d inti, seharusnya %d", x.pekerja, x.ada, x.diatur, n, x.mau)
		}
	}
}
