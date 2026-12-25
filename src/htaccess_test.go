package main

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/binary"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// Kasusnya ada di testdata/htaccess.txt dan dijalankan dua kali: di azzuraphp, dan di Apache sungguhan kalau UJI_HTTPD berisi
// programnya. AZZURA_TULIS=1 menulis ulang hasilnya di berkas itu. Yang berbeda dari Apache dicatat di baris "apache".
type kasusHt struct {
	nama   string
	kosong []string    // nama berkas yang dibuat
	isi    [][2]string // nama dan isinya
	minta  []*mintaHt
}

type mintaHt struct {
	teks         string
	mau, apache  string
	alasan       string
	ini, sungguh string // hasil kali ini
}

func bacaKasus(t *testing.T) (l []*kasusHt) {
	t.Helper()
	b, err := os.ReadFile("testdata/htaccess.txt")
	if err != nil {
		t.Fatal(err)
	}
	var k *kasusHt
	bagian, isi := "", ""
	for x := range strings.Lines(strings.ReplaceAll(string(b), "\r\n", "\n") + "=== \n") {
		x = strings.TrimSuffix(x, "\n")
		judul, kasus := strings.CutPrefix(x, "=== ")
		nama, berkas := strings.CutPrefix(x, "--- ")
		if kasus || berkas {
			if k != nil && bagian != "" && bagian != "minta" {
				k.isi = append(k.isi, [2]string{bagian, isi})
			}
			isi = ""
			if bagian = nama; kasus {
				k, bagian = &kasusHt{nama: judul}, ""
				l = append(l, k)
			}
			continue
		}
		switch {
		case k == nil:
		case bagian == "":
			k.kosong = append(k.kosong, strings.Fields(x)...)
		case bagian != "minta":
			isi += x + "\n"
		case strings.HasPrefix(x, "\tapache "):
			m := k.minta[len(k.minta)-1]
			m.apache, m.alasan, _ = strings.Cut(strings.TrimPrefix(x, "\tapache "), "  # ")
		case strings.HasPrefix(x, "\t"):
			k.minta[len(k.minta)-1].mau = x[1:]
		case x != "":
			k.minta = append(k.minta, &mintaHt{teks: x})
		}
	}
	return l[:len(l)-1]
}

