package main

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

// pilih adalah pilihan On atau Off yang bisa juga tidak disebut.
type pilih int8

const (
	ya    pilih = 1
	tidak pilih = -1
)

// aturan adalah isi satu .htaccess, atau satu bagian <Files> di dalamnya. Yang kosong berarti tidak disebut.
type aturan struct {
	salah       bool // ada perintah yang keliru, jadi foldernya tidak dibuka
	tulis       *tulisUlang
	syarat      *syarat    // Require
	lama        *aksesLama // Order, Allow, Deny, dan Satisfy
	https       bool       // SSLRequireSSL
	ditutup     bool       // memakai aturan akses yang belum didukung
	caraMasuk   string     // AuthType
	namaMasuk   string     // AuthName
	berkasMasuk string     // AuthUserFile
	alih        []pengalihan
	galat       map[int]string // ErrorDocument
	indeks      []string       // DirectoryIndex
	cadangan    string         // FallbackResource
	garis       pilih          // DirectorySlash
	kepala      []aturKepala   // Header
	minta       []aturKepala   // RequestHeader
	tandai      []tandaEnv     // SetEnvIf dan BrowserMatch
	env         map[string]*string
	php         map[string]string // php_value
	mesinPHP    pilih             // php_flag engine
	umurNyala   pilih             // ExpiresActive
	umur        map[string]umur   // menurut jenis isinya, dan "" untuk bawaannya
	jenis       map[string]string // AddType, menurut akhiran nama berkas
	huruf       map[string]string // AddCharset
	bungkus     map[string]string // AddEncoding
	paksa       string            // ForceType
	hurufBawaan string            // AddDefaultCharset
	tertutup    map[string]bool   // akhiran berkas kode yang tidak bisa dijalankan, jadi tidak pernah dikirim
	bagian      []bagian
}

type bagian struct {
	kena func(nama string) bool
	aturan
}

var tanpaAturan aturan

func gabungPeta[N any](i, a map[string]N) map[string]N {
	if len(i) == 0 || len(a) == 0 {
		if len(i) == 0 {
			return a
		}
		return i
	}
	h := maps.Clone(i)
	maps.Copy(h, a)
	return h
}

// timpa menggabungkan aturan folder anak ke aturan induknya, menurut kebiasaan tiap modul di Apache.
func (i *aturan) timpa(a *aturan) *aturan {
	if i == &tanpaAturan {
		return a
	}
	h := *i
	h.salah = i.salah || a.salah
	h.https = i.https || a.https
	h.ditutup = i.ditutup || a.ditutup
	h.tulis = i.tulis.timpa(a.tulis)
	h.syarat = cmp.Or(a.syarat, i.syarat)
	h.lama = cmp.Or(a.lama, i.lama)
	for _, x := range [][2]*string{{&h.caraMasuk, &a.caraMasuk}, {&h.namaMasuk, &a.namaMasuk}, {&h.berkasMasuk, &a.berkasMasuk},
		{&h.cadangan, &a.cadangan}, {&h.paksa, &a.paksa}, {&h.hurufBawaan, &a.hurufBawaan}} {
		*x[0] = cmp.Or(*x[1], *x[0])
	}
	h.garis, h.mesinPHP, h.umurNyala = cmp.Or(a.garis, i.garis), cmp.Or(a.mesinPHP, i.mesinPHP), cmp.Or(a.umurNyala, i.umurNyala)
	if a.indeks != nil {
		h.indeks = a.indeks
	}
	h.alih = slices.Concat(a.alih, i.alih)
	h.kepala = slices.Concat(i.kepala, a.kepala)
	h.minta = slices.Concat(i.minta, a.minta)
	h.tandai = slices.Concat(i.tandai, a.tandai)
	if len(a.galat) > 0 {
		h.galat = maps.Clone(a.galat)
		for k, v := range i.galat {
			if _, ada := h.galat[k]; !ada {
				h.galat[k] = v
			}
		}
	}
	h.env = gabungPeta(i.env, a.env)
	h.php = gabungPeta(i.php, a.php)
	h.umur = gabungPeta(i.umur, a.umur)
	h.jenis = gabungPeta(i.jenis, a.jenis)
	h.huruf = gabungPeta(i.huruf, a.huruf)
	h.bungkus = gabungPeta(i.bungkus, a.bungkus)
	h.tertutup = gabungPeta(i.tertutup, a.tertutup)
	return &h
}

