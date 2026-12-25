package main

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// tulisUlang adalah RewriteRule dari satu .htaccess. Cara kerjanya meniru mod_rewrite di Apache, termasuk kebiasaan anehnya,
// karena aturan yang beredar dibuat dan diuji di sana.
type tulisUlang struct {
	folder     string // letak .htaccess di disk, berakhiran garis miring
	nyala      pilih  // RewriteEngine
	dasar      string // RewriteBase, berakhiran garis miring
	warisi     string // RewriteOptions: inherit atau inheritbefore
	tanpaGaris bool   // RewriteOptions: allownoslash
	aturan     []aturanTulis
}

type aturanTulis struct {
	pola       *pola
	bukan      bool
	ganti      string
	tetap      bool // "-": alamatnya tidak diganti
	syarat     []syaratTulis
	jawab      int  // F, G, dan R selain 3xx: langsung dijawab dengan status ini
	alihkan    bool // R
	status     int  // status pengalihannya
	terakhir   bool // L
	tamat      bool // END
	rantai     bool // C
	ulangi     bool // N
	lewati     int  // S
	mentah     bool // NE
	tambah     bool // QSA
	buang      bool // QSD
	kosong     bool // tanpa query sama sekali
	paling     bool // QSL
	tanpaSub   bool // NS
	buangSisa  bool // DPI
	proxy      bool // P
	lolos      bool // B
	hurufLolos string
	env, kuki  []string // E dan CO
	jenis      string   // T
}

type syaratTulis struct {
	uji         string
	cara        string // kosong: regex
	banding     string
	pola        *pola
	bukan, atau bool
	samaBesar   bool
}

const (
	maksUlang  = 1000     // [N]
	maksAlamat = 2 * 8190 // alamat yang terus memanjang berarti aturannya berputar
)

// timpa: perintah Rewrite* di folder anak menggantikan milik induknya, kecuali RewriteEngine yang tidak disebut.
func (i *tulisUlang) timpa(a *tulisUlang) *tulisUlang {
	if i == nil || a == nil {
		return cmp.Or(a, i)
	}
	h := *a
	h.nyala = cmp.Or(a.nyala, i.nyala)
	if h.warisi = cmp.Or(a.warisi, i.warisi); h.warisi == "inherit" {
		h.aturan = slices.Concat(a.aturan, i.aturan)
	} else if h.warisi == "inheritbefore" {
		h.aturan = slices.Concat(i.aturan, a.aturan)
	}
	return &h
}

// ---- membaca aturannya ----

// potongTiga membagi perintah menjadi tiga bagian. Garis miring terbalik dibiarkan, karena bagian dari regex.
func potongTiga(s string) (l [3]string, err error) {
	for i := range l {
		s = strings.TrimLeft(s, " \t")
		if i == 2 && strings.HasPrefix(s, "[") { // [NC, L]: spasi di dalamnya dibiarkan
			l[2] = strings.TrimRight(s, " \t")
			return l, nil
		}
		kutip := byte(0)
		if s != "" && (s[0] == '"' || s[0] == '\'') {
			kutip, s = s[0], s[1:]
		}
		n := 0
		for ; n < len(s); n++ {
			spasi := s[n] == ' ' || s[n] == '\t'
			if spasi && kutip == 0 || kutip != 0 && s[n] == kutip {
				break
			}
			if s[n] == '\\' && n+1 < len(s) && (s[n+1] == ' ' || s[n+1] == '\t') {
				n++
			}
		}
		n = min(n, len(s))
		l[i], s = s[:n], s[n:]
		if kutip != 0 && s != "" {
			s = s[1:]
		}
	}
	if l[1] == "" {
		return l, errors.New("isinya kurang")
	}
	return l, nil
}

