package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func tulisBerkas(t testing.TB, f, isi string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte(isi), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mintaUji(alamat string) *permintaan {
	r := &permintaan{ip: "192.0.2.1", port: "1234", sini: "192.0.2.2", portSini: "80"}
	if n := r.urai("GET " + alamat + " HTTP/1.1\r\nHost: contoh.test\r\n"); n != 0 {
		panic(n)
	}
	return r
}

// TestCatatanHt: .htaccess yang baru dibuat, diubah, dan dihapus terbaca paling lama satu detik kemudian, tanpa menyalakan ulang.
func TestCatatanHt(t *testing.T) {
	s, _ := situsUji(t, 1, "web/a/x.txt")
	h := filepath.Join(s.folder, "a", ".htaccess")
	u := s.buka(t)
	kode := func() int {
		r, _ := minta(t, "GET", u+"/a/x.txt", nil)
		return r.StatusCode
	}
	sedetik := func() {
		s.kunci.Lock()
		defer s.kunci.Unlock()
		for _, c := range s.catatanHt {
			c.dicek = c.dicek.Add(-lamaCatatan)
		}
	}
	mulai := time.Now()
	if x := kode(); x != 200 {
		t.Fatal(x)
	}
	tulisBerkas(t, h, "Require all denied")
	if x := kode(); x != 200 && time.Since(mulai) < lamaCatatan/2 {
		t.Errorf("belum sedetik: %d", x)
	}
	if sedetik(); kode() != 403 {
		t.Error(".htaccess baru tidak terbaca")
	}
	isi := func() *aturan {
		s.kunci.Lock()
		defer s.kunci.Unlock()
		return s.catatanHt["/a"].isi
	}
	lama := isi()
	if sedetik(); kode() != 403 || isi() != lama {
		t.Error("yang tidak berubah tidak perlu diurai lagi")
	}
	tulisBerkas(t, h, "Require all granted")
	if sedetik(); kode() != 200 {
		t.Error("perubahannya tidak terbaca")
	}
	if err := os.Chtimes(h, time.Time{}, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	tulisBerkas(t, h, "Require all denied ")
	if sedetik(); kode() != 403 {
		t.Error("perubahannya tidak terbaca")
	}
	if err := os.Remove(h); err != nil {
		t.Fatal(err)
	}
	if sedetik(); kode() != 200 {
		t.Error(".htaccess yang dihapus masih berlaku")
	}
	if err := os.Rename(filepath.Join(s.folder, "a"), filepath.Join(s.folder, "b")); err != nil {
		t.Fatal(err)
	}
	if sedetik(); kode() != 404 {
		t.Error("foldernya sudah tidak ada")
	}

	// Yang tidak bisa dibaca menutup foldernya, karena isinya mungkin melindungi sesuatu.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		s, log := situsUji(t, 1, "web/x.txt")
		h, u := filepath.Join(s.folder, ".htaccess"), s.buka(t)
		tulisBerkas(t, h, "Header set X-A b")
		for _, x := range []struct {
			mode os.FileMode
			kode int
		}{{0, 500}, {0, 500}, {0o644, 200}} { // waktu ubahnya tetap sama
			_ = os.Chmod(h, x.mode)
			s.kunci.Lock()
			for _, c := range s.catatanHt {
				c.dicek = time.Time{}
			}
			s.kunci.Unlock()
			if r, _ := minta(t, "GET", u+"/x.txt", nil); r.StatusCode != x.kode {
				t.Errorf(".htaccess dengan izin %v: %d, harusnya %d", x.mode, r.StatusCode, x.kode)
			}
		}
		if n := strings.Count(log.String(), "tidak bisa dibaca"); n != 1 {
			t.Errorf("dicatat %d kali: %s", n, log)
		}
	}

	// Folder yang dikarang pengunjung tidak menumpuk di RAM.
	for i := range 3 * maksCatatan {
		s.telusuri("/karangan" + strings.Repeat("x", i%7) + "/" + time.Duration(i).String() + "/a")
	}
	if n := len(s.catatanHt); n > 2 {
		t.Errorf("%d folder yang tidak ada ikut dicatat", n)
	}
}

// TestPolaRumit: pola yang tidak selesai diperiksa membuat permintaannya ditolak, bukan dianggap tidak cocok.
func TestPolaRumit(t *testing.T) {
	t.Parallel()
	s, log := situsUji(t, 1, "web/tolak/a.txt", "web/ubah/a.txt")
	tulisBerkas(t, s.folder+"/tolak/.htaccess", "RewriteEngine On\nRewriteCond %{QUERY_STRING} ^(?!z)(a+)+$\nRewriteRule ^ - [F]\n")
	tulisBerkas(t, s.folder+"/ubah/.htaccess", "Header set X-A "+strings.Repeat("a", 60)+"!\nHeader edit X-A ^(?!z)(a+)+$ b\n")
	u := s.buka(t)
	for _, x := range []struct {
		alamat string
		kode   int
	}{{"/tolak/a.txt?aa", 403}, {"/tolak/a.txt?aa!", 200}, {"/tolak/a.txt?" + strings.Repeat("a", 60) + "!", 500}, {"/ubah/a.txt", 500}} {
		r, isi := minta(t, "GET", u+x.alamat, nil)
		if r.StatusCode != x.kode || x.kode == 500 && isi != pesanTolak[500]+"\n" {
			t.Errorf("%s: %d %q, harusnya %d", x.alamat, r.StatusCode, isi, x.kode)
		}
	}
	if x := log.String(); strings.Count(x, "polanya terlalu rumit") != 2 || strings.Contains(x, "galat di dalam program") {
		t.Error(x)
	}
}

// TestAsalPengunjung: alamat dan https yang diteruskan proxy hanya dipercaya dari mesin sendiri.
func TestAsalPengunjung(t *testing.T) {
	s, _ := situsUji(t, 1, "web/ip/x.txt", "web/aman/x.txt", "web/tulis/x.txt", "web/lokal/x.txt", "web/enam/x.txt")
	for n, isi := range map[string]string{
		"ip":    "Require ip 203.0.113.0/24",
		"enam":  "Require ip 2001:db8::/32",
		"lokal": "Require local",
		"aman":  "SSLRequireSSL",
		"tulis": "RewriteEngine On\nRewriteCond %{HTTPS} !=on\nRewriteRule ^ https://%{HTTP_HOST}%{REQUEST_URI} [R=301,L]\n" +
			"RewriteRule ^keluar$ https://%{HTTP_HOST}/ip/x.txt [R,L]\nHeader always set X-Ip %{IP}e\nSetEnvIf Remote_Addr (.*) IP=$1",
	} {
		tulisBerkas(t, filepath.Join(s.folder, n, ".htaccess"), isi)
	}
	for _, x := range []struct {
		jalur, dari, cf, proto string
		kode                   int
		alih                   string
	}{
		{"/ip/x.txt", "127.0.0.1:9", "203.0.113.7", "", 200, ""},
		{"/ip/x.txt", "127.0.0.1:9", "198.51.100.7", "", 403, ""},
		{"/ip/x.txt", "192.0.2.1:9", "203.0.113.7", "", 403, ""},
		{"/ip/x.txt", "203.0.113.7:9", "", "", 200, ""},
		{"/enam/x.txt", "[::1]:9", "2001:db8::7", "", 200, ""},
		{"/enam/x.txt", "[::1]:9", "2001:db9::7", "", 403, ""},
		{"/lokal/x.txt", "127.0.0.1:9", "", "", 200, ""},
		{"/lokal/x.txt", "127.0.0.1:9", "203.0.113.7", "", 403, ""},
		{"/aman/x.txt", "127.0.0.1:9", "", "https", 200, ""},
		{"/aman/x.txt", "127.0.0.1:9", "", "", 403, ""},
		{"/aman/x.txt", "192.0.2.1:9", "", "https", 403, ""},
		{"/tulis/x.txt?a=1", "127.0.0.1:9", "", "", 301, "https://contoh.test/tulis/x.txt?a=1"},
		{"/tulis/x.txt", "127.0.0.1:9", "", "https", 200, ""},
		{"/tulis/keluar", "127.0.0.1:9", "", "https", 302, "/ip/x.txt"}, // situs sendiri: cukup alamat pendeknya
	} {
		h := []string{"Host", "contoh.test"}
		if x.cf != "" {
			h = append(h, "Cf-Connecting-Ip", x.cf)
		}
		if x.proto != "" {
			h = append(h, "X-Forwarded-Proto", x.proto)
		}
		r, _ := minta(t, "GET", s.lewat(t, x.dari)+x.jalur, nil, h...)
		if r.StatusCode != x.kode || r.Header.Get("Location") != x.alih {
			t.Errorf("%+v: %d %q", x, r.StatusCode, r.Header.Get("Location"))
		}
		if mau := x.cf; strings.HasPrefix(x.jalur, "/tulis") && r.Header.Get("X-Ip") != "127.0.0.1"+mau {
			t.Errorf("%+v: %q", x, r.Header.Get("X-Ip"))
		}
	}
}

func TestBacaNilai(t *testing.T) {
	for s, mau := range map[string]string{"10.1.2.3": "10.1.2.3/32", "10.1": "10.1.0.0/16", "10.": "10.0.0.0/8", "10.0.0.0/8": "10.0.0.0/8", "10.1.2.3/16": "10.1.0.0/16",
		"198.51.100.0/255.255.255.0": "198.51.100.0/24", "172.16/12": "172.16.0.0/12", "2001:db8::/32": "2001:db8::/32", "::1": "::1/128",
		"contoh.test": "", "300.1.1.1": "", "10.0.0.0/40": "", "": ""} {
		x, err := alamatIP(s)
		if dapat := x.String(); (err == nil) != (mau != "") || err == nil && dapat != mau {
			t.Errorf("%q: %s %v, harusnya %q", s, dapat, err, mau)
		}
	}
	for s, mau := range map[string]umur{"A60": {false, time.Minute}, "M3600": {true, time.Hour}, "access plus 1 month": {false, 30 * 24 * time.Hour},
		"access 1 year 2 days": {false, 367 * 24 * time.Hour}, "now plus 1 hour 30 minutes": {false, 90 * time.Minute}, "modification plus 1 week": {true, 7 * 24 * time.Hour},
		"access plus 0 seconds": {}, "access": {}} {
		if x, err := bacaUmur(s); err != nil || x != mau {
			t.Errorf("%q: %+v %v", s, x, err)
		}
	}
	for _, s := range []string{"", "besok", "access plus 1", "access plus satu hari", "access plus 1 abad"} {
		if x, err := bacaUmur(s); err == nil {
			t.Errorf("%q: %+v, harusnya ditolak", s, x)
		}
	}
	for s, mau := range map[string]string{`a b`: "a|b", `"a b" c`: "a b|c", `'a b' "c"`: "a b|c", `"a\"b" c\\d`: `a"b|c\d`, `a\b "c\d"`: `a\b|c\d`, `"belum ditutup`: "belum ditutup", ``: "", `"" x`: "|x"} {
		if x := strings.Join(pecahKata(s), "|"); x != mau {
			t.Errorf("%q: %q, harusnya %q", s, x, mau)
		}
	}
}

// FuzzHtaccess: isi .htaccess dan alamat apa pun tidak boleh membuat program berhenti, membuka berkas di luar folder web, mengirim
// kode PHP, atau mengarang kepala jawaban.
func FuzzHtaccess(f *testing.F) {
	isi, _ := os.ReadFile("testdata/htaccess.txt")
	for b := range strings.SplitSeq(string(isi), "\n--- ") {
		if nama, x, _ := strings.Cut(b, "\n"); strings.HasSuffix(nama, ".htaccess") {
			f.Add(x, "/a/b.txt", "x=1")
			f.Add(x, "/", "")
		}
	}
	d := f.TempDir()
	for _, n := range []string{"rahasia.txt", "web/index.php", "web/a/b.txt", "web/a/index.html", "web/a/c.php", "web/.env", "web/a.php.bak"} {
		tulisBerkas(f, filepath.Join(d, n), "isi")
	}
	folder := filepath.ToSlash(filepath.Join(d, "web"))
	f.Fuzz(func(t *testing.T, isi, jalur, args string) {
		if len(isi) > 2000 || len(jalur) > 200 || len(args) > 200 || !strings.HasPrefix(jalur, "/") || strings.IndexByte(jalur, 0) >= 0 {
			return
		}
		defer func() {
			if x := recover(); x != nil && x != errRumit {
				panic(x)
			}
		}()
		s := &situs{folder: folder, log: &strings.Builder{}, catatanHt: map[string]*catatanFolder{}}
		a := uraiAturan(isi, folder+"/", func(int, string) {})
		s.catatanHt[""] = &catatanFolder{dicek: time.Now().Add(time.Hour), isi: a}
		r := mintaUji("/")
		r.jalur, r.args = jalur, args
		p := &putaran{s: s, r: r, asal: asalnya(r)}
		x := p.jalankan(rapikan(jalur), args, 200)
		if y := p.at.galat[x.status]; y != "" && y != "default" {
			x = p.halamanGalat(x.status, y)
		}
		switch {
		case x.skrip != "" && (!strings.HasSuffix(x.skrip, ".php") || !s.berkasAda(x.skrip)):
			t.Errorf("skrip %q", x.skrip)
		case x.berkas != "" && (!strings.HasPrefix(x.berkas, folder+"/") || tertutup(x.berkas[len(folder):]) || kodePHP(x.berkas)):
			t.Errorf("berkas %q", x.berkas)
		case strings.HasPrefix(x.alih, "//") || strings.IndexFunc(x.alih, func(c rune) bool { return c <= ' ' || c >= 0x7f || c == '\\' }) >= 0:
			t.Errorf("Location %q", x.alih)
		case x.skrip == "" && x.berkas == "" && x.status < 200:
			t.Errorf("status %d", x.status)
		}
		x.aturan, x.env = p.at, p.env
		_ = s.param(nil, r, &x, 0)
		var h kepala
		for i := range p.at.kepala {
			p.at.kepala[i].terapkan(&h, p.env)
		}
		p.at.pasangUmur(&h, &x)
	})
}

// BenchmarkAturan mengukur pencarian alamat saja, tanpa jaringan dan PHP.
func BenchmarkAturan(b *testing.B) {
	isi, err := os.ReadFile("testdata/htaccess.txt")
	if err != nil {
		b.Fatal(err)
	}
	for _, nama := range []string{"", "Laravel", "WordPress", "Pengaman WordPress", "Simpanan WP Rocket", "Drupal"} {
		s := &situs{folder: filepath.ToSlash(b.TempDir()), log: &strings.Builder{}}
		tulisBerkas(b, s.folder+"/index.php", "")
		tulisBerkas(b, s.folder+"/css/app.css", "")
		if nama != "" {
			_, x, _ := strings.Cut(string(isi), "=== "+nama+"\n")
			_, x, _ = strings.Cut(x, "--- .htaccess\n")
			x, _, _ = strings.Cut(x, "\n---")
			tulisBerkas(b, s.folder+"/.htaccess", x)
		}
		for _, jalur := range []string{"/", "/produk/lihat/12", "/css/app.css"} {
			b.Run(strings.ReplaceAll(nama, " ", "-")+jalur, func(b *testing.B) {
				b.ReportAllocs()
				r := mintaUji(jalur)
				for b.Loop() {
					j := s.telusuri(jalur)
					if len(j.aturan) == 0 {
						s.cari(jalur, "", j)
						continue
					}
					p := &putaran{s: s, r: r, asal: asalnya(r), jejak: j, ditelusuri: true}
					p.jalankan(jalur, "", 200)
				}
			})
		}
	}
}