// gabungkan menyusun aturan yang berlaku untuk satu berkas: dari folder web ke bawah, lalu semua bagian <Files> yang cocok.
func gabungkan(l []*aturan, nama string) *aturan {
	h := &tanpaAturan
	for _, a := range l {
		h = h.timpa(a)
	}
	for _, a := range l {
		for i := range a.bagian {
			if a.bagian[i].kena(nama) {
				h = h.timpa(&a.bagian[i].aturan)
			}
		}
	}
	return h
}

// ---- mencari berkasnya ----

// jejak adalah hasil menelusuri satu alamat dari folder web ke bawah.
type jejak struct {
	nama   string     // letaknya di disk, sampai bagian pertama yang tidak ada
	sisa   string     // alamat di belakangnya
	folder bool       // nama adalah folder
	st     keterangan // kosong: tidak ada, atau folder
	aturan []*aturan  // .htaccess dari folder web sampai ke foldernya
}

// catatanFolder menyimpan .htaccess yang sudah dibaca. Folder yang tidak punya juga dicatat, supaya disk tidak ditanya terus.
type catatanFolder struct {
	dicek time.Time
	ubah  time.Time
	besar int64
	isi   *aturan
}

const (
	lamaCatatan = time.Second // sesudah ini berkasnya dicek lagi
	maksCatatan = 4096
	maksAturan  = 1 << 20
)

// telusuri menerima alamat yang sudah dirapikan.
func (s *situs) telusuri(jalur string) (j jejak) {
	if a, _, _ := s.folderIni(""); a != nil {
		j.aturan = append(j.aturan, a)
	}
	for i := 0; ; {
		n := strings.IndexByte(jalur[i+1:], '/')
		if n < 0 {
			if n = len(jalur); n == i+1 { // garis miring di ujung nama folder
				j.nama, j.folder = s.folder+jalur, true
				return j
			}
		} else {
			n += i + 1
		}
		var a *aturan
		if n < len(jalur) {
			a, j.folder, j.st = s.folderIni(jalur[:n])
		} else if _, j.st = s.stat(jalur); j.st.folder() {
			a, j.folder, j.st = s.folderIni(jalur)
		}
		if a != nil {
			j.aturan = append(j.aturan, a)
		}
		if !j.folder || n == len(jalur) {
			j.nama, j.sisa = s.folder+jalur[:n], jalur[n:]
			return j
		}
		i, j.folder = n, false
	}
}

// folderIni memberi isi .htaccess di satu folder. st terisi kalau yang ada di situ ternyata bukan folder.
func (s *situs) folderIni(jalur string) (a *aturan, folder bool, st keterangan) {
	s.kunci.Lock()
	defer s.kunci.Unlock()
	kini := time.Now()
	c := s.catatanHt[jalur]
	if c != nil && kini.Sub(c.dicek) < lamaCatatan {
		return c.isi, true, st
	}
	if jalur != "" {
		if _, st = s.stat(jalur); !st.folder() {
			delete(s.catatanHt, jalur)
			return nil, false, st
		}
	}
	if c == nil {
		if len(s.catatanHt) >= maksCatatan || s.catatanHt == nil {
			s.catatanHt = map[string]*catatanFolder{}
		}
		c = &catatanFolder{}
		s.catatanHt[jalur] = c
	}
	c.dicek = kini
	nama, st := s.stat(jalur + "/.htaccess")
	switch {
	case !st.biasa():
		c.isi, c.ubah, c.besar = nil, time.Time{}, 0
	case c.isi == nil || c.isi == takTerbaca || !st.ubah.Equal(c.ubah) || st.besar != c.besar:
		c.isi, c.ubah, c.besar = s.bacaAturan(nama, jalur, c.isi), st.ubah, st.besar
	}
	return c.isi, true, keterangan{}
}