// bacaTanda memanggil atur untuk tiap isi kurung siku, misalnya [R=301,L].
func bacaTanda(s string, atur func(nama, nilai string) error) error {
	if s == "" {
		return nil
	}
	isi, buka := strings.CutPrefix(s, "[")
	isi, tutup := strings.CutSuffix(isi, "]")
	if !buka || !tutup {
		return fmt.Errorf("tanda %s salah", s)
	}
	for x := range strings.SplitSeq(isi, ",") {
		nama, nilai, _ := strings.Cut(strings.TrimSpace(x), "=")
		if nama == "" {
			continue
		}
		if err := atur(strings.ToLower(nama), nilai); err != nil {
			return err
		}
	}
	return nil
}

var syaratBerkas = map[string]bool{"-f": true, "-d": true, "-s": true, "-l": true, "-L": true, "-h": true, "-x": true, "-F": true, "-U": true}

func buatSyarat(s string) (c syaratTulis, err error) {
	l, err := potongTiga(s)
	if err != nil {
		return c, err
	}
	err = bacaTanda(l[2], func(nama, _ string) error {
		switch nama {
		case "nc", "nocase":
			c.samaBesar = true
		case "or", "ornext":
			c.atau = true
		case "nv", "novary":
		default:
			return fmt.Errorf("tanda %s tidak dikenal", nama)
		}
		return nil
	})
	if err != nil {
		return c, err
	}
	if strings.EqualFold(l[0], "expr") {
		return c, errors.New("RewriteCond expr belum didukung")
	}
	c.uji = l[0]
	b, bukan := strings.CutPrefix(l[1], "!")
	c.bukan = bukan
	switch {
	case syaratBerkas[b]:
		c.cara = b
		return c, nil
	case len(b) > 1 && b[0] == '=':
		c.cara, c.banding = "=", b[1:]
		if c.banding == `""` {
			c.banding = ""
		}
		return c, nil
	case len(b) > 1 && (b[0] == '<' || b[0] == '>'):
		c.cara, c.banding = b[:1], b[1:]
		if x, ada := strings.CutPrefix(c.banding, "="); ada {
			c.cara, c.banding = c.cara+"=", x
		}
		return c, nil
	case len(b) > 3 && b[0] == '-' && slices.Contains([]string{"-lt", "-le", "-eq", "-ne", "-gt", "-ge"}, b[:3]):
		c.cara, c.banding = b[:3], b[3:]
		return c, nil
	}
	c.pola, err = buatPola(b, c.samaBesar)
	return c, err
}

func buatAturanTulis(s string, syarat []syaratTulis) (a aturanTulis, err error) {
	l, err := potongTiga(s)
	if err != nil {
		return a, err
	}
	samaBesar := false
	a.status, a.syarat = 302, syarat
	err = bacaTanda(l[2], func(nama, nilai string) error {
		switch nama {
		case "b":
			a.lolos, a.hurufLolos = true, nilai
		case "c", "chain":
			a.rantai = true
		case "co", "cookie":
			a.kuki = append(a.kuki, nilai)
		case "dpi", "discardpath":
			a.buangSisa = true
		case "e", "env":
			a.env = append(a.env, nilai)
		case "end":
			a.tamat = true
		case "f", "forbidden":
			a.jawab = 403
		case "g", "gone":
			a.jawab = 410
		case "l", "last", "pt", "passthrough":
			a.terakhir = true
		case "n", "next":
			a.ulangi = true
		case "nc", "nocase":
			samaBesar = true
		case "ne", "noescape":
			a.mentah = true
		case "ns", "nosubreq":
			a.tanpaSub = true
		case "p", "proxy":
			a.proxy = true
		case "qsa", "qsappend":
			a.tambah = true
		case "qsd", "qsdiscard":
			a.buang = true
		case "qsl", "qslast":
			a.paling = true
		case "r", "redirect":
			a.alihkan = true
			if nilai != "" {
				n, ada := statusAlih[strings.ToLower(nilai)]
				if !ada {
					var err error
					if n, err = strconv.Atoi(nilai); err != nil || n < 200 || http.StatusText(n) == "" {
						return fmt.Errorf("R=%s bukan kode status", nilai)
					}
				}
				if a.status = n; n < 300 || n >= 400 {
					a.jawab = n
				}
			}
		case "s", "skip":
			n, err := strconv.Atoi(nilai)
			if err != nil || n < 0 {
				return fmt.Errorf("S=%s bukan angka", nilai)
			}
			a.lewati = n
		case "t", "type":
			a.jenis = nilai
		case "bnp", "backrefnoplus", "bctls", "bne", "h", "handler", "unsafeallow3f", "unsafeprefixstat", "unc":
		default:
			return fmt.Errorf("tanda %s tidak dikenal", nama)
		}
		return nil
	})
	if err != nil {
		return a, err
	}
	b, bukan := strings.CutPrefix(l[0], "!")
	a.bukan, a.ganti = bukan, l[1]
	a.tetap = a.ganti == "-" || a.jawab != 0
	if strings.HasSuffix(a.ganti, "?") { // ? di ujung membuang query lama
		if a.tambah {
			a.paling = true
		} else {
			a.kosong, a.ganti = true, a.ganti[:len(a.ganti)-1]
		}
	} else if a.buang && !strings.Contains(a.ganti, "?") {
		a.kosong = true
	}
	a.pola, err = buatPola(b, samaBesar)
	return a, err
}

