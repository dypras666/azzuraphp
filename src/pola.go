package main

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// pola adalah satu regex di .htaccess. Apache memakai regex ala Perl. Hampir semuanya dikerjakan pustaka Go, yang waktunya
// terjamin. Yang memakai fitur di luar itu, misalnya (?!...) dan \1, dikerjakan pencocok di berkas ini.
type pola struct {
	re        *regexp.Regexp
	inti      simpul
	bertumpuk bool // ada kelompok yang diulang, jadi pencariannya memakan tumpukan sepanjang teksnya
	grup      int  // banyaknya kelompok
	mudah     int8
	persis    string
}

// Pola yang paling sering dipakai tidak perlu mesin regex.
const (
	polaAwal   int8 = iota + 1 // ^, cocok dengan apa saja
	polaIsi                    // titik, cocok dengan yang tidak kosong
	polaSemua                  // .*
	polaSalin                  // ^(.*)$
	polaPersis                 // ^index\.php$
)

var polaMudah = map[string]int8{"": polaAwal, "^": polaAwal, ".": polaIsi, ".*": polaSemua, "^.*$": polaSemua, "^.*": polaSemua, "(.*)": polaSalin, "^(.*)$": polaSalin, "^(.*)": polaSalin, "(.*)$": polaSalin}

var polaTetap = regexp.MustCompile(`^\^((?:[\w/ -]|\\[./_-])+)\$$`)

const (
	maksLangkah = 1_000_000 // satu pencarian, supaya alamat yang sengaja dibuat rumit tidak menghabiskan CPU
	maksDalam   = 10_000    // perulangan yang bertumpuk, kira-kira 1 KB tiap putaran. Di Apache, satu baris paling panjang 8.190 huruf
	tanpaBatas  = 1 << 30
)

// errRumit dilempar cari dan ditangkap ikutiAturan. Tidak diketahui apakah polanya cocok, jadi permintaannya ditolak. Kalau dianggap
// tidak cocok, aturan yang melarang sesuatu bisa dilewati dengan alamat yang sengaja dipanjangkan.
var errRumit = errors.New("polanya terlalu rumit untuk teks sepanjang ini")

// hurufLuar adalah letak byte di atas 0x7f di pustaka Go. U+E080 sampai U+E0FF tidak punya huruf besar dan kecil, jadi [NC] hanya
// menyamakan A sampai Z, sama seperti di Apache.
const hurufLuar = 0xe000

// perByte menjadikan tiap byte satu huruf. Apache mencocokkan per byte, sedangkan pustaka Go per huruf UTF-8.
func perByte(s string) string {
	i := 0
	for i < len(s) && s[i] < utf8.RuneSelf {
		i++
	}
	if i == len(s) {
		return s
	}
	b := append(make([]byte, 0, 3*len(s)), s[:i]...)
	for ; i < len(s); i++ {
		b = utf8.AppendRune(b, hurufGo(int(s[i])))
	}
	return string(b)
}

func hurufGo(b int) rune {
	if b < utf8.RuneSelf {
		return rune(b)
	}
	return hurufLuar + rune(b)
}

var (
	polaRujuk = regexp.MustCompile(`\\[1-9][0-9]`)
	polaBeda  = regexp.MustCompile(`^\\(?:[sSvVhHNpPx]|[23][0-7][0-7])`) // artinya lain di pustaka Go
)

// untukGo menulis ulang pola ala Perl supaya artinya sama di pustaka Go. Di sana misalnya tab tegak bukan spasi, dan [\x7f-\xff]
// dengan [NC] ikut mencakup k dan s.
func untukGo(s string) (string, error) {
	var b strings.Builder
	for p := (&penguraiPola{s: s}); p.i < len(s); {
		var h *himpunan
		var err error
		awal, satu, bukan := p.i, -1, false
		switch {
		case p.makan("["):
			h, bukan, err = p.isiKelas()
		case polaBeda.MatchString(s[p.i:]):
			p.i++
			h, satu, err = p.lolos()
		case p.makan(`\Q`): // sampai \E semuanya huruf biasa
			if _, err := p.sampai(`\E`); err != nil {
				p.i = len(s)
			}
		case s[p.i] == '\\':
			p.i = min(p.i+2, len(s))
		default:
			p.i++
		}
		switch {
		case err != nil:
			return "", err
		case satu >= 0:
			fmt.Fprintf(&b, `\x{%x}`, hurufGo(satu))
		case h != nil:
			h.tulis(&b, bukan)
		default:
			b.WriteString(perByte(s[awal:p.i]))
		}
	}
	return b.String(), nil
}