func tulisKasus(t *testing.T, l []*kasusHt) {
	var b strings.Builder
	for i, k := range l {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "=== %s\n", k.nama)
		if len(k.kosong) > 0 {
			b.WriteString(strings.Join(k.kosong, " ") + "\n")
		}
		for _, x := range k.isi {
			fmt.Fprintf(&b, "--- %s\n%s", x[0], x[1])
		}
		b.WriteString("--- minta\n")
		for _, m := range k.minta {
			fmt.Fprintf(&b, "%s\n\t%s\n", m.teks, m.ini)
			if m.ini != m.sungguh {
				fmt.Fprintf(&b, "\tapache %s  # %s\n", m.sungguh, m.alasan)
				if m.alasan == "" {
					t.Errorf("%s: %s berbeda dari Apache, tetapi alasannya belum ditulis:\n  dapat   %s\n  Apache  %s", k.nama, m.teks, m.ini, m.sungguh)
				}
			}
		}
	}
	if err := os.WriteFile("testdata/htaccess.txt", []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

var polaPersen = regexp.MustCompile("%[0-9a-f]{2}")

func hostKasus(i int) string { return fmt.Sprintf("k%d.test", i) }

func (k *kasusHt) siapkan(t *testing.T, d, host string) {
	t.Helper()
	for _, n := range k.kosong {
		k.isi = append(k.isi, [2]string{n, "isi " + n})
	}
	for _, x := range k.isi {
		f := filepath.Join(d, filepath.FromSlash(x[0]))
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(strings.NewReplacer("{h}", host, "{web}", filepath.ToSlash(d)).Replace(x[1])), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	k.isi = k.isi[:len(k.isi)-len(k.kosong)]
}

// tanya mengirim satu permintaan dan meringkas jawabannya. Bentuknya: "METODE /alamat | Kepala: isi | $VARIABEL | <Kepala".
func (m *mintaHt) tanya(t *testing.T, alamat, host, web string) string {
	t.Helper()
	l := strings.Split(strings.ReplaceAll(m.teks, "{h}", host), " | ")
	metode, jalur, ada := strings.Cut(l[0], " ")
	if !ada {
		metode, jalur = "GET", l[0]
	}
	c, err := net.Dial("tcp", alamat)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	kepala, lihat := "Host: "+host+"\r\n", []string{}
	for _, x := range l[1:] {
		switch {
		case x[0] == '$' || x[0] == '<':
			lihat = append(lihat, x)
		case strings.HasPrefix(x, "Host: "):
			kepala = x + "\r\n" + strings.TrimPrefix(kepala, "Host: "+host+"\r\n")
		default:
			kepala += x + "\r\n"
		}
	}
	if metode == "POST" {
		kepala += "Content-Length: 0\r\n"
	}
	fmt.Fprintf(c, "%s %s HTTP/1.1\r\n%sConnection: close\r\n\r\n", metode, jalur, kepala)
	r, err := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: metode})
	if err != nil {
		t.Fatalf("%s: %v", m.teks, err)
	}
	defer r.Body.Close()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatalf("%s: %v", m.teks, err)
	}
	h := fmt.Sprint(r.StatusCode)
	if x := r.Header.Get("Location"); x != "" {
		if y, ada := strings.CutPrefix(x, "http://"); ada {
			inang, sisa, _ := strings.Cut(y, "/")
			if n, _, _ := strings.Cut(inang, ":"); n == host {
				x = "/" + sisa
			}
		}
		h += " -> " + polaPersen.ReplaceAllStringFunc(x, strings.ToUpper)
	}
	param := map[string]string{}
	if isi, ada := strings.CutPrefix(string(b), "php\n"); ada {
		for x := range strings.Lines(isi) {
			k, v, _ := strings.Cut(strings.TrimSuffix(x, "\n"), "=")
			param[k] = v
		}
		h += " php " + param["SCRIPT_NAME"]
		if x := param["PATH_INFO"]; x != "" {
			h += " + " + x
		}
		if x := param["QUERY_STRING"]; x != "" {
			h += " ? " + x
		}
	} else if x, ada := strings.CutPrefix(string(b), "isi "); ada {
		h += " berkas " + x
	} else if strings.HasPrefix(string(b), "pesan ") {
		h += " " + string(b)
	}
	for _, x := range lihat {
		if x[0] == '$' {
			v, ada := param[x[1:]]
			if !ada {
				v = "(tidak ada)"
			}
			h += " | " + x[1:] + "=" + v
		} else {
			v := strings.Join(r.Header.Values(x[1:]), " & ")
			if x == "<Vary" { // Apache menulis ulang isinya tanpa spasi
				v = strings.ReplaceAll(v, ", ", ",")
			}
			h += " | " + x[1:] + ": " + v
		}
	}
	return strings.NewReplacer(host, "{h}", web, "{web}").Replace(h)
}