// ---- menjalankannya ----

// tangkapan adalah kelompok regex yang bisa dirujuk: $1 dari RewriteRule dan %1 dari RewriteCond.
type tangkapan struct {
	teks  string
	letak []int
}

func (t tangkapan) ke(n int) string {
	if 2*n+1 >= len(t.letak) || t.letak[2*n] < 0 {
		return ""
	}
	return t.teks[t.letak[2*n]:t.letak[2*n+1]]
}

type rujukan struct{ aturan, syarat tangkapan }

// tulis menjalankan RewriteRule. ulang berisi alamat baru yang harus ditelusuri dari awal.
func (p *putaran) tulis(t *tulisUlang) (h tujuan, ulang string) {
	if t == nil || t.nyala != ya || len(t.aturan) == 0 || p.tamat || !t.tanpaGaris && p.nama+"/" == t.folder {
		return h, ""
	}
	gagal := func(status int, pesan string) (tujuan, string) {
		p.s.catat(p.r, "%s", pesan)
		return tujuan{status: status}, ""
	}
	nama, args, sisa, berubah, mentah, putar := p.nama, p.args, p.sisa, false, false, 0
	defer func() { p.nama, p.sisa = nama, sisa }()
	p.status = 302
	for i := 0; i < len(t.aturan); i++ {
		a := &t.aturan[i]
		if p.sub && (a.tanpaSub || a.alihkan) {
			continue
		}
		if !p.cocokkan(a, t) {
			for i < len(t.aturan) && t.aturan[i].rantai {
				i++
			}
			continue
		}
		switch {
		case a.jawab != 0:
			return tujuan{status: a.jawab}, ""
		case a.proxy:
			return gagal(500, "RewriteRule dengan tanda P belum didukung")
		case len(p.nama) > maksAlamat:
			return gagal(500, "RewriteRule terus memanjangkan alamatnya")
		}
		if !a.tetap {
			berubah, mentah = true, a.mentah
		}
		if a.tamat {
			p.tamat = true
		}
		if a.tamat || a.terakhir {
			break
		}
		if a.ulangi {
			if putar++; putar > maksUlang {
				return gagal(500, "RewriteRule dengan tanda N tidak pernah selesai")
			}
			i = -1
			continue
		}
		i += a.lewati
	}
	switch {
	case !berubah || p.nama == nama: // yang hasilnya sama tidak diulang, supaya tidak berputar
		return h, ""
	case skema(p.nama) == 0:
		return h, p.keAlamat(t, p.nama)
	}
	tuju := p.nama
	if !mentah {
		n := skema(tuju)
		if i := strings.IndexByte(tuju[n:], '/'); i >= 0 && tuju[n-1] == '/' {
			tuju = tuju[:n+i] + lolosJalur(tuju[n+i:])
		}
	}
	if p.args != "" {
		if !mentah && p.args != args {
			p.args = lolosQuery(p.args)
		}
		tuju += "?" + p.args
	}
	p.args = args
	return tujuan{status: p.status, alih: p.lokasi(tuju)}, ""
}