// takTerbaca: .htaccess-nya ada tetapi tidak bisa dibaca. Lebih baik foldernya ditutup daripada aturannya diam-diam hilang.
var takTerbaca = &aturan{salah: true}

func (s *situs) bacaAturan(nama, jalur string, lama *aturan) *aturan {
	catat := func(baris int, pesan string) { fmt.Fprintf(s.log, "%s/.htaccess baris %d: %s\n", jalur, baris, pesan) }
	f, err := os.Open(nama)
	var isi []byte
	if err == nil {
		isi, err = io.ReadAll(io.LimitReader(f, maksAturan))
		f.Close()
	}
	if err != nil {
		if lama != takTerbaca { // dicoba lagi tiap detik, tetapi cukup dicatat sekali
			catat(0, "tidak bisa dibaca")
		}
		return takTerbaca
	}
	return uraiAturan(string(isi), s.folder+jalur+"/", catat)
}

// ---- satu permintaan ----

// putaran mencocokkan satu permintaan dengan .htaccess. Alamatnya bisa diganti beberapa kali sebelum ketemu jawabannya.
type putaran struct {
	s    *situs
	r    *permintaan
	asal asal
	jejak
	ditelusuri bool   // jejaknya sudah ada
	asli       string // nama sebelum diganti RewriteRule
	uri, args  string
	at         *aturan
	env        map[string]string
	kuki       []string
	jenis      string // dari RewriteRule dengan tanda T
	pengguna   string
	dulu       string // pengguna di alamat sebelum dialihkan
	digalatkan *jejak // alamat yang halaman galatnya sedang disiapkan
	status     int
	sub        bool // sedang mencoba halaman depan folder
	tamat      bool // RewriteRule dengan tanda END sudah dijalankan
	mandiri    bool // .htaccess-nya mengurus alamat yang tidak ada, jadi tidak diserahkan begitu saja ke index.php
}

const maksAlih = 10 // sama seperti LimitInternalRecursion bawaan Apache

func (p *putaran) pasangEnv(nama, nilai string) {
	if x, hapus := strings.CutPrefix(nama, "!"); hapus {
		delete(p.env, x)
		return
	}
	if p.env == nil {
		p.env = map[string]string{}
	}
	if nama != "PHP_VALUE" && nama != "PHP_ADMIN_VALUE" { // dibaca PHP-FPM sebagai setelan, dan menempel di pekerjanya
		p.env[nama] = nilai
	}
}

// jalankan mengulang sampai alamatnya tidak diganti lagi. status adalah 200, atau status galat yang sedang dibuatkan halamannya.
func (p *putaran) jalankan(uri, args string, status int) (t tujuan) {
	p.args = args
	var dari, dariArgs string
	for n := 0; ; n++ {
		var ulang string
		t, ulang = p.langkah(uri, false)
		if ulang == "" {
			break
		}
		if n == maksAlih {
			p.s.catat(p.r, ".htaccess mengganti alamatnya terus-menerus")
			return tujuan{status: 500}
		}
		dari, dariArgs = p.uri, args
		args, uri = p.args, rapikan(ulang)
		p.wariskan(status)
	}
	if dari != "" && t.skrip != "" {
		p.pasangEnv("REDIRECT_URL", dari)
		if dariArgs != "" {
			p.pasangEnv("REDIRECT_QUERY_STRING", dariArgs)
		}
	}
	return t
}

// wariskan: variabel dari putaran sebelumnya diberi awalan REDIRECT_.
func (p *putaran) wariskan(status int) {
	lama := p.env
	p.env = map[string]string{"REDIRECT_STATUS": strconv.Itoa(status)}
	for k, v := range lama {
		p.env["REDIRECT_"+k] = v
	}
	p.dulu = cmp.Or(p.pengguna, p.dulu)
}