// layaniParam adalah PHP-FPM tiruan yang membalas semua variabel yang diterimanya. Sengaja tidak memakai kode azzuraphp.
func layaniParam(l net.Listener) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(20 * time.Second))
			var mentah []byte
			mulai := false // seperti di PHP, rekaman kosong sebelum permintaannya dilewati
			for k := make([]byte, 8); ; {
				if _, err := io.ReadFull(c, k); err != nil {
					return
				}
				isi := make([]byte, int(binary.BigEndian.Uint16(k[4:]))+int(k[6]))
				if _, err := io.ReadFull(c, isi); err != nil {
					return
				}
				isi = isi[:binary.BigEndian.Uint16(k[4:])]
				if k[1] == 1 {
					mulai = true
				} else if k[1] == 4 {
					mentah = append(mentah, isi...)
				} else if k[1] == 5 && len(isi) == 0 && mulai {
					break
				}
			}
			p := map[string]string{}
			angka := func() int {
				if mentah[0] < 128 {
					n := int(mentah[0])
					mentah = mentah[1:]
					return n
				}
				n := int(binary.BigEndian.Uint32(mentah) & 0x7fffffff)
				mentah = mentah[4:]
				return n
			}
			for len(mentah) > 0 {
				a, b := angka(), angka()
				p[string(mentah[:a])] = string(mentah[a : a+b])
				mentah = mentah[a+b:]
			}
			var b bytes.Buffer
			if l := strings.Fields(p["AZZURA_INI"]); len(l) > 0 { // pertanyaan azzuraphp tentang nilai asli setelan PHP
				b.WriteString("Content-Type: text/html\r\n\r\n" + strings.Join(l, " asli\n") + " asli\n")
				p = map[string]string{}
			}
			st, err := os.Stat(p["DOCUMENT_ROOT"] + p["SCRIPT_NAME"])
			if b.Len() > 0 {
				p = nil
			} else if err != nil || !st.Mode().IsRegular() {
				b.WriteString("Status: 404 Not Found\r\nContent-Type: text/html\r\n\r\nFile not found.\n")
				p = nil
			}
			switch p["SCRIPT_NAME"][strings.LastIndex(p["SCRIPT_NAME"], "/")+1:] {
			case "jawab404.php":
				b.WriteString("Status: 404 Not Found\r\n")
			case "simpan.php":
				b.WriteString("Cache-Control: no-store\r\nExpires: Thu, 19 Nov 1981 08:52:00 GMT\r\n")
			}
			if p != nil {
				b.WriteString("X-Powered-By: PHP/8.3\r\nContent-Type: text/html; charset=UTF-8\r\n\r\nphp\n")
			}
			for _, k := range slices.Sorted(maps.Keys(p)) {
				fmt.Fprintf(&b, "%s=%s\n", k, strings.ReplaceAll(p[k], "\n", ";"))
			}
			for b.Len() > 0 {
				x := b.Next(60000)
				_, _ = c.Write([]byte{1, 6, 0, 1, byte(len(x) >> 8), byte(len(x)), 0, 0})
				_, _ = c.Write(x)
			}
			_, _ = c.Write([]byte{1, 6, 0, 1, 0, 0, 0, 0, 1, 3, 0, 1, 0, 8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
		}()
	}
}

func TestHtaccess(t *testing.T) {
	l := bacaKasus(t)
	tulis, httpd := os.Getenv("AZZURA_TULIS") == "1", os.Getenv("UJI_HTTPD")
	if tulis && httpd == "" {
		t.Fatal("AZZURA_TULIS butuh Apache sungguhan di UJI_HTTPD")
	}
	if httpd != "" {
		apacheSungguhan(t, httpd, l)
	}
	for i, k := range l {
		s, log := situsUji(t, 4)
		k.siapkan(t, s.folder, hostKasus(i))
		p, err := net.Listen("unix", s.soket)
		if err != nil {
			t.Fatal(err)
		}
		go layaniParam(p)
		u := strings.TrimPrefix(s.buka(t), "http://")
		for _, m := range k.minta {
			m.ini = m.tanya(t, u, hostKasus(i), s.folder)
			if !tulis && m.ini != m.mau {
				t.Errorf("%s: %s\n  dapat     %s\n  harusnya  %s", k.nama, m.teks, m.ini, m.mau)
			}
			if mau := m.apache; httpd != "" && !tulis {
				if mau == "" {
					mau = m.mau
				}
				if m.sungguh != mau {
					t.Errorf("%s: %s\n  Apache    %s\n  dicatat   %s", k.nama, m.teks, m.sungguh, mau)
				}
			}
		}
		_ = p.Close()
		if x := log.String(); x != "" {
			t.Logf("%s:\n%s", k.nama, x)
		}
	}
	if tulis {
		tulisKasus(t, l)
	}
}