// cocokkan memeriksa satu RewriteRule beserta syaratnya, lalu mengganti alamatnya.
func (p *putaran) cocokkan(a *aturanTulis, t *tulisUlang) bool {
	alamat := strings.TrimPrefix(p.nama+p.sisa, t.folder)
	m := a.pola.cari(alamat)
	if (m != nil) == a.bukan {
		return false
	}
	k := &rujukan{aturan: tangkapan{alamat, m}}
	for i := 0; i < len(a.syarat); i++ {
		c := &a.syarat[i]
		benar := p.uji(c, k)
		if !c.atau && !benar {
			return false
		}
		if c.atau && benar { // sisa rangkaian [OR] tidak perlu diperiksa
			for i < len(a.syarat) && a.syarat[i].atau {
				i++
			}
		}
	}
	ganti := ""
	if !a.tetap {
		ganti = p.kembangkan(a.ganti, k, a)
	}
	for _, x := range a.env {
		nama, nilai, _ := strings.Cut(p.kembangkan(x, k, nil), ":")
		p.pasangEnv(nama, nilai)
	}
	for _, x := range a.kuki {
		p.pasangKuki(p.kembangkan(x, k, nil))
	}
	if a.jenis != "" {
		p.jenis = p.kembangkan(a.jenis, k, nil)
	}
	if a.tetap {
		return true
	}
	p.nama = p.pisahQuery(ganti, a)
	if a.buangSisa {
		p.sisa = ""
	}
	n := skema(p.nama)
	if n == 0 && !strings.HasPrefix(p.nama, "/") {
		p.nama = t.folder + p.nama
	}
	if a.alihkan {
		if n == 0 {
			p.nama = p.asal.skema + "://" + p.r.Host + p.keAlamat(t, p.nama)
		}
		p.status = a.status
		return true
	}
	if n > 0 {
		// Alamat lengkap yang menuju situs ini sendiri tidak perlu lewat pengunjung.
		host, jalur, _ := strings.Cut(p.nama[n:], "/")
		if strings.EqualFold(p.nama[:n], p.asal.skema+"://") && strings.EqualFold(host, p.r.Host) {
			p.nama = "/" + jalur
		} else {
			p.status = a.status
		}
	}
	return true
}

// pisahQuery memisahkan query dari alamat barunya. Tanda ? yang berasal dari alamat pengunjung sudah ditandai \x00, supaya
// pengunjung tidak bisa menyelipkan query.
func (p *putaran) pisahQuery(s string, a *aturanTulis) string {
	n := skema(s)
	i := strings.IndexByte(s[n:], '?')
	if a.paling {
		i = strings.LastIndexByte(s[n:], '?')
	}
	switch {
	case a.kosong:
		p.args = ""
	case n > 0 && s[n-1] != '/': // mailto: dan sejenisnya tidak punya query
		p.args = ""
	default:
		if a.buang {
			p.args = ""
		}
		if i < 0 {
			break
		}
		q := s[n+i+1:]
		s = s[:n+i]
		if a.tambah {
			if q == "" {
				q = p.args
			} else {
				q += "&" + p.args
			}
		}
		p.args = lolosSpasi(strings.ReplaceAll(strings.TrimSuffix(q, "&"), "\x00", "?"))
	}
	return strings.ReplaceAll(s, "\x00", "?")
}

// keAlamat mengubah letak di disk menjadi alamat web.
func (p *putaran) keAlamat(t *tulisUlang, nama string) string {
	if x, ada := strings.CutPrefix(nama, t.folder); ada && t.dasar != "" {
		return t.dasar + x
	}
	if x, ada := strings.CutPrefix(nama, p.s.folder+"/"); ada {
		return "/" + x
	}
	return nama
}