// langkah mencari jawaban untuk satu alamat. ulang terisi kalau alamatnya diganti dan harus ditelusuri dari awal.
func (p *putaran) langkah(uri string, sub bool) (t tujuan, ulang string) {
	p.uri, p.sub = uri, sub
	if !p.ditelusuri {
		p.jejak = p.s.telusuri(uri)
	}
	p.ditelusuri = false
	p.asli = p.nama
	p.at = gabungkan(p.aturan, p.nama[strings.LastIndexByte(p.nama, '/')+1:])
	for _, a := range p.aturan {
		if a.tulis != nil && a.tulis.nyala == ya && len(a.tulis.aturan) > 0 || a.cadangan != "" || a.galat[404] != "" {
			p.mandiri = true
		}
	}
	if p.at.salah {
		return tujuan{status: 500}, ""
	}
	if !sub {
		for i := range p.at.tandai {
			p.at.tandai[i].pasang(p)
		}
	}
	diperiksa := p.digalatkan != nil && p.seaturan(p.digalatkan)
	if p.digalatkan = nil; !diperiksa {
		p.pengguna = "" // alamat yang baru bisa meminta nama dan sandi dari berkas lain
		if n := p.periksaAkses(); n != 0 {
			return tujuan{status: n}, ""
		}
	}
	args := p.args
	if t, ulang = p.tulis(p.at.tulis); t.status != 0 {
		return t, ""
	}
	if t = p.alihkan(args); t.status != 0 {
		return t, ""
	}
	for nama, nilai := range p.at.env {
		if nilai == nil {
			delete(p.env, nama)
		} else {
			p.pasangEnv(nama, *nilai)
		}
	}
	if t = p.tambahGaris(args); t.status != 0 {
		return t, ""
	}
	if ulang != "" {
		return t, ulang
	}
	return p.akhiri()
}

// seaturan: kedua alamat diatur .htaccess dan bagian <Files> yang sama persis. Seperti di Apache, halaman galat yang begitu tetap
// ditampilkan walaupun foldernya tertutup.
func (p *putaran) seaturan(x *jejak) bool {
	a, b := x.nama[strings.LastIndexByte(x.nama, '/')+1:], path.Base(p.nama)
	return !p.folder && slices.Equal(x.aturan, p.aturan) && kodePHP(a) == kodePHP(b) && !slices.ContainsFunc(p.aturan, func(y *aturan) bool {
		return slices.ContainsFunc(y.bagian, func(z bagian) bool { return z.kena(a) != z.kena(b) })
	})
}

func (p *putaran) halamanDepan() []string {
	switch l := p.at.indeks; {
	case l == nil:
		return []string{"index.php", "index.html"}
	case len(l) == 1 && l[0] == "disabled":
		return nil
	default:
		return l
	}
}

func (p *putaran) didalam(x string) string {
	if strings.HasPrefix(x, "/") {
		return x
	}
	return strings.TrimSuffix(p.uri, "/") + "/" + x
}

// tambahGaris mengalihkan /folder ke /folder/, supaya alamat relatif di halamannya benar. Sama seperti di Apache, ini didahulukan
// daripada alamat baru dari RewriteRule.
func (p *putaran) tambahGaris(args string) tujuan {
	if !p.folder || strings.HasSuffix(p.uri, "/") || p.at.garis == tidak ||
		!p.mandiri && !slices.ContainsFunc(p.halamanDepan(), func(x string) bool { return p.s.berkasAda(p.didalam(x)) }) {
		return tujuan{}
	}
	return tujuan{status: 301, alih: p.lokasi(lolosJalur(p.uri+"/") + sambungQuery(args))}
}

