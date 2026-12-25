package main

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// pembaca menguraikan isi satu .htaccess. Perintah yang tidak dikenal dilewati dan dicatat. Perintah yang dikenal tetapi keliru
// menutup foldernya dengan status 500, sama seperti di Apache, supaya aturan yang melindungi isinya tidak diam-diam hilang.
type pembaca struct {
	catat  func(baris int, pesan string)
	folder string // berakhiran garis miring
	baris  []barisAturan
	i      int
	nomor  int
	akar   *aturan
	a      *aturan // yang sedang diisi: akar, atau isi <Files>
	batas  *batas
	wadah  *syarat       // <RequireAll> dan sejenisnya yang sedang dibuka
	syarat []syaratTulis // RewriteCond yang menunggu RewriteRule-nya
}

type barisAturan struct {
	nomor int
	teks  string
}

func uraiAturan(isi, folder string, catat func(int, string)) *aturan {
	akar := &aturan{}
	p := &pembaca{catat: catat, folder: folder, akar: akar, a: akar}
	nomor, awal, simpan := 0, 0, ""
	for x := range strings.SplitSeq(strings.TrimPrefix(isi, "\ufeff"), "\n") {
		if nomor++; simpan == "" {
			awal = nomor
		}
		x = strings.TrimSuffix(x, "\r")
		if y, lanjut := strings.CutSuffix(x, `\`); lanjut {
			simpan += y
			continue
		}
		x, simpan = strings.TrimSpace(simpan+x), ""
		if x != "" && x[0] != '#' {
			p.baris = append(p.baris, barisAturan{awal, x})
		}
	}
	for p.i < len(p.baris) {
		p.blok("", false)
	}
	return akar
}

func (p *pembaca) gagal(err error) {
	if err != nil {
		p.akar.salah = true
		p.catat(p.nomor, err.Error())
	}
}

// blok membaca sampai penutupnya. lewati: isinya tidak berlaku.
func (p *pembaca) blok(nama string, lewati bool) {
	awal := p.nomor
	for p.i < len(p.baris) {
		b := p.baris[p.i]
		p.i, p.nomor = p.i+1, b.nomor
		switch {
		case strings.HasPrefix(b.teks, "</"):
			if x := strings.Trim(b.teks, "</> \t"); !strings.EqualFold(x, nama) {
				p.gagal(fmt.Errorf("</%s> tidak ada pasangannya", x))
			}
			return
		case b.teks[0] == '<':
			p.gagal(p.buka(b.teks, lewati))
		case !lewati:
			x, sisa := potongKata(b.teks)
			p.gagal(p.perintah(strings.ToLower(x), sisa))
		}
	}
	if nama == "" {
		return
	}
	p.nomor = awal
	err := fmt.Errorf("<%s> belum ditutup", nama)
	if x, ada := strings.CutPrefix(nama, "if"); !lewati && ada && x != "" { // Apache memaafkan <IfModule> yang isinya berlaku
		p.catat(awal, err.Error())
		return
	}
	p.gagal(err)
}

// Modul yang dianggap ada, supaya isi <IfModule> dibaca.
var modulAda = func() map[string]bool {
	m := map[string]bool{}
	for x := range strings.FieldsSeq("rewrite alias dir headers expires setenvif env mime authz_core authz_host authz_user auth_basic authn_core authn_file access_compat version php php8") {
		m["mod_"+x+".c"], m[x+"_module"] = true, true
	}
	return m
}()

func (p *pembaca) buka(teks string, lewati bool) error {
	isi, utuh := strings.CutSuffix(teks[1:], ">")
	nama, sisa := potongKata(isi)
	nama = strings.ToLower(nama)
	switch {
	case lewati:
		p.blok(nama, true)
		return nil
	case !utuh:
		p.blok(nama, true)
		return fmt.Errorf("<%s kurang tanda >", nama)
	}
	l := pecahKata(sisa)
	satu := ""
	if len(l) > 0 {
		satu = l[0]
	}
	switch nama {
	case "ifmodule":
		x, bukan := strings.CutPrefix(strings.ToLower(satu), "!")
		p.blok(nama, modulAda[strings.TrimSpace(x)] == bukan)
	case "ifdefine":
		p.blok(nama, !strings.HasPrefix(satu, "!"))
	case "ifversion":
		p.blok(nama, !versiCocok(l))
	case "iffile":
		x, bukan := strings.CutPrefix(satu, "!")
		_, err := os.Stat(x)
		p.blok(nama, (err == nil) == bukan)
	case "limit", "limitexcept":
		simpan := p.batas
		p.batas = &batas{kecuali: nama == "limitexcept"}
		for _, x := range l {
			if x = strings.ToUpper(x); x == "HEAD" { // di Apache sama dengan GET
				x = "GET"
			}
			p.batas.metode = append(p.batas.metode, x)
		}
		p.blok(nama, false)
		p.batas = simpan
	case "requireall", "requireany", "requirenone":
		x := &syarat{semua: nama == "requireall", bukan: nama == "requirenone", batas: p.batas}
		err := p.tambahSyarat(x)
		simpan := p.wadah
		p.wadah = x
		p.blok(nama, false)
		p.wadah = simpan
		return err
	case "files", "filesmatch":
		kena, err := namaCocok(l, nama == "filesmatch")
		if err == nil && p.a != p.akar {
			err = fmt.Errorf("<%s> tidak bisa di dalam <Files>", nama)
		}
		b := bagian{kena: kena}
		p.a = &b.aturan
		p.blok(nama, false)
		p.a = p.akar
		p.akar.bagian = append(p.akar.bagian, b)
		return err
	case "if", "elseif", "else":
		p.catat(p.nomor, fmt.Sprintf("<%s> belum didukung, isinya dilewati", nama))
		a, x := p.a, &aturan{}
		p.a = x
		p.blok(nama, false)
		if p.a = a; x.syarat != nil || x.lama != nil || x.https || x.ditutup {
			p.tutup("hak akses di dalam <If> belum didukung, jadi foldernya ditutup")
		}
	default:
		p.blok(nama, true)
		return fmt.Errorf("<%s> tidak bisa dipakai di .htaccess", nama)
	}
	return nil
}

// tutup dipakai untuk aturan akses yang tidak bisa diperiksa: lebih baik tertutup daripada terbuka tanpa sengaja.
func (p *pembaca) tutup(pesan string) {
	p.catat(p.nomor, pesan)
	p.a.ditutup = true
}

func versiCocok(l []string) bool {
	if len(l) == 1 {
		l = []string{"=", l[0]}
	}
	if len(l) < 2 {
		return false
	}
	cara, bukan := strings.CutPrefix(l[0], "!")
	ini, n := []int{2, 4, 62}, 0
	for i, x := range strings.SplitN(l[1], ".", 3) {
		if n = ini[i] - angkaDepan(x); n != 0 {
			break
		}
	}
	if n == 0 && strings.Count(l[1], ".") < 2 {
		n = 62 // 2.4 dibaca 2.4.0
	}
	benar := map[string]bool{"=": n == 0, "==": n == 0, ">": n > 0, ">=": n >= 0, "<": n < 0, "<=": n <= 0}[cara]
	return benar != bukan
}

func namaCocok(l []string, regex bool) (func(string) bool, error) {
	if len(l) == 2 && l[0] == "~" {
		l, regex = l[1:], true
	}
	if len(l) != 1 {
		return func(string) bool { return true }, errors.New("isi <Files> harus satu nama")
	}
	if regex {
		x, err := buatPola(l[0], false)
		return func(n string) bool { return err == nil && x.cari(n) != nil }, err
	}
	pola := strings.ReplaceAll(l[0], "[!", "[^")
	_, err := path.Match(pola, "")
	return func(n string) bool { cocok, _ := path.Match(pola, n); return cocok }, err
}

func potongKata(s string) (kata, sisa string) {
	i := strings.IndexAny(s, " \t")
	if i < 0 {
		return s, ""
	}
	return s[:i], strings.TrimSpace(s[i:])
}

// pecahKata membagi isi perintah seperti Apache: tanda kutip menyatukan, dan \ di depan kutip atau \ dibuang.
func pecahKata(s string) (l []string) {
	for s = strings.TrimLeft(s, " \t"); s != ""; s = strings.TrimLeft(s, " \t") {
		kutip := byte(0)
		if s[0] == '"' || s[0] == '\'' {
			kutip, s = s[0], s[1:]
		}
		var b strings.Builder
		i := 0
		for ; i < len(s); i++ {
			if kutip == 0 && (s[i] == ' ' || s[i] == '\t') || kutip != 0 && s[i] == kutip {
				break
			}
			if s[i] == '\\' && i+1 < len(s) && (s[i+1] == '\\' || kutip != 0 && s[i+1] == kutip) {
				i++
			}
			b.WriteByte(s[i])
		}
		if s = s[i:]; kutip != 0 && s != "" {
			s = s[1:]
		}
		l = append(l, b.String())
	}
	return l
}

// isiMinimal adalah perintah yang dikenal dan banyaknya isi yang wajib ada.
var isiMinimal = map[string]int{"rewriteengine": 1, "rewritebase": 1, "rewriteoptions": 1, "rewritecond": 2, "rewriterule": 2,
	"redirect": 1, "redirectmatch": 2, "redirectpermanent": 2, "redirecttemp": 2,
	"order": 1, "allow": 2, "deny": 2, "satisfy": 1, "require": 1, "sslrequiressl": 0, "sslrequire": 0,
	"authtype": 1, "authname": 1, "authuserfile": 1, "authbasicprovider": 1, "authmerging": 1,
	"errordocument": 2, "directoryindex": 1, "fallbackresource": 1, "directoryslash": 1,
	"header": 2, "requestheader": 2, "expiresactive": 1, "expiresdefault": 1, "expiresbytype": 2,
	"addtype": 2, "forcetype": 1, "addcharset": 2, "adddefaultcharset": 1, "addencoding": 2, "removetype": 1, "removeencoding": 1, "removecharset": 1,
	"addhandler": 2, "sethandler": 1, "removehandler": 1,
	"setenv": 1, "unsetenv": 1, "passenv": 1, "setenvif": 3, "setenvifnocase": 3, "browsermatch": 2, "browsermatchnocase": 2,
	"php_value": 2, "php_flag": 2, "options": 0}

// diamkan adalah perintah yang tidak berpengaruh di sini, jadi tidak perlu dicatat.
var diamkan = func() map[string]bool {
	m := map[string]bool{}
	for x := range strings.FieldsSeq(`fileetag serversignature contentdigest enablesendfile enablemmap addlanguage defaultlanguage languagepriority
		forcelanguagepriority addoutputfilter addoutputfilterbytype setoutputfilter addinputfilter setinputfilter indexoptions indexignore indexorderdefault
		addicon addiconbytype addiconbyencoding defaulticon adddescription headername readmename cgipassauth acceptpathinfo xbithack
		authgroupfile authbasicauthoritative limitrequestbody modpagespeed`) {
		m[x] = true
	}
	return m
}()

var statusAlih = map[string]int{"permanent": 301, "temp": 302, "seeother": 303, "gone": 410}

var polaIni = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

func (p *pembaca) perintah(nama, sisa string) error {
	paling, kenal := isiMinimal[nama]
	if !kenal {
		if !diamkan[nama] {
			p.catat(p.nomor, "perintah "+nama+" belum didukung, jadi dilewati")
		}
		return nil
	}
	l, a := pecahKata(sisa), p.a
	if len(l) < paling {
		return fmt.Errorf("isi %s kurang", nama)
	}
	nyala := func(x string) (pilih, error) {
		switch strings.ToLower(x) {
		case "on":
			return ya, nil
		case "off":
			return tidak, nil
		}
		return 0, fmt.Errorf("isi %s harus On atau Off", nama)
	}
	var err error
	switch nama {
	case "rewriteengine", "rewritebase", "rewriteoptions", "rewritecond", "rewriterule":
		if a.tulis == nil {
			a.tulis = &tulisUlang{folder: p.folder}
		}
		if nama == "rewriteengine" {
			a.tulis.nyala, err = nyala(l[0])
			return err
		}
		return p.tulisUlang(nama, sisa, l, a.tulis)
	case "redirect", "redirectmatch", "redirectpermanent", "redirecttemp":
		return p.alihkan(nama, l)

	case "order", "allow", "deny", "satisfy":
		if a.lama == nil {
			a.lama = &aksesLama{}
		}
		return p.aksesLama(nama, l, a.lama)
	case "require":
		x, err := p.require(l)
		if err != nil {
			return err
		}
		return p.tambahSyarat(x)
	case "sslrequiressl":
		a.https = true
	case "sslrequire":
		p.tutup("SSLRequire belum didukung, jadi foldernya ditutup")
	case "authtype":
		a.caraMasuk = l[0]
	case "authname":
		a.namaMasuk = l[0]
	case "authuserfile":
		if a.berkasMasuk = l[0]; !filepath.IsAbs(l[0]) {
			a.berkasMasuk = p.folder + l[0]
		}
	case "authbasicprovider":
		if !strings.EqualFold(l[0], "file") {
			a.caraMasuk = l[0]
		}
	case "authmerging":
		if !strings.EqualFold(l[0], "off") { // syarat folder induknya seharusnya tetap berlaku
			p.tutup("AuthMerging belum didukung, jadi foldernya ditutup")
		}

	case "errordocument":
		n, err := strconv.Atoi(l[0])
		if err != nil {
			return fmt.Errorf("ErrorDocument %s bukan angka", l[0])
		}
		if n < 400 || n > 599 {
			p.catat(p.nomor, "ErrorDocument hanya untuk status 400 sampai 599, jadi dilewati")
			break
		}
		if n == 401 && skema(l[1]) > 0 { // pengunjung dialihkan sebelum sempat mengisi sandinya
			p.catat(p.nomor, "ErrorDocument 401 tidak boleh ke situs lain, jadi dilewati")
			break
		}
		if a.galat == nil {
			a.galat = map[int]string{}
		}
		a.galat[n] = strings.Join(l[1:], " ")
	case "directoryindex":
		a.indeks = append(a.indeks, l...)
	case "fallbackresource":
		if a.cadangan = l[0]; a.cadangan != "disabled" && a.cadangan[0] != '/' {
			a.cadangan = "/" + a.cadangan
		}
	case "directoryslash":
		a.garis, err = nyala(l[0])

	case "header", "requestheader":
		x, err := bacaKepala(l)
		if err != nil {
			return err
		}
		if x.cara == "" {
			p.catat(p.nomor, nama+" "+sisa+" belum didukung, jadi dilewati")
		} else if nama == "header" {
			a.kepala = append(a.kepala, x)
		} else {
			a.minta = append(a.minta, x)
		}
	case "expiresactive":
		a.umurNyala, err = nyala(l[0])
	case "expiresdefault", "expiresbytype":
		jenis := ""
		if nama == "expiresbytype" {
			jenis, l = strings.ToLower(l[0]), l[1:]
		}
		x, err := bacaUmur(strings.Join(l, " "))
		if err != nil {
			return err
		}
		if a.umur == nil {
			a.umur = map[string]umur{}
		}
		a.umur[jenis] = x

	case "forcetype":
		if a.paksa = l[0]; adaPHP(l[0]) {
			a.tertutup = tambahAkhiran(a.tertutup, true, semuaAkhiran)
		}
	case "addtype":
		if adaPHP(l[0]) {
			p.kodePHP(l[0], l[1:])
			break
		}
		a.jenis = tambahAkhiran(a.jenis, l[0], l[1:]...)
	case "removetype", "removehandler":
		for _, x := range l {
			if x = akhiran(x); x == ".php" { // tanpa penanganannya, Apache mengirim kodenya mentah
				a.tertutup = tambahAkhiran(a.tertutup, true, x)
			} else if nama == "removetype" {
				a.jenis = tambahAkhiran(a.jenis, "", x)
			}
		}
	case "addcharset":
		a.huruf = tambahAkhiran(a.huruf, strings.ToLower(l[0]), l[1:]...)
	case "removecharset":
		a.huruf = tambahAkhiran(a.huruf, "", l...)
	case "addencoding":
		a.bungkus = tambahAkhiran(a.bungkus, strings.ToLower(l[0]), l[1:]...)
	case "removeencoding":
		a.bungkus = tambahAkhiran(a.bungkus, "", l...)
	case "adddefaultcharset":
		a.hurufBawaan = l[0]
	case "addhandler":
		p.kodePHP(l[0], l[1:])
	case "sethandler":
		switch x := strings.ToLower(l[0]); {
		case adaPHP(x):
			a.mesinPHP, a.tertutup = ya, tambahAkhiran(a.tertutup, true, semuaAkhiran)
		case x == "none" || x == "default-handler" || strings.Contains(x, "/"):
			a.mesinPHP, a.tertutup = tidak, tambahAkhiran(a.tertutup, false, semuaAkhiran)
		default:
			p.tutup("SetHandler " + x + " belum didukung, jadi foldernya ditutup")
		}

	case "setenv":
		p.env(l[0], append(l, "")[1], true)
	case "unsetenv":
		for _, x := range l {
			p.env(x, "", false)
		}
	case "passenv":
		for _, x := range l {
			if nilai, ada := os.LookupEnv(x); ada {
				p.env(x, nilai, true)
			}
		}
	case "browsermatch", "browsermatchnocase":
		return p.tandai("User-Agent", l[0], strings.HasSuffix(nama, "nocase"), l[1:])
	case "setenvif", "setenvifnocase":
		return p.tandai(l[0], l[1], strings.HasSuffix(nama, "nocase"), l[2:])

	case "php_value", "php_flag":
		if !polaIni.MatchString(l[0]) {
			return fmt.Errorf("nama setelan PHP %q salah", l[0])
		}
		nilai := strings.Join(l[1:], " ")
		if nama == "php_flag" {
			x, err := nyala(cmp.Or(map[string]string{"1": "on", "0": "off", "true": "on", "false": "off"}[strings.ToLower(nilai)], nilai))
			if err != nil {
				return err
			}
			if strings.EqualFold(l[0], "engine") {
				a.mesinPHP = x
				break
			}
			nilai = strconv.Itoa(int(max(x, 0)))
		} else if strings.EqualFold(nilai, "none") {
			nilai = ""
		}
		if a.php == nil {
			a.php = map[string]string{}
		}
		a.php[l[0]] = nilai
	case "options":
		for _, x := range l {
			if x = strings.ToLower(x); x == "multiviews" || x == "+multiviews" {
				p.catat(p.nomor, "Options MultiViews belum didukung, jadi dilewati")
			}
		}
	}
	return err
}

func (p *pembaca) tulisUlang(nama, sisa string, l []string, t *tulisUlang) error {
	switch nama {
	case "rewritebase":
		if l[0] == "" || l[0][0] != '/' {
			return errors.New("RewriteBase harus diawali garis miring")
		}
		t.dasar = strings.TrimRight(l[0], "/") + "/"
	case "rewriteoptions":
		for _, x := range l {
			switch x = strings.ToLower(x); x {
			case "inherit", "inheritbefore":
				t.warisi = x
			case "allownoslash":
				t.tanpaGaris = true
			}
		}
	case "rewritecond":
		c, err := buatSyarat(sisa)
		if err != nil {
			return err
		}
		p.syarat = append(p.syarat, c)
	case "rewriterule":
		a, err := buatAturanTulis(sisa, p.syarat)
		p.syarat = nil
		if err != nil {
			return err
		}
		t.aturan = append(t.aturan, a)
	}
	return nil
}

func (p *pembaca) alihkan(nama string, l []string) error {
	x := pengalihan{status: 302}
	switch nama {
	case "redirectpermanent":
		x.status = 301
	case "redirect", "redirectmatch":
		n, ada := statusAlih[strings.ToLower(l[0])]
		if !ada && l[0] != "" && l[0][0] >= '0' && l[0][0] <= '9' {
			n, _ = strconv.Atoi(l[0])
			if ada = n >= 300 && n <= 599; !ada {
				return fmt.Errorf("status %s salah", l[0])
			}
		}
		if ada {
			x.status, l = n, l[1:]
		}
	}
	dialihkan := x.status < 400
	if nama == "redirect" && (dialihkan && len(l) == 1 || !dialihkan && len(l) == 0) {
		l = append([]string{""}, l...)
	}
	switch {
	case dialihkan && len(l) < 2:
		return errors.New("alamat tujuannya belum disebut")
	case !dialihkan && len(l) > 1:
		return fmt.Errorf("status %d tidak punya alamat tujuan", x.status)
	case dialihkan:
		if x.ke = l[1]; nama != "redirectmatch" && x.ke != "" && x.ke[0] != '/' && skema(x.ke) == 0 {
			return fmt.Errorf("alamat tujuan %s harus lengkap atau diawali garis miring", x.ke)
		}
	}
	if x.dari = l[0]; nama == "redirectmatch" {
		pola, err := buatPola(x.dari, false)
		if err != nil {
			return err
		}
		x.pola = pola
	}
	p.a.alih = append(p.a.alih, x)
	return nil
}

func (p *pembaca) aksesLama(nama string, l []string, a *aksesLama) error {
	switch nama {
	case "order":
		switch strings.ToLower(strings.Join(l, " ")) {
		case "deny,allow":
			a.urut = append(a.urut, perMetode{p.batas, false})
		case "allow,deny", "mutual-failure":
			a.urut = append(a.urut, perMetode{p.batas, true})
		default:
			return fmt.Errorf("Order %s tidak dikenal", strings.Join(l, " "))
		}
		return nil
	case "satisfy":
		satu := strings.EqualFold(l[0], "any")
		if !satu && !strings.EqualFold(l[0], "all") {
			return errors.New("isi Satisfy harus All atau Any")
		}
		a.salahSatu = append(a.salahSatu, perMetode{p.batas, satu})
		return nil
	}
	if !strings.EqualFold(l[0], "from") {
		return errors.New("harus diikuti kata from")
	}
	for _, x := range l[1:] {
		s := sumber{batas: p.batas}
		if env, ada := strings.CutPrefix(strings.ToLower(x), "env="); strings.EqualFold(x, "all") {
			s.cocok = func(*putaran) bool { return true }
		} else if ada {
			env, bukan := strings.CutPrefix(x[len(x)-len(env):], "!")
			s.cocok = func(p *putaran) bool { _, ada := p.env[env]; return ada != bukan }
		} else if ip, err := alamatIP(x); err == nil {
			s.cocok = func(p *putaran) bool { return p.dariIP(ip) }
		} else {
			p.catat(p.nomor, "hak akses menurut nama "+x+" belum didukung, jadi dilewati")
			continue
		}
		if nama == "allow" {
			a.boleh = append(a.boleh, s)
		} else {
			a.tolak = append(a.tolak, s)
		}
	}
	return nil
}

func (p *pembaca) tambahSyarat(x *syarat) error {
	induk := p.wadah
	if induk == nil {
		if p.a.syarat == nil {
			p.a.syarat = &syarat{akar: true}
		}
		induk = p.a.syarat
	}
	induk.isi = append(induk.isi, x)
	if x.bukan && !induk.semua {
		return errors.New("Require not dan <RequireNone> harus di dalam <RequireAll>")
	}
	return nil
}

func (p *pembaca) require(l []string) (*syarat, error) {
	x := &syarat{batas: p.batas}
	if strings.EqualFold(l[0], "not") {
		x.bukan, l = true, l[1:]
	}
	if len(l) == 0 {
		return nil, errors.New("isi Require kurang")
	}
	kalau := func(f func(p *putaran) bool) {
		x.cek = func(p *putaran) hasil {
			if f(p) {
				return boleh
			}
			return tolak
		}
	}
	pengguna := func(f func(nama string) bool) {
		x.cek = func(p *putaran) hasil {
			switch {
			case p.pengguna == "":
				return perluMasuk
			case f(p.pengguna):
				return boleh
			}
			return tolak
		}
	}
	jenis, isi := strings.ToLower(l[0]), l[1:]
	switch jenis {
	case "all":
		if len(isi) != 1 || !strings.EqualFold(isi[0], "granted") && !strings.EqualFold(isi[0], "denied") {
			return nil, errors.New("Require all harus diikuti granted atau denied")
		}
		kalau(func(*putaran) bool { return strings.EqualFold(isi[0], "granted") })
	case "ip":
		var ip []func(*putaran) bool
		for _, s := range isi {
			n, err := alamatIP(s)
			if err != nil {
				return nil, fmt.Errorf("alamat IP %s salah", s)
			}
			ip = append(ip, func(p *putaran) bool { return p.dariIP(n) })
		}
		kalau(func(p *putaran) bool {
			return slices.ContainsFunc(ip, func(f func(*putaran) bool) bool { return f(p) })
		})
	case "local":
		kalau((*putaran).lokal)
	case "ssl":
		kalau(func(p *putaran) bool { return p.asal.skema == "https" })
	case "env":
		kalau(func(p *putaran) bool {
			return slices.ContainsFunc(isi, func(s string) bool { _, ada := p.env[s]; return ada })
		})
	case "method":
		b := &batas{}
		for _, s := range isi {
			b.metode = append(b.metode, strings.ToUpper(s))
		}
		kalau(func(p *putaran) bool { return b.kena(p.r.metode) })
	case "valid-user":
		pengguna(func(string) bool { return true })
	case "user":
		pengguna(func(n string) bool { return slices.Contains(isi, n) })
	case "host", "forward-dns":
		p.catat(p.nomor, "Require "+jenis+" belum didukung, jadi dianggap tidak cocok")
		kalau(func(*putaran) bool { return false })
	default:
		p.catat(p.nomor, "Require "+jenis+" belum didukung, jadi dianggap menolak")
		kalau(func(*putaran) bool { return x.bukan })
	}
	return x, nil
}

func (p *pembaca) env(nama, nilai string, ada bool) {
	if p.a.env == nil {
		p.a.env = map[string]*string{}
	}
	p.a.env[nama] = nil
	if ada {
		p.a.env[nama] = &nilai
	}
}

func (p *pembaca) tandai(asal, pola string, samaBesar bool, l []string) error {
	x := tandaEnv{asal: asal}
	var err error
	if x.pola, err = buatPola(pola, samaBesar); err != nil {
		return err
	}
	if !polaIni.MatchString(asal) {
		if x.nama, err = buatPola(asal, true); err != nil {
			return err
		}
	}
	for _, s := range l {
		nama, nilai, ada := strings.Cut(s, "=")
		if !ada {
			nilai = "1"
		}
		x.isi = append(x.isi, [2]string{nama, nilai})
	}
	p.a.tandai = append(p.a.tandai, x)
	return nil
}

// ---- jenis berkas ----

const semuaAkhiran = "*"

func akhiran(s string) string {
	return "." + strings.ToLower(strings.TrimLeft(s, "."))
}

func tambahAkhiran[N any](m map[string]N, nilai N, l ...string) map[string]N {
	if m = maps.Clone(m); m == nil {
		m = map[string]N{}
	}
	for _, x := range l {
		if x != semuaAkhiran {
			x = akhiran(x)
		}
		m[x] = nilai
	}
	return m
}

func adaPHP(s string) bool {
	s = strings.ToLower(s)
	return strings.Contains(s, "php") || strings.Contains(s, "fcgi") || strings.Contains(s, "lsapi")
}

// kodePHP: hanya berkas .php yang dijalankan. Akhiran lain yang diminta dijalankan ditutup, supaya kodenya tidak terkirim mentah.
func (p *pembaca) kodePHP(cara string, l []string) {
	cara = strings.ToLower(cara)
	php := adaPHP(cara) && !strings.Contains(cara, "source")
	if !php && cara != "cgi-script" && cara != "default-handler" && cara != "none" {
		return
	}
	for _, x := range l {
		x = akhiran(x)
		if !php && cara != "cgi-script" && x != ".php" {
			continue
		}
		p.a.tertutup = tambahAkhiran(p.a.tertutup, !php || x != ".php", x)
		if php && !kodePHP("x"+x) {
			p.catat(p.nomor, "berkas "+x+" sebagai PHP belum didukung, jadi ditutup")
		}
	}
}