func (p *putaran) uji(c *syaratTulis, k *rujukan) (benar bool) {
	teks := p.kembangkan(c.uji, k, nil)
	switch c.cara {
	case "":
		m := c.pola.cari(teks)
		if benar = m != nil; benar && !c.bukan {
			k.syarat = tangkapan{teks, m}
		}
	case "=":
		benar = teks == c.banding || c.samaBesar && strings.EqualFold(teks, c.banding)
	case "<", "<=", ">", ">=":
		n := cmp.Or(cmp.Compare(len(teks), len(c.banding)), cmp.Compare(teks, c.banding)) // Apache membandingkan panjangnya dulu
		benar = n < 0 && c.cara[0] == '<' || n > 0 && c.cara[0] == '>' || n == 0 && len(c.cara) == 2
	case "-lt", "-le", "-eq", "-ne", "-gt", "-ge":
		n := cmp.Compare(angkaDepan(teks), angkaDepan(c.banding))
		benar = map[string]bool{"-lt": n < 0, "-le": n <= 0, "-eq": n == 0, "-ne": n != 0, "-gt": n > 0, "-ge": n >= 0}[c.cara]
	case "-U":
		j := p.s.telusuri(rapikan("/" + strings.TrimLeft(teks, "/")))
		benar = j.folder || j.st != nil
	default:
		benar = p.ujiBerkas(c.cara, teks)
	}
	return benar != c.bukan
}

func (p *putaran) ujiBerkas(cara, nama string) bool {
	if nama == p.asli && cara != "-l" && cara != "-L" && cara != "-h" { // sudah diketahui, jadi disk tidak perlu ditanya lagi
		switch {
		case cara == "-d":
			return p.folder
		case p.st == nil || cara == "-f" || cara == "-F":
			return p.st != nil && p.st.Mode().IsRegular()
		}
	}
	if !filepath.IsAbs(nama) || strings.IndexByte(nama, 0) >= 0 {
		return false
	}
	baca := os.Stat
	if cara == "-l" || cara == "-L" || cara == "-h" {
		baca = os.Lstat
	}
	st, err := baca(nama)
	if err != nil {
		return false
	}
	switch cara {
	case "-d":
		return st.IsDir()
	case "-s":
		return st.Mode().IsRegular() && st.Size() > 0
	case "-x":
		return st.Mode().IsRegular() && st.Mode()&0o111 != 0
	case "-l", "-L", "-h":
		return st.Mode()&os.ModeSymlink != 0
	}
	return st.Mode().IsRegular()
}

// kembangkan mengganti $1, %1, dan %{NAMA}. a diisi untuk alamat pengganti di RewriteRule.
func (p *putaran) kembangkan(s string, k *rujukan, a *aturanTulis) string {
	if !strings.ContainsAny(s, `\$%`) {
		return s
	}
	var b strings.Builder
	query := a != nil && skema(s) > 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		lagi := byte(0)
		if i+1 < len(s) {
			lagi = s[i+1]
		}
		switch {
		case c == '\\' && lagi != 0:
			b.WriteByte(lagi)
			i++
		case (c == '%' || c == '$') && lagi == '{':
			n := tutupKurawal(s[i+2:])
			if n < 0 {
				b.WriteByte(c)
				continue
			}
			nama := s[i+2 : i+2+n]
			i += 2 + n
			if c == '$' { // RewriteMap tidak ada di .htaccess, jadi yang dipakai nilai bawaannya
				_, bawaan, _ := strings.Cut(nama, "|")
				b.WriteString(p.kembangkan(bawaan, k, nil))
				continue
			}
			nilai := p.variabel(nama)
			if a != nil && (nama == "REQUEST_URI" || nama == "REQUEST_FILENAME" || nama == "PATH_INFO") {
				nilai = strings.ReplaceAll(nilai, "?", "\x00")
			}
			b.WriteString(nilai)
		case (c == '%' || c == '$') && lagi >= '0' && lagi <= '9':
			i++
			if c == '%' {
				b.WriteString(k.syarat.ke(int(lagi - '0')))
				continue
			}
			nilai := k.aturan.ke(int(lagi - '0'))
			switch {
			case a == nil:
			case a.lolos && query:
				nilai = lolosHuruf(nilai, a.hurufLolos)
			default:
				nilai = strings.ReplaceAll(nilai, "?", "\x00")
			}
			b.WriteString(nilai)
		default:
			query = query || c == '?'
			b.WriteByte(c)
		}
	}
	return b.String()
}