// apacheSungguhan menjalankan httpd dengan satu situs untuk tiap kasus, lalu mengisi hasilnya.
func apacheSungguhan(t *testing.T, httpd string, l []*kasusHt) {
	t.Helper()
	d, err := os.MkdirTemp("", "httpd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	d = filepath.ToSlash(d)
	php, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = php.Close() })
	go layaniParam(php)
	pintu, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	alamat := pintu.Addr().String()
	_ = pintu.Close()

	modul := filepath.ToSlash(filepath.Join(filepath.Dir(httpd), "..", "modules"))
	if _, err := os.Stat(modul); err != nil {
		modul = "/usr/lib/apache2/modules"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "ServerRoot \"%s\"\nListen %s\nServerName localhost\nPidFile \"%s/pid\"\nErrorLog \"%s/log\"\nLogLevel warn\nKeepAlive Off\nDefaultRuntimeDir \"%s\"\n", d, alamat, d, d, d)
	for _, x := range strings.Fields(`mpm_prefork unixd log_config access_compat alias autoindex auth_basic authn_core authn_file authz_core authz_host authz_user
		dir env expires headers mime negotiation proxy proxy_fcgi rewrite setenvif version`) {
		if _, err := os.Stat(modul + "/mod_" + x + ".so"); err == nil {
			fmt.Fprintf(&b, "LoadModule %s_module \"%s/mod_%s.so\"\n", x, modul, x)
		}
	}
	fmt.Fprintf(&b, "<IfModule mime_module>\nTypesConfig \"%s/mime\"\n</IfModule>\nDirectoryIndex index.php index.html\n<Files \".ht*\">\nRequire all denied\n</Files>\n<FilesMatch \"\\.php$\">\nSetHandler \"proxy:fcgi://%s/\"\n</FilesMatch>\n", d, php.Addr())
	jenis := "text/html html\ntext/css css\ntext/javascript js\nimage/png png\nimage/jpeg jpg\ntext/plain txt\napplication/json json\nfont/woff2 woff2\n"
	if err := os.WriteFile(d+"/mime", []byte(jenis), 0o644); err != nil {
		t.Fatal(err)
	}
	for i, k := range l {
		web := fmt.Sprintf("%s/%d", d, i)
		k.siapkan(t, web, hostKasus(i))
		fmt.Fprintf(&b, "<VirtualHost %s>\nServerName %s\nServerAlias *.%s\nDocumentRoot \"%s\"\n<Directory \"%s\">\nAllowOverride All\nOptions FollowSymLinks\nRequire all granted\n</Directory>\n</VirtualHost>\n", alamat, hostKasus(i), hostKasus(i), web, web)
	}
	if err := os.WriteFile(d+"/conf", []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	p := exec.Command(httpd, "-X", "-d", d, "-f", d+"/conf")
	keluar := &bytes.Buffer{}
	p.Stdout, p.Stderr = keluar, keluar
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Process.Kill(); _ = p.Wait() }()
	for n := 0; ; n++ {
		c, err := net.Dial("tcp", alamat)
		if err == nil {
			_ = c.Close()
			break
		}
		if time.Sleep(50 * time.Millisecond); n > 200 {
			log, _ := os.ReadFile(d + "/log")
			t.Fatalf("Apache tidak menyala: %s%s", keluar, log)
		}
	}
	for i, k := range l {
		for _, m := range k.minta {
			m.sungguh = m.tanya(t, alamat, hostKasus(i), fmt.Sprintf("%s/%d", d, i))
			if runtime.GOOS == "windows" && (strings.Contains(m.teks, "%3F") || strings.Contains(m.teks, "%0A")) {
				m.sungguh = cmp.Or(m.apache, m.mau) // nama berkas di Windows tidak boleh berisi tanda itu, jadi Apache di sana selalu menolaknya
			}
		}
	}
	if os.Getenv("AZZURA_LOG") != "" {
		log, _ := os.ReadFile(d + "/log")
		t.Logf("log Apache:\n%s", log)
	}
}