// akhiri memilih berkas untuk alamat yang sudah tidak diganti lagi.
func (p *putaran) akhiri() (t tujuan, ulang string) {
	if tertutup(p.uri) {
		return tujuan{status: 404}, ""
	}
	coba := func(uri string) bool { // halaman depan folder dan halaman cadangan ikut aturannya sendiri
		if !p.s.berkasAda(uri) {
			return false
		}
		simpan := *p
		p.tamat = false // di Apache, END hanya berlaku di permintaan yang memasangnya: pencarian halaman depan adalah permintaan sendiri
		t, ulang = p.langkah(uri, true)
		p.tamat = simpan.tamat
		if ulang != "" || t.status < 400 {
			p.pengguna = cmp.Or(p.pengguna, simpan.pengguna) // sandinya sudah diperiksa di alamat yang diminta
			return true
		}
		if t.status == 401 {
			simpan.at = p.at // nama yang tampil di kotak sandinya diatur di sana
		}
		*p, t = simpan, tujuan{status: t.status}
		return false
	}
	cadangan := func() bool {
		x := p.at.cadangan
		return x != "" && x != "disabled" && !p.sub && coba(x)
	}
	switch {
	case p.folder:
		if strings.HasSuffix(p.uri, "/") {
			l := p.halamanDepan()
			for _, x := range l {
				if coba(p.didalam(x)) {
					return t, ulang
				}
			}
			if t.status == 0 && len(l) > 0 && cadangan() {
				return t, ulang
			}
		}
		if t.status != 0 { // halaman depannya ada, tetapi tidak boleh dibuka
			return t, ""
		}
		t.status = 403 // daftar isi folder tidak pernah ditampilkan
	case p.st.ada && (p.sisa == "" || kodePHP(p.nama)):
		return p.berkasIni(), ""
	default:
		if cadangan() {
			return t, ulang
		}
		t.status = cmp.Or(t.status, 404)
		if path.Ext(p.uri) == ".php" {
			return tujuan{status: 404}, ""
		}
	}
	if !p.mandiri && !p.sub && coba(skripDepan) {
		return t, ulang
	}
	return t, ""
}

func (p *putaran) berkasIni() tujuan {
	t, x := p.s.layani(p.nama[len(p.s.folder):], p.jejak), strings.ToLower(path.Ext(p.nama))
	if p.at.tertutup[x] || t.skrip != "" && p.at.mesinPHP == tidak || t.berkas != "" && p.at.tertutup[semuaAkhiran] {
		return tujuan{status: 403}
	}
	return t
}

func sambungQuery(args string) string {
	if args == "" {
		return ""
	}
	return "?" + args
}