func tutupKurawal(s string) int {
	dalam := 1
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '{':
			dalam++
		case '}':
			if dalam--; dalam == 0 {
				return i
			}
		}
	}
	return -1
}

// variabel memberi isi %{NAMA}. Yang tidak dikenal kosong, sama seperti di Apache.
func (p *putaran) variabel(nama string) string {
	if a, b, ada := strings.Cut(nama, ":"); ada {
		switch strings.ToUpper(a) {
		case "HTTP":
			return p.kepala(b)
		case "ENV":
			if x, ada := p.env[b]; ada {
				return x
			}
			return os.Getenv(b)
		case "LA-U", "LA-F":
			return p.variabel(b)
		}
		return ""
	}
	r, kini := p.r, time.Now
	switch nama = strings.ToUpper(nama); nama {
	case "REQUEST_FILENAME", "SCRIPT_FILENAME":
		return p.nama
	case "REQUEST_URI":
		return p.uri
	case "QUERY_STRING":
		return p.args
	case "PATH_INFO":
		return p.sisa
	case "THE_REQUEST":
		return r.Method + " " + r.RequestURI + " " + r.Proto
	case "REQUEST_METHOD":
		return r.Method
	case "HTTPS":
		if p.asal.skema == "https" {
			return "on"
		}
		return "off"
	case "REQUEST_SCHEME":
		return p.asal.skema
	case "SERVER_NAME":
		return p.asal.nama
	case "SERVER_PORT":
		return p.asal.portTuju
	case "SERVER_ADDR":
		return p.asal.sini
	case "SERVER_PROTOCOL":
		return r.Proto
	case "SERVER_SOFTWARE":
		return "azzuraphp"
	case "REMOTE_ADDR", "REMOTE_HOST", "CONN_REMOTE_ADDR":
		return p.asal.ip
	case "REMOTE_PORT":
		return p.asal.port
	case "REMOTE_USER":
		return p.pengguna
	case "DOCUMENT_ROOT", "CONTEXT_DOCUMENT_ROOT":
		return p.s.folder
	case "IS_SUBREQ":
		return strconv.FormatBool(p.sub)
	case "HTTP_HOST", "HTTP_USER_AGENT", "HTTP_REFERER", "HTTP_COOKIE", "HTTP_FORWARDED", "HTTP_ACCEPT", "HTTP_PROXY_CONNECTION":
		return p.kepala(strings.ReplaceAll(nama[len("HTTP_"):], "_", "-"))
	case "TIME":
		return kini().Format("20060102150405")
	case "TIME_YEAR":
		return kini().Format("2006")
	case "TIME_MON":
		return kini().Format("01")
	case "TIME_DAY":
		return kini().Format("02")
	case "TIME_HOUR":
		return kini().Format("15")
	case "TIME_MIN":
		return kini().Format("04")
	case "TIME_SEC":
		return kini().Format("05")
	case "TIME_WDAY":
		return strconv.Itoa(int(kini().Weekday()))
	}
	return ""
}

func (p *putaran) kepala(nama string) string {
	if strings.EqualFold(nama, "Host") {
		return p.r.Host
	}
	pisah := ", "
	if strings.EqualFold(nama, "Cookie") {
		pisah = "; "
	}
	return strings.Join(p.r.Header.Values(nama), pisah)
}