// buatPola menyiapkan satu regex. samaBesar: huruf besar dan kecil dianggap sama.
func buatPola(s string, samaBesar bool) (*pola, error) {
	if strings.Count(s, "(") > 9 && polaRujuk.MatchString(s) { // \10 di pustaka Go selalu angka oktal
		if p, err := uraiPola(s, samaBesar); err == nil {
			return p, nil
		}
	}
	awal := "(?s)"
	if samaBesar {
		awal = "(?is)"
	}
	x, err := untukGo(s)
	if err != nil {
		return uraiPola(s, samaBesar)
	}
	re, err := regexp.Compile(awal + x)
	if err != nil {
		return uraiPola(s, samaBesar)
	}
	p := &pola{re: re, mudah: polaMudah[s]}
	if m := polaTetap.FindStringSubmatch(s); m != nil && !samaBesar {
		p.mudah, p.persis = polaPersis, strings.ReplaceAll(m[1], `\`, "")
	}
	return p, nil
}

func uraiPola(s string, samaBesar bool) (*pola, error) {
	p := &penguraiPola{s: s, nama: map[string]int{}, bendera: bendera{kecil: samaBesar, titik: true}}
	x, err := p.pilihan()
	switch {
	case err == nil && p.i < len(s):
		err = errors.New("kurung tutupnya kelebihan")
	case err == nil && p.rujukan > p.grup:
		err = fmt.Errorf("kelompok %d tidak ada", p.rujukan)
	}
	if err != nil {
		return nil, fmt.Errorf("pola %s salah: %w", s, err)
	}
	return &pola{inti: x, grup: p.grup, bertumpuk: p.bertumpuk}, nil
}

// cari memberi letak kecocokan pertama beserta kelompoknya, dengan susunan yang sama dengan regexp. nil: tidak cocok.
func (p *pola) cari(s string) []int {
	t, jatah := "", maksLangkah
	if p.re != nil && p.mudah == 0 {
		t = perByte(s)
	}
	return p.cariDi(s, t, &jatah)
}

// ganti mengerjakan Header edit. Sama seperti di Apache, sisa teks sesudah satu penggantian dianggap teks baru.
func (p *pola) ganti(s, nilai string, semua bool) string {
	var b strings.Builder
	t, jatah := perByte(s), maksLangkah
	for {
		m := p.cariDi(s, t, &jatah)
		if m == nil {
			break
		}
		b.WriteString(s[:m[0]])
		b.WriteString(isiRujukan(nilai, tangkapan{s, m}))
		for range m[1] {
			_, n := utf8.DecodeRuneInString(t)
			t = t[n:]
		}
		if s = s[m[1]:]; !semua || s == "" || m[0] == m[1] {
			break
		}
	}
	b.WriteString(s)
	return b.String()
}

// cariDi: t adalah hasil perByte, dan jatah adalah sisa langkah pencocok sendiri.
func (p *pola) cariDi(s, t string, jatah *int) []int {
	switch p.mudah {
	case polaAwal:
		return []int{0, 0}
	case polaIsi:
		if s == "" {
			return nil
		}
		return []int{0, 1}
	case polaSemua:
		return []int{0, len(s)}
	case polaSalin:
		return []int{0, len(s), 0, len(s)}
	case polaPersis:
		if s != p.persis {
			return nil
		}
		return []int{0, len(s)}
	}
	if p.re != nil {
		m := p.re.FindStringSubmatchIndex(t)
		for i, x := range m {
			if x > 0 && len(t) > len(s) {
				m[i] = utf8.RuneCountInString(t[:x])
			}
		}
		return m
	}
	m := p.cariSendiri(s, jatah)
	if *jatah <= 0 {
		panic(errRumit)
	}
	return m
}

var kunciPola sync.Mutex

// cariSendiri menghentikan pencariannya kalau jatahnya habis.
func (p *pola) cariSendiri(s string, jatah *int) (m []int) {
	if !p.bertumpuk || len(s) < 500 {
		return p.telusuri(s, jatah)
	}
	// Tumpukannya bisa sampai belasan MB, jadi dikerjakan bergantian di goroutine yang langsung selesai, supaya RAM-nya segera kembali.
	kunciPola.Lock()
	defer kunciPola.Unlock()
	galat := make(chan any)
	go func() {
		defer func() { galat <- recover() }()
		m = p.telusuri(s, jatah)
	}()
	if x := <-galat; x != nil {
		panic(x)
	}
	return m
}

func (p *pola) telusuri(s string, jatah *int) []int {
	c := &pencocok{s: s, grup: make([]int, 2*(p.grup+1)), langkah: *jatah}
	defer func() { *jatah = c.langkah }()
	for i := 0; i <= len(s) && c.langkah > 0; i++ {
		for j := range c.grup {
			c.grup[j] = -1
		}
		if p.inti(c, i, func(j int) bool { c.grup[0], c.grup[1] = i, j; return true }) && c.langkah > 0 {
			return c.grup
		}
	}
	return nil
}

// ---- pencocok ----

type pencocok struct {
	s              string
	grup           []int
	langkah, dalam int
}

func (c *pencocok) boleh() bool { c.langkah--; return c.langkah > 0 }

// simpul mencocokkan satu bagian pola mulai dari huruf ke-i, lalu memanggil lanjut dengan tempat berhentinya. Kalau lanjut
// menjawab false, dicoba kemungkinan berikutnya.
type simpul func(c *pencocok, i int, lanjut func(int) bool) bool

type himpunan [256]bool

func satuHuruf(h *himpunan) simpul {
	return func(c *pencocok, i int, lanjut func(int) bool) bool {
		return i < len(c.s) && h[c.s[i]] && lanjut(i+1)
	}
}

func rangkai(l []simpul) simpul {
	switch len(l) {
	case 0:
		return func(_ *pencocok, i int, lanjut func(int) bool) bool { return lanjut(i) }
	case 1:
		return l[0]
	}
	a, b := l[0], rangkai(l[1:])
	return func(c *pencocok, i int, lanjut func(int) bool) bool {
		return a(c, i, func(j int) bool { return b(c, j, lanjut) })
	}
}

// ulangHuruf mengulang bagian yang panjangnya selalu satu huruf. cara: 0 serakah, '?' sesedikit mungkin, '+' tanpa mundur.
func ulangHuruf(h *himpunan, min, maks int, cara byte) simpul {
	semua := !slices.Contains(h[:], false)
	return func(c *pencocok, i int, lanjut func(int) bool) bool {
		cocok := func(n int) bool { return i+n < len(c.s) && h[c.s[i+n]] }
		n, batas := 0, maks
		if cara == '?' {
			batas = min
		}
		if semua {
			if n = len(c.s) - i; n > batas {
				n = batas
			}
		}
		for n < batas && cocok(n) {
			n++
		}
		if !semua {
			c.langkah -= n / 16 // memeriksa satu huruf jauh lebih murah daripada satu langkah, tetapi tidak gratis
		}
		if n < min {
			return false
		}
		if cara == '+' {
			return lanjut(i + n)
		}
		for c.boleh() {
			if lanjut(i + n) {
				return true
			}
			if cara == '?' {
				if n >= maks || !cocok(n) {
					return false
				}
				n++
			} else if n--; n < min {
				return false
			}
		}
		return false
	}
}

func ulang(x simpul, min, maks int, cara byte) simpul {
	inti := func(c *pencocok, i int, lanjut func(int) bool) bool {
		var coba func(n, i int) bool
		coba = func(n, i int) bool {
			c.dalam++
			defer func() { c.dalam-- }()
			if !c.boleh() || c.dalam > maksDalam {
				c.langkah = 0
				return false
			}
			if n >= min && cara == '?' && lanjut(i) {
				return true
			}
			if n < maks && x(c, i, func(j int) bool {
				if j == i && n >= min { // putaran kosong tidak perlu diulang
					return lanjut(j)
				}
				return coba(n+1, j)
			}) {
				return true
			}
			return n >= min && cara != '?' && lanjut(i)
		}
		return coba(0, i)
	}
	if cara == '+' {
		return sekali(inti)
	}
	return inti
}

// sekali tidak mencoba kemungkinan lain setelah bagiannya cocok: (?>...) dan perulangan seperti a++.
func sekali(x simpul) simpul {
	return func(c *pencocok, i int, lanjut func(int) bool) bool {
		lama, ujung := slices.Clone(c.grup), 0
		if x(c, i, func(j int) bool { ujung = j; return true }) && lanjut(ujung) {
			return true
		}
		copy(c.grup, lama)
		return false
	}
}

func tangkap(n int, x simpul) simpul {
	return func(c *pencocok, i int, lanjut func(int) bool) bool {
		return x(c, i, func(j int) bool {
			a, b := c.grup[2*n], c.grup[2*n+1]
			c.grup[2*n], c.grup[2*n+1] = i, j
			if lanjut(j) {
				return true
			}
			c.grup[2*n], c.grup[2*n+1] = a, b
			return false
		})
	}
}

// intip memeriksa teks di depan atau di belakang tanpa memakainya: (?=...), (?!...), (?<=...), dan (?<!...). lebar adalah panjang isinya,
// supaya yang di belakang tidak dicari sampai ke awal teks.
func intip(x simpul, belakang, bukan bool, lebar rentang) simpul {
	return func(c *pencocok, i int, lanjut func(int) bool) bool {
		lama, ada := slices.Clone(c.grup), false
		if belakang {
			for j := i - lebar.dekat; j >= 0 && j >= i-lebar.jauh && !ada && c.boleh(); j-- {
				ada = x(c, j, func(k int) bool { return k == i })
			}
		} else {
			ada = x(c, i, func(int) bool { return true })
		}
		if ada != bukan && lanjut(i) {
			return true
		}
		copy(c.grup, lama)
		return false
	}
}

func rujuk(n int, kecil bool) simpul {
	return func(c *pencocok, i int, lanjut func(int) bool) bool {
		a, b := c.grup[2*n], c.grup[2*n+1]
		if a < 0 || i+b-a > len(c.s) {
			return false
		}
		sama := samaDepan(c.s[a:b], c.s[i:], kecil)
		c.langkah -= sama / 16
		return sama == b-a && lanjut(i+sama)
	}
}

// samaDepan memberi banyaknya huruf depan yang sama. kecil: huruf besar dan kecil dianggap sama, hanya untuk A sampai Z.
func samaDepan(a, b string, kecil bool) int {
	n := 0
	for n < len(a) && n < len(b) && (a[n] == b[n] || kecil && hurufKecil(a[n]) == hurufKecil(b[n])) {
		n++
	}
	return n
}

func hurufKecil(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		c += 'a' - 'A'
	}
	return c
}

func di(syarat func(s string, i int) bool) simpul {
	return func(c *pencocok, i int, lanjut func(int) bool) bool { return syarat(c.s, i) && lanjut(i) }
}

func hurufKata(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func batasKata(s string, i int) bool {
	return (i > 0 && hurufKata(s[i-1])) != (i < len(s) && hurufKata(s[i]))
}

// ---- pengurai pola ----

type bendera struct{ kecil, baris, titik, longgar bool } // (?i), (?m), (?s), dan (?x)

// rentang adalah panjang terpendek dan terpanjang teks yang bisa cocok dengan satu bagian pola.
type rentang struct{ dekat, jauh int }

func tambahPanjang(a, b int) int { return min(a+b, tanpaBatas) }
func kaliPanjang(a, b int) int   { return min(a*b, tanpaBatas) }

type penguraiPola struct {
	bendera
	lebar   rentang // panjang bagian yang terakhir dibaca
	s       string
	i       int
	grup    int
	rujukan int // nomor terbesar yang dirujuk
	nama    map[string]int

	bertumpuk bool
}

func (p *penguraiPola) makan(awalan string) bool {
	if strings.HasPrefix(p.s[p.i:], awalan) {
		p.i += len(awalan)
		return true
	}
	return false
}

// sampai mengambil teks sampai sebelum penutupnya.
func (p *penguraiPola) sampai(tutup string) (string, error) {
	isi, _, ada := strings.Cut(p.s[p.i:], tutup)
	if !ada {
		return "", fmt.Errorf("%s belum ditutup", tutup)
	}
	p.i += len(isi) + len(tutup)
	return isi, nil
}

func (p *penguraiPola) pilihan() (simpul, error) {
	var l []simpul
	lebar := rentang{dekat: tanpaBatas}
	for {
		x, err := p.urutan()
		if err != nil {
			return nil, err
		}
		l = append(l, x)
		lebar = rentang{min(lebar.dekat, p.lebar.dekat), max(lebar.jauh, p.lebar.jauh)}
		if !p.makan("|") {
			break
		}
	}
	p.lebar = lebar
	if len(l) == 1 {
		return l[0], nil
	}
	return func(c *pencocok, i int, lanjut func(int) bool) bool {
		for _, x := range l {
			if x(c, i, lanjut) {
				return true
			}
		}
		return false
	}, nil
}

func (p *penguraiPola) urutan() (simpul, error) {
	var l []simpul
	var lebar rentang
	for {
		for p.longgar && p.i < len(p.s) && strings.IndexByte(" \t\r\n#", p.s[p.i]) >= 0 {
			if p.s[p.i] == '#' {
				if _, err := p.sampai("\n"); err != nil {
					p.i = len(p.s)
				}
				continue
			}
			p.i++
		}
		if p.i >= len(p.s) || p.s[p.i] == '|' || p.s[p.i] == ')' {
			p.lebar = lebar
			return rangkai(l), nil
		}
		x, h, err := p.atom()
		if err == nil {
			x, err = p.ulangan(x, h)
		}
		if err != nil {
			return nil, err
		}
		l = append(l, x)
		lebar = rentang{tambahPanjang(lebar.dekat, p.lebar.dekat), tambahPanjang(lebar.jauh, p.lebar.jauh)}
	}
}

// atom membaca satu bagian pola. h terisi kalau panjangnya selalu satu huruf, supaya perulangannya bisa dikerjakan cepat.
func (p *penguraiPola) atom() (x simpul, h *himpunan, err error) {
	c, baris := p.s[p.i], p.baris
	p.lebar = rentang{}
	p.i++
	switch c {
	case '(':
		x, err = p.kurung()
		return x, nil, err
	case '^':
		return di(func(s string, i int) bool { return i == 0 || baris && s[i-1] == '\n' }), nil, nil
	case '$':
		return di(func(s string, i int) bool { return i == len(s) || baris && s[i] == '\n' }), nil, nil
	case '*', '+', '?':
		return nil, nil, errors.New("tanda ulang tanpa isi")
	case '\\':
		if x, err = p.khusus(); x != nil || err != nil {
			return x, nil, err
		}
		h, _, err = p.lolos()
	case '[':
		h, err = p.kelas()
	case '.':
		h = &himpunan{}
		h['\n'] = !p.titik
		h.balik()
	default:
		h = &himpunan{}
		h[c] = true
	}
	if err != nil {
		return nil, nil, err
	}
	if p.kecil {
		h.samakan()
	}
	p.lebar = rentang{1, 1}
	return satuHuruf(h), h, nil
}

var polaKurawal = regexp.MustCompile(`^\{(\d{1,5})(?:(,)(\d{1,5})?)?\}`)

// ulangan membaca *, +, ?, atau {m,n} di belakang satu bagian.
func (p *penguraiPola) ulangan(x simpul, h *himpunan) (simpul, error) {
	min, maks := 0, tanpaBatas
	switch {
	case p.makan("*"):
	case p.makan("+"):
		min = 1
	case p.makan("?"):
		maks = 1
	default:
		m := polaKurawal.FindStringSubmatch(p.s[p.i:])
		if m == nil {
			return x, nil
		}
		p.i += len(m[0])
		min, _ = strconv.Atoi(m[1])
		if m[3] != "" {
			maks, _ = strconv.Atoi(m[3])
		} else if m[2] == "" {
			maks = min
		}
		if maks < min {
			return nil, errors.New("batas ulangnya terbalik")
		}
	}
	var cara byte
	if p.makan("?") {
		cara = '?'
	} else if p.makan("+") {
		cara = '+'
	}
	if p.i < len(p.s) && strings.IndexByte("*+?", p.s[p.i]) >= 0 {
		return nil, errors.New("tanda ulangnya berurutan")
	}
	p.lebar = rentang{kaliPanjang(p.lebar.dekat, min), kaliPanjang(p.lebar.jauh, maks)}
	if h != nil {
		return ulangHuruf(h, min, maks, cara), nil
	}
	p.bertumpuk = true
	return ulang(x, min, maks, cara), nil
}

// kurung membaca isi kurung, setelah kurung bukanya.
func (p *penguraiPola) kurung() (simpul, error) {
	lama := p.bendera
	var bungkus func(simpul) simpul
	kelompok := func(nama string) {
		p.grup++
		n := p.grup
		if nama != "" {
			p.nama[nama] = n
		}
		bungkus = func(x simpul) simpul { return tangkap(n, x) }
	}
	mengintip := func(belakang, bukan bool) {
		bungkus = func(x simpul) simpul {
			isi := p.lebar
			p.lebar = rentang{}
			return intip(x, belakang, bukan, isi)
		}
	}
	switch {
	case !p.makan("?"):
		kelompok("")
	case p.makan(":"):
	case p.makan(">"):
		bungkus = sekali
	case p.makan("="):
		mengintip(false, false)
	case p.makan("!"):
		mengintip(false, true)
	case p.makan("<="):
		mengintip(true, false)
	case p.makan("<!"):
		mengintip(true, true)
	case p.makan("#"):
		_, err := p.sampai(")")
		return rangkai(nil), err
	case p.makan("P="):
		n, err := p.sampai(")")
		if err != nil {
			return nil, err
		}
		return p.rujukNama(n)
	case p.makan("P<"), p.makan("<"):
		n, err := p.sampai(">")
		if err != nil {
			return nil, err
		}
		kelompok(n)
	case p.makan("'"):
		n, err := p.sampai("'")
		if err != nil {
			return nil, err
		}
		kelompok(n)
	default:
		for nyala := true; ; p.i++ {
			if p.i >= len(p.s) {
				return nil, errors.New("kurungnya belum ditutup")
			}
			switch p.s[p.i] {
			case '-':
				nyala = false
			case 'i':
				p.kecil = nyala
			case 'm':
				p.baris = nyala
			case 's':
				p.titik = nyala
			case 'x':
				p.longgar = nyala
			case ')': // berlaku sampai akhir kurung di luarnya
				p.i++
				return rangkai(nil), nil
			case ':':
			default:
				return nil, fmt.Errorf("(?%c belum didukung", p.s[p.i])
			}
			if p.s[p.i] == ':' {
				p.i++
				break
			}
		}
	}
	x, err := p.pilihan()
	if err != nil {
		return nil, err
	}
	if !p.makan(")") {
		return nil, errors.New("kurungnya belum ditutup")
	}
	p.bendera = lama
	if bungkus != nil {
		x = bungkus(x)
	}
	return x, nil
}

func (p *penguraiPola) rujukNama(nama string) (simpul, error) {
	n := p.nama[nama]
	if n == 0 {
		return nil, fmt.Errorf("kelompok %s tidak ada", nama)
	}
	p.lebar = rentang{0, tanpaBatas}
	return rujuk(n, p.kecil), nil
}

// khusus membaca tanda \ yang bukan satu huruf, misalnya \b dan \1. nil: satu huruf biasa.
func (p *penguraiPola) khusus() (simpul, error) {
	if p.i >= len(p.s) {
		return nil, errors.New(`ada \ di ujung`)
	}
	c := p.s[p.i]
	p.i++
	switch {
	case c >= '1' && c <= '9':
		ujung := p.i
		for ujung < len(p.s) && p.s[ujung] >= '0' && p.s[ujung] <= '9' {
			ujung++
		}
		n, _ := strconv.Atoi(p.s[p.i-1 : ujung])
		if n > 9 && n > p.grup && c < '8' { // tidak ada kelompoknya, jadi angka oktal: \303
			break
		}
		p.i, p.rujukan, p.lebar = ujung, max(p.rujukan, n), rentang{0, tanpaBatas}
		return rujuk(n, p.kecil), nil
	case c == 'k':
		for _, x := range []string{"<>", "{}", "''"} {
			if p.makan(x[:1]) {
				n, err := p.sampai(x[1:])
				if err != nil {
					return nil, err
				}
				return p.rujukNama(n)
			}
		}
		return nil, errors.New(`\k tanpa nama`)
	case c == 'b':
		return di(batasKata), nil
	case c == 'B':
		return di(func(s string, i int) bool { return !batasKata(s, i) }), nil
	case c == 'A' || c == 'G':
		return di(func(_ string, i int) bool { return i == 0 }), nil
	case c == 'z':
		return di(func(s string, i int) bool { return i == len(s) }), nil
	case c == 'Z':
		return di(func(s string, i int) bool { return i == len(s) || i == len(s)-1 && s[i] == '\n' }), nil
	case c == 'Q':
		isi, err := p.sampai(`\E`)
		if err != nil {
			isi, p.i = p.s[p.i:], len(p.s)
		}
		var l []simpul
		for i := range len(isi) {
			h := &himpunan{}
			h[isi[i]] = true
			if p.kecil {
				h.samakan()
			}
			l = append(l, satuHuruf(h))
		}
		p.lebar = rentang{len(isi), len(isi)}
		return rangkai(l), nil
	case strings.IndexByte("KRXCcgo", c) >= 0:
		return nil, fmt.Errorf(`\%c belum didukung`, c)
	}
	p.i--
	return nil, nil
}

// lolos membaca huruf di belakang \. satu bernilai -1 kalau yang dimaksud sekumpulan huruf, misalnya \d.
func (p *penguraiPola) lolos() (h *himpunan, satu int, err error) {
	if p.i >= len(p.s) {
		return nil, 0, errors.New(`ada \ di ujung`)
	}
	c := p.s[p.i]
	p.i++
	h = &himpunan{}
	if i := strings.IndexByte("dDwWsShHvVN", c); i >= 0 {
		for x := range h {
			b := byte(x)
			switch c | 0x20 {
			case 'd':
				h[x] = b >= '0' && b <= '9'
			case 'w':
				h[x] = hurufKata(b)
			case 's':
				h[x] = b == ' ' || b >= '\t' && b <= '\r'
			case 'h':
				h[x] = b == ' ' || b == '\t' || b == 0xa0
			case 'v':
				h[x] = b >= '\n' && b <= '\r' || b == 0x85
			case 'n':
				h[x] = b == '\n'
			}
		}
		if c < 'a' {
			h.balik()
		}
		return h, -1, nil
	}
	satu = int(c)
	switch c {
	case 'p', 'P': // tiap byte dibaca sebagai huruf Latin-1
		nama := p.s[p.i:min(p.i+1, len(p.s))]
		if p.i += len(nama); nama == "{" {
			if nama, err = p.sampai("}"); err != nil {
				return nil, 0, err
			}
		}
		re, err := regexp.Compile(`^\` + string(c) + "{" + strings.Replace(nama, "L&", "LC", 1) + "}")
		if err != nil {
			return nil, 0, fmt.Errorf(`\%c{%s} belum didukung`, c, nama)
		}
		for x := range h {
			h[x] = re.MatchString(string(rune(x)))
		}
		return h, -1, nil
	case 't':
		satu = '\t'
	case 'n':
		satu = '\n'
	case 'r':
		satu = '\r'
	case 'f':
		satu = '\f'
	case 'e':
		satu = 0x1b
	case 'a':
		satu = 7
	case '0', '1', '2', '3', '4', '5', '6', '7', 'x':
		angka, dasar, panjang := string(rune(c)), 8, 3
		if c == 'x' {
			angka, dasar, panjang = "", 16, 2
		}
		if c == 'x' && p.makan("{") {
			if angka, err = p.sampai("}"); err != nil {
				return nil, 0, err
			}
		} else {
			for len(angka) < panjang && p.i < len(p.s) {
				if _, err := strconv.ParseUint(p.s[p.i:p.i+1], dasar, 8); err != nil {
					break
				}
				angka += p.s[p.i : p.i+1]
				p.i++
			}
		}
		n, err := strconv.ParseUint("0"+angka, dasar, 8)
		if err != nil {
			return nil, 0, fmt.Errorf("%s bukan satu huruf", angka)
		}
		satu = int(n)
	}
	h[satu] = true
	return h, satu, nil
}

var kelasPosix = map[string]string{"alnum": "0-9A-Za-z", "alpha": "A-Za-z", "ascii": "\x00-\x7f", "blank": " \t", "cntrl": "\x00-\x1f\x7f", "digit": "0-9",
	"graph": "!-~", "lower": "a-z", "print": " -~", "punct": "!-/:-@[-`{-~", "space": " \t-\r", "upper": "A-Z", "word": "0-9A-Za-z_", "xdigit": "0-9A-Fa-f"}

func (p *penguraiPola) kelas() (*himpunan, error) {
	h, bukan, err := p.isiKelas()
	if err != nil {
		return nil, err
	}
	if p.kecil {
		h.samakan()
	}
	if bukan {
		h.balik()
	}
	return h, nil
}

// isiKelas membaca isi kurung siku, setelah kurung bukanya.
func (p *penguraiPola) isiKelas() (h *himpunan, bukan bool, err error) {
	h, bukan = &himpunan{}, p.makan("^")
	for awal := true; awal || !p.makan("]"); awal = false {
		if p.i >= len(p.s) {
			return nil, false, errors.New("kurung sikunya belum ditutup")
		}
		if n, _, ada := strings.Cut(p.s[p.i:], ":]"); ada && strings.HasPrefix(n, "[:") {
			nama, balik := strings.CutPrefix(n[2:], "^")
			if isi, ada := kelasPosix[nama]; ada {
				x := &himpunan{}
				for i := 0; i < len(isi); i++ {
					if i+2 < len(isi) && isi[i+1] == '-' {
						x.isi(int(isi[i]), int(isi[i+2]))
						i += 2
					} else {
						x[isi[i]] = true
					}
				}
				if balik {
					x.balik()
				}
				h.gabung(x)
				p.i += len(n) + 2
				continue
			}
		}
		x, dari, err := p.hurufKelas()
		if err != nil {
			return nil, false, err
		}
		if dari < 0 {
			h.gabung(x)
			continue
		}
		sampai, simpan := dari, p.i
		if p.i+1 < len(p.s) && p.s[p.i] == '-' && p.s[p.i+1] != ']' {
			p.i++
			_, n, err := p.hurufKelas()
			switch {
			case err != nil:
				return nil, false, err
			case n < 0: // [a-\d]: tanda hubungnya huruf biasa
				p.i = simpan
			case n < dari:
				return nil, false, errors.New("rentang di kurung siku terbalik")
			default:
				sampai = n
			}
		}
		h.isi(dari, sampai)
	}
	return h, bukan, nil
}

func (p *penguraiPola) hurufKelas() (*himpunan, int, error) {
	c := p.s[p.i]
	p.i++
	if c != '\\' {
		return nil, int(c), nil
	}
	if p.makan("b") {
		return nil, '\b', nil
	}
	if p.i < len(p.s) && strings.IndexByte("KRXCcgoQE", p.s[p.i]) >= 0 {
		return nil, 0, fmt.Errorf(`\%c di dalam kurung siku belum didukung`, p.s[p.i])
	}
	return p.lolos()
}

func (h *himpunan) isi(dari, sampai int) {
	for i := dari; i <= sampai; i++ {
		h[i] = true
	}
}

func (h *himpunan) balik() {
	for i := range h {
		h[i] = !h[i]
	}
}

func (h *himpunan) gabung(x *himpunan) {
	for i := range h {
		h[i] = h[i] || x[i]
	}
}

// tulis menuliskannya sebagai kurung siku untuk pustaka Go.
func (h *himpunan) tulis(b *strings.Builder, bukan bool) {
	b.WriteByte('[')
	if bukan {
		b.WriteByte('^')
	}
	fmt.Fprintf(b, `\x{%x}`, hurufLuar) // tidak pernah ada di teksnya, supaya kurungnya tidak kosong
	for i := 0; i < len(h); i++ {
		if dari := i; h[i] {
			for i+1 < len(h) && h[i+1] && i+1 != utf8.RuneSelf { // di antara 0x7f dan U+E080 ada huruf yang bagi [NC] sama dengan k dan s
				i++
			}
			fmt.Fprintf(b, `\x{%x}-\x{%x}`, hurufGo(dari), hurufGo(i))
		}
	}
	b.WriteByte(']')
}

// samakan menganggap huruf besar dan kecil sama.
func (h *himpunan) samakan() {
	for i := 'a'; i <= 'z'; i++ {
		ada := h[i] || h[i-32]
		h[i], h[i-32] = ada, ada
	}
}