// lokasi menyiapkan kepala Location. Alamat ke situs ini sendiri dipendekkan, supaya tetap benar di belakang proxy.
func (p *putaran) lokasi(s string) string {
	if n := skema(s); n > 0 && strings.EqualFold(s[:n], p.asal.skema+"://") {
		if i := strings.IndexAny(s[n:]+"/", "/?#"); strings.EqualFold(s[n:min(n+i, len(s))], p.r.host) {
			if s = s[min(n+i, len(s)):]; !strings.HasPrefix(s, "/") {
				s = "/" + s
			}
		}
	}
	if skema(s) == 0 { // "//situs-lain" dibaca peramban sebagai situs lain
		s = "/" + strings.TrimLeft(s, `/\`)
	}
	return lolos(s, func(_ int, c byte) bool { return c > ' ' && c < 0x7f && c != '\\' })
}

// ---- Redirect ----

type pengalihan struct {
	status int
	dari   string // kosong: semua alamat di foldernya
	pola   *pola  // RedirectMatch
	ke     string
}

func (p *putaran) alihkan(args string) tujuan {
	for i := range p.at.alih {
		a := &p.at.alih[i]
		ke := ""
		if a.pola != nil {
			m := a.pola.cari(p.uri)
			if m == nil {
				continue
			}
			ke = isiRujukan(a.ke, tangkapan{p.uri, m})
			n := skema(ke)
			jalur, query, ada := strings.Cut(ke[n:], "?")
			if i := strings.IndexByte(jalur, '/'); n > 0 && i >= 0 {
				ke = ke[:n] + jalur[:i] + lolosQuery(jalur[i:])
			} else if n == 0 {
				ke = lolosQuery(jalur)
			}
			if ada {
				ke += "?" + query
			}
		} else if a.dari == "" {
			ke = a.ke
		} else {
			sisa, ada := awalanAlamat(p.uri, a.dari)
			if !ada {
				continue
			}
			ke = a.ke + lolosJalur(sisa)
		}
		if a.ke == "" {
			return tujuan{status: a.status}
		}
		if args != "" && !strings.Contains(ke, "?") {
			ke += "?" + args
		}
		return tujuan{status: a.status, alih: p.lokasi(ke)}
	}
	return tujuan{}
}

// awalanAlamat mencocokkan per bagian alamat: /lama cocok dengan /lama/1, tetapi tidak dengan /lamaran.
func awalanAlamat(uri, awalan string) (sisa string, ada bool) {
	sisa, ada = strings.CutPrefix(uri, awalan)
	return sisa, ada && (strings.HasSuffix(awalan, "/") || sisa == "" || sisa[0] == '/')
}

// isiRujukan mengganti $1 dan sejenisnya.
func isiRujukan(s string, t tangkapan) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '$' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9':
			i++
			b.WriteString(t.ke(int(s[i] - '0')))
		case s[i] == '\\' && i+1 < len(s):
			i++
			b.WriteByte(s[i])
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// ---- SetEnvIf ----

type tandaEnv struct {
	asal string
	nama *pola // nama kepalanya ditulis sebagai regex, misalnya ^Authorization$
	pola *pola
	isi  [][2]string // nama dan nilainya
}

func (a *tandaEnv) pasang(p *putaran) {
	nilai := ""
	switch strings.ToLower(a.asal) {
	case "remote_addr", "remote_host":
		nilai = p.asal.ip
	case "server_addr":
		nilai = p.asal.sini
	case "request_method":
		nilai = p.r.metode
	case "request_protocol":
		nilai = p.r.protokol
	case "request_uri":
		nilai = p.uri
	default:
		if a.nama != nil {
			for _, x := range p.r.kepala {
				if a.nama.cari(x.nama) != nil {
					nilai = p.kepala(x.nama)
				}
			}
		} else if nilai = p.kepala(a.asal); nilai == "" {
			nilai = p.env[a.asal]
		}
	}
	m := a.pola.cari(nilai)
	if m == nil {
		return
	}
	for _, x := range a.isi {
		p.pasangEnv(x[0], isiRujukan(x[1], tangkapan{nilai, m}))
	}
}

// ---- hak akses ----

// batas adalah <Limit GET POST> dan <LimitExcept GET POST>. Kosong berarti semua metode.
type batas struct {
	metode  []string
	kecuali bool
}

// kena: GET dan HEAD dianggap sama, seperti di Apache.
func (b *batas) kena(metode string) bool {
	if b == nil {
		return true
	}
	if metode == "HEAD" {
		metode = "GET"
	}
	return (slices.Contains(b.metode, metode) || metode == "GET" && slices.Contains(b.metode, "HEAD")) != b.kecuali
}

type hasil int8

const (
	netral hasil = iota
	boleh
	tolak
	perluMasuk // belum diketahui sebelum pengunjungnya memasukkan sandi
)

// syarat adalah satu Require, atau kumpulannya seperti <RequireAll>.
type syarat struct {
	akar  bool // kumpulan paling luar, sama artinya dengan <RequireAny>
	cek   func(p *putaran) hasil
	semua bool // <RequireAll>
	bukan bool
	batas *batas
	isi   []*syarat
}

func (x *syarat) kena(metode string) bool {
	if x.akar {
		return slices.ContainsFunc(x.isi, func(y *syarat) bool { return y.kena(metode) })
	}
	return x.batas.kena(metode)
}

// nilai: indukSemua berarti syarat ini di dalam <RequireAll>.
func (x *syarat) nilai(p *putaran, indukSemua bool) (h hasil) {
	if !x.kena(p.r.metode) {
		if indukSemua {
			return boleh
		}
		return tolak
	}
	if x.cek != nil {
		h = x.cek(p)
	}
	for _, y := range x.isi {
		n := y.nilai(p, x.semua)
		if n == netral {
			continue
		}
		if x.semua && n == tolak || !x.semua && n == boleh {
			h = n
			break
		}
		if h == netral || n == perluMasuk {
			h = n
		}
	}
	if x.bukan {
		if h == boleh {
			return tolak
		}
		return netral
	}
	return h
}

// aksesLama adalah Order, Allow, dan Deny dari Apache 2.2. Bawaannya "Order deny,allow".
type aksesLama struct {
	salahSatu    []perMetode // Satisfy any
	urut         []perMetode // "Order allow,deny": yang tidak disebut ditolak
	boleh, tolak []sumber
}

type perMetode struct {
	batas *batas
	nyala bool
}

type sumber struct {
	batas *batas
	cocok func(p *putaran) bool
}

// berlaku memberi isi perintah terakhir yang mengenai metode ini.
func berlaku(l []perMetode, metode string) (h bool) {
	for _, x := range l {
		if x.batas.kena(metode) {
			h = x.nyala
		}
	}
	return h
}

func (a *aksesLama) izinkan(p *putaran) bool {
	kena := func(l []sumber) bool {
		return slices.ContainsFunc(l, func(x sumber) bool { return x.batas.kena(p.r.metode) && x.cocok(p) })
	}
	if berlaku(a.urut, p.r.metode) {
		return kena(a.boleh) && !kena(a.tolak)
	}
	return kena(a.boleh) || !kena(a.tolak)
}

// periksaAkses menjawab 0 kalau boleh, atau status penolakannya.
func (p *putaran) periksaAkses() int {
	a := p.at
	if a.ditutup || a.https && p.asal.skema != "https" {
		return 403
	}
	if a.lama != nil {
		satu := berlaku(a.lama.salahSatu, p.r.metode)
		if b := a.lama.izinkan(p); b && satu {
			return 0
		} else if !b && !satu {
			return 403
		}
	}
	if a.syarat == nil {
		return 0
	}
	switch a.syarat.nilai(p, true) {
	case boleh:
		return 0
	case perluMasuk:
		if n := p.masuk(); n != 0 {
			return n
		}
		if a.syarat.nilai(p, true) == boleh {
			return 0
		}
		return 401
	}
	return 403
}

// alamatIP membaca bentuk yang diterima Apache: 10.1.2.3, 10.1, 10.0.0.0/8, dan 10.0.0.0/255.0.0.0.
func alamatIP(s string) (netip.Prefix, error) {
	a, b, ada := strings.Cut(s, "/")
	n := -1
	if !strings.Contains(a, ":") {
		l := strings.Split(strings.TrimSuffix(a, "."), ".")
		if len(l) < 4 {
			n = 8 * len(l)
			a = strings.Join(append(l, []string{"0", "0", "0"}[:4-len(l)]...), ".")
		}
	}
	ip, err := netip.ParseAddr(a)
	if err != nil {
		return netip.Prefix{}, err
	}
	if n < 0 {
		n = ip.BitLen()
	}
	if ada {
		if topeng, err := netip.ParseAddr(b); err == nil && topeng.Is4() {
			n = 0
			for _, x := range topeng.AsSlice() {
				for ; x&0x80 != 0; x <<= 1 {
					n++
				}
			}
		} else if n, err = strconv.Atoi(b); err != nil {
			return netip.Prefix{}, err
		}
	}
	return ip.Prefix(n)
}

func (p *putaran) dariIP(x netip.Prefix) bool {
	ip, err := netip.ParseAddr(p.asal.ip)
	return err == nil && x.Contains(ip.Unmap().WithZone(""))
}

func (p *putaran) lokal() bool {
	ip, err := netip.ParseAddr(p.asal.ip)
	return err == nil && (ip.Unmap().IsLoopback() || p.asal.ip == p.asal.sini)
}

// ---- menjawabnya ----

func (s *situs) ikutiAturan(j *jawaban, r *permintaan, jalur string, x jejak) {
	defer func() {
		switch x := recover(); x {
		case nil:
		case errRumit:
			s.catat(r, ".htaccess tidak bisa diterapkan: %v", errRumit)
			if j.putus = j.sudah; !j.sudah {
				j.siapkan()
				j.pesan(500, pesanTolak[500])
			}
		default:
			panic(x)
		}
	}()
	p := &putaran{s: s, r: r, asal: asalnya(r), jejak: x, ditelusuri: true}
	t := p.jalankan(jalur, r.args, 200)
	if t.status == 401 {
		j.kepala.pasang("WWW-Authenticate", fmt.Sprintf("Basic realm=%q", cmp.Or(p.at.namaMasuk, "Masuk")))
	}
	if x := p.at.galat[t.status]; x != "" && x != "default" {
		t = p.halamanGalat(t.status, x)
	}
	if p.pengguna == "" && p.dulu != "" {
		p.pasangEnv("REDIRECT_REMOTE_USER", p.dulu)
	}
	t.args, t.aturan, t.env, t.kuki, t.jenis, t.pengguna, t.asal = p.args, p.at, p.env, p.kuki, p.jenis, p.pengguna, &p.asal
	t.sendiri = t.skrip == "" && t.berkas == ""
	for _, x := range t.kuki {
		j.kepala.tambah("Set-Cookie", x)
	}
	if len(p.at.minta) > 0 {
		p.r = salinPermintaan(p.r)
		for i := range p.at.minta {
			p.at.minta[i].terapkan(&p.r.kepala, p.env)
		}
	}
	if len(p.at.kepala) > 0 || p.at.umurNyala == ya || t.status != 0 && !t.sendiri {
		j.t = &t
	}
	s.kirim(j, p.r, &t)
}

func salinPermintaan(r *permintaan) *permintaan {
	b := *r
	b.kepala = slices.Clone(r.kepala)
	return &b
}

// halamanGalat menjalankan ErrorDocument. Status galatnya tetap, walaupun halamannya berhasil dibuka.
func (p *putaran) halamanGalat(status int, isi string) tujuan {
	switch {
	case skema(isi) > 0:
		return tujuan{status: 302, alih: p.lokasi(isi)}
	case isi[0] != '/':
		return tujuan{status: status, pesan: isi}
	}
	dari, dariArgs := p.uri, p.args
	p.wariskan(status)
	p.r = salinPermintaan(p.r)
	if p.r.metode != "HEAD" {
		p.r.metode = "GET"
	}
	p.r.panjang = 0
	for _, x := range []string{"Range", "If-Range", "If-Match", "If-None-Match", "If-Modified-Since", "If-Unmodified-Since", "Content-Type", "Content-Length"} {
		p.r.kepala.buang(x)
	}
	uri, args, _ := strings.Cut(isi, "?")
	at, ditolak := p.at, p.jejak
	p.digalatkan, p.mandiri = &ditolak, true // yang tidak ada berkasnya tidak diserahkan ke index.php
	t := p.jalankan(rapikan(uri), args, status)
	if t.skrip == "" && t.berkas == "" { // halaman galatnya sendiri tidak ada atau tidak boleh dibuka
		p.at = at
		return tujuan{status: status}
	}
	if _, ada := p.env["REDIRECT_URL"]; !ada && t.skrip != "" {
		p.pasangEnv("REDIRECT_URL", dari)
		if dariArgs != "" {
			p.pasangEnv("REDIRECT_QUERY_STRING", dariArgs)
		}
	}
	t.status = status
	return t
}