// pasangKuki membaca CO=nama:isi:domain:menit:folder:secure:httponly:samesite.
func (p *putaran) pasangKuki(s string) {
	pisah := ":"
	if x, ada := strings.CutPrefix(s, ";"); ada {
		s, pisah = x, ";"
	}
	l := append(strings.Split(s, pisah), make([]string, 8)...)
	if l[0] == "" {
		return
	}
	k := l[0] + "=" + l[1] + "; path=" + cmp.Or(l[4], "/")
	if l[2] != "" && l[2] != "-" {
		k += "; domain=" + l[2]
	}
	if n := angkaDepan(l[3]); n != 0 {
		k += "; expires=" + time.Now().Add(time.Duration(n)*time.Minute).UTC().Format("Mon, 02-Jan-2006 15:04:05 GMT")
	}
	nyala := func(s, nama string) bool {
		return s == "1" || strings.EqualFold(s, "true") || strings.EqualFold(s, nama)
	}
	if nyala(l[5], "secure") {
		k += "; secure"
	}
	if nyala(l[6], "httponly") {
		k += "; HttpOnly"
	}
	if l[7] != "" && l[7] != "0" && l[7] != "false" {
		k += "; SameSite=" + l[7]
	}
	p.kuki = append(p.kuki, k)
}

// ---- alamat ----

// skema memberi panjang awalan alamat lengkap, misalnya 8 untuk https://. Nol berarti alamat di situs ini.
func skema(s string) int {
	for _, x := range []string{"http://", "https://", "ftp://", "ws://", "wss://", "mailto:"} {
		if len(s) >= len(x) && strings.EqualFold(s[:len(x)], x) {
			return len(x)
		}
	}
	return 0
}

// rapikan membuang titik dan garis miring ganda, tetapi mempertahankan garis miring di ujung.
func rapikan(jalur string) string {
	b := path.Clean(jalur)
	if b != "/" && (strings.HasSuffix(jalur, "/") || strings.HasSuffix(jalur, "/.") || strings.HasSuffix(jalur, "/..")) {
		b += "/"
	}
	return b
}

func angkaDepan(s string) int {
	s = strings.TrimSpace(s)
	n := 0
	for n < len(s) && (s[n] >= '0' && s[n] <= '9' || n == 0 && (s[n] == '-' || s[n] == '+')) {
		n++
	}
	x, _ := strconv.Atoi(s[:n])
	return x
}

func lolos(s string, boleh func(i int, c byte) bool) string {
	var b strings.Builder
	for i := range len(s) {
		if boleh(i, s[i]) {
			b.WriteByte(s[i])
		} else {
			fmt.Fprintf(&b, "%%%02X", s[i])
		}
	}
	return b.String()
}

func hurufAngka(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func lolosJalur(s string) string {
	return lolos(s, func(_ int, c byte) bool { return hurufAngka(c) || strings.IndexByte("$-_.+!*'(),:@&=/~", c) >= 0 })
}

// lolosQuery membiarkan %XX yang sudah benar, supaya isinya tidak diubah dua kali.
func lolosQuery(s string) string {
	return lolos(s, func(i int, c byte) bool {
		if c == '%' {
			if i+2 >= len(s) {
				return false
			}
			_, err := strconv.ParseUint(s[i+1:i+3], 16, 8)
			return err == nil
		}
		return hurufAngka(c) || strings.IndexByte("$-_.+!*'(),:@&=/~;?[]|", c) >= 0
	})
}

// lolosSpasi: spasi dan huruf kendali tidak boleh ada di query.
func lolosSpasi(s string) string {
	if strings.IndexFunc(s, func(c rune) bool { return c <= ' ' || c == 0x7f }) < 0 {
		return s
	}
	return lolos(s, func(_ int, c byte) bool { return c > ' ' && c != 0x7f })
}

// lolosHuruf dipakai tanda B: semua selain huruf dan angka, atau hanya huruf yang disebut.
func lolosHuruf(s, huruf string) string {
	return lolos(s, func(_ int, c byte) bool {
		if huruf != "" {
			return strings.IndexByte(huruf, c) < 0
		}
		return hurufAngka(c) || c == '_' || c == '-' || c == '.'
	})
}
