package main

import (
	"math/rand/v2"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// cobaSendiri: habis berarti pencariannya dihentikan karena terlalu lama.
func (p *pola) cobaSendiri(s string) (m []int, habis bool) {
	jatah := maksLangkah
	m = p.cariSendiri(s, &jatah)
	return m, jatah <= 0
}

// TestPolaSendiri membandingkan pencocok buatan sendiri dengan pustaka Go, di pola yang bisa dikerjakan keduanya.
func TestPolaSendiri(t *testing.T) {
	teks := []string{"", "a", "index.php", "/index.php/a", "produk/12", "Produk/12/", "aab", "abab", "aaa bbb", "x\ny", "a.b-c_d", "wp-content/uploads/2026/12/foto-1.JPG",
		"k=1&hal=22&z", "admin", "/admin/", "a]b", "^$", "0123456789", "WWW.contoh.test", "  spasi  "}
	terlalu := 0
	banding := func(s string, samaBesar bool) {
		t.Helper()
		awal := "(?s)"
		if samaBesar {
			awal = "(?is)"
		}
		re, err := regexp.Compile(awal + s)
		if err != nil {
			t.Fatalf("%q: %v", s, err)
		}
		x, err := uraiPola(s, samaBesar)
		if err != nil {
			t.Errorf("%q: %v", s, err)
			return
		}
		p, err := buatPola(s, samaBesar)
		if err != nil {
			t.Errorf("%q: %v", s, err)
			return
		}
		for _, y := range append(teks, strings.NewReplacer(`^`, "", `$`, "", `\`, "").Replace(s)) {
			a, habis := x.cobaSendiri(y)
			b := re.FindStringSubmatchIndex(y)
			if !habis && !slices.Equal(a, b) {
				t.Errorf("%q di %q: %v, harusnya %v", s, y, a, b)
			} else if habis {
				terlalu++
			}
			if c := p.cari(y); !slices.Equal(c, b) || (c == nil) != (b == nil) {
				t.Errorf("%q di %q: jalan pintasnya memberi %v, harusnya %v", s, y, c, b)
			}
		}
	}
	for _, s := range []string{``, `^`, `.`, `.*`, `^.*`, `^.*$`, `(.*)`, `^(.*)`, `(.*)$`, `^(.*)$`, `^index\.php$`, `^a$`, `^aaa bbb$`, `^produk/12$`, `^a\.b\-c\_d$`, `^wp-content\/x$`} {
		banding(s, false)
		banding(s, true)
		if p, _ := buatPola(s, false); p == nil || p.mudah == 0 {
			t.Errorf("%q masih memakai mesin regex", s)
		}
	}
	for _, s := range []string{`$`, `^$`, `^(.+)/$`, `^index.php$`, `^index\.php`, `^a+$`, `^a|b$`, `^produk/([0-9]+)/?$`, `^(\w+)/(\d+)/?$`, `a|b|ab`, `(a|ab)(c|bcd)?`,
		`a*?b`, `a+?`, `(a+)(a*)`, `^([^/]+)/([^/.]+)/?$`, `[^\.]+`, `[a-c]+`, `[]a]+`, `[^]a]+`, `[a\]-]+`, `[-a]+`, `[a-]+`, `[\w.-]+`, `[[:alpha:]]+`, `[^[:digit:]]+`, `[[:^space:]]+`,
		`a{2}`, `a{2,}`, `a{1,2}?`, `(ab){1,2}`, `a{,2}`, `x{`, `\bb`, `\Ba`, `\Aa`, `b\z`, `(?:ab)+`, `(?i)PHP$`, `(?i:php)$`, `(?-s).+`, `(?m)^y`, `(?m)x$`, `\x2e`, `\x{2e}`, `\.(jpe?g|png|gif)$`,
		`(?P<n>a)b`, `(?<n>a)b`, `\Q.\Eb`, `\Qa.`, `[\d-]+`, `\/`, `[\/]`, `\t| `, `\S+$`, `\D+`, `\W`, `[\s\S]*`, `(a)|(b)`, `((a)|(b))+`, `()`, `(|a)b`} {
		banding(s, false)
		banding(s, true)
	}

	acak := rand.New(rand.NewPCG(1, 2))
	var buat func(dalam int) (s string, kosong bool)
	satu := func() (string, bool) {
		l := []string{"a", "b", "/", `\.`, ".", `\d`, `\w`, "[a-c]", "[^/]", "[0-9a]", "-", "1"}
		return l[acak.IntN(len(l))], false
	}
	buat = func(dalam int) (string, bool) {
		var b strings.Builder
		kosong := true
		for range 1 + acak.IntN(3) {
			s, k := satu()
			if dalam > 0 && acak.IntN(3) == 0 {
				l := make([]string, 1+acak.IntN(2))
				k = false
				for i := range l {
					var x bool
					l[i], x = buat(dalam - 1)
					k = k || x
				}
				s = []string{"(", "(?:"}[acak.IntN(2)] + strings.Join(l, "|") + ")"
			}
			if !k { // perulangan bagian yang bisa kosong berbeda kelompoknya di tiap mesin regex
				u := []string{"", "", "*", "+", "?", "*?", "+?", "??", "{2}", "{1,2}", "{0,3}?"}[acak.IntN(11)]
				k = strings.HasPrefix(u, "*") || strings.HasPrefix(u, "?") || strings.HasPrefix(u, "{0")
				s += u
			}
			if acak.IntN(12) == 0 {
				s += []string{"^", "$", `\b`}[acak.IntN(3)]
			}
			b.WriteString(s)
			kosong = kosong && k
		}
		return b.String(), kosong
	}
	for range 1000 {
		s, _ := buat(3)
		banding(s, acak.IntN(2) == 0)
		if t.Failed() {
			break
		}
	}
	if terlalu > 40 {
		t.Errorf("%d pencarian dihentikan karena terlalu lama", terlalu)
	}
}

// TestPolaPerl: fitur di luar pustaka Go. Isinya pola, teks, lalu hasilnya: kecocokan dan kelompoknya, atau "-" kalau tidak cocok.
func TestPolaPerl(t *testing.T) {
	for _, x := range [][3]string{
		{`^(?!public/)(.*)$`, "public/a", "-"},
		{`^(?!public/)(.*)$`, "a/public/", "a/public/|a/public/"},
		{`^(?=.*\d)\w+$`, "abc1", "abc1"},
		{`^(?=.*\d)\w+$`, "abc", "-"},
		{`(?<!robots)\.txt$`, "robots.txt", "-"},
		{`(?<!robots)\.txt$`, "lain.txt", ".txt"},
		{`(?<=/)(\w+)$`, "a/bc", "bc|bc"},
		{`^(/.+)/(.*)::\2$`, "/app/produk/1::produk/1", "/app/produk/1::produk/1|/app|produk/1"},
		{`^(/.+)/(.*)::\2$`, "/produk/1::produk/1", "-"},
		{`(a)(b)?\2`, "a", "-"},
		{`(?<x>[ab])\k<x>`, "abb", "bb|b"},
		{`(?P<x>[ab])(?P=x)`, "abb", "bb|b"},
		{`(?>a+)b`, "aaab", "aaab"},
		{`(?>a+)ab`, "aaab", "-"},
		{`a++b`, "aaab", "aaab"},
		{`a++ab`, "aaab", "-"},
		{`(?>(a|ab))(c)?`, "abc", "a|a|"},
		{`(?!a)(?i)A|b`, "ab", "b"},
		{`(?x) (?!x) a \  b # catatan`, "a b", "a b"},
		{`(?!z)[[:upper:]]\h+\d`, "a B 1", "B 1"},
		{`(?!z)\N+`, "\na", "a"},
		{`(?!z)(?#catatan)a`, "a", "a"},
		{`(?!z)\060`, "0", "0"},
		{`(?!z)\141b`, "ab", "ab"},
		{`(?!z)[\141-\143\8]+`, "abc8d", "abc8"},
		{`(?!z)()()()()()()()()()(a)(b)\10\11`, "abab", "abab||||||||||a|b"},
		{`x(?!y)$|\Aq`, "xy", "-"},
		{`(?!z)(a|b)*c`, "abac", "abac|a"},
		{`(?!z)(a*)*b`, "aab", "aab|"},
		{`(?<!a)b`, "ab", "-"},
		{`(?<!a|bc)d`, "bcdad", "-"},
		{`(?<!a|bc)d`, "cd", "d"},
		{`(?<=^|/)x`, "ax/x", "x"},
		{`(?<=a{2,3})b`, "ab aab", "b"},
		{`(?<=(a|bc))d`, "bcd", "d|bc"},
		{`(?<=a(?!b).)d`, "abdacd", "d"},
		{`(?<=\Qa.\E)b`, "axba.b", "b"},
		{`(?<!\bx)y`, "xy", "-"},
		{`(a)(?<=\1)b`, "ab", "ab|a"},
		{`(?<=(?i)A)b`, "ab", "b"},
		// Tab tegak termasuk spasi.
		{`a\s+b`, "a \vb", "a \vb"},
		{`a\Sb|c`, "a\vbc", "c"},
		{`a[,\s]+b`, "a,\v b", "a,\v b"},
		{`a[^\s]b|c`, "a\vbc", "c"},
		{`[\S]+`, "\va!\xe9 ", "a!\xe9"},
		{`[^\S]+`, "a \v\tb", " \v\t"},
		{`[]\s]+`, "a]\v", "]\v"},
		{`[^]\s]+`, "]\va", "a"},
		{`[[:digit:]\s]+`, "a1\v:", "1\v"},
		{`[\s-x]+`, "a-\vxy", "-\vx"},
		{`\Q[\s\E\s`, "[\\s\v", "[\\s\v"},
		{`\\s`, "\v\\s", "\\s"},
		{`a\v+b`, "a\n\x85\vb", "a\n\x85\vb"},
		{`[^\va]+`, "a\n\x85b\x86", "b\x86"},
		{`(?!z)\v+`, "a\n\x85\r", "\n\x85\r"},
		{`\h+`, "a\n \xa0\t", " \xa0\t"},
		{`(?!z)[\h]+`, "a\n \xa0\t", " \xa0\t"},
		{`[\w-]+[\s-]`, "a-b-\v", "a-b-\v"},
		{`(a)(b)(c)(d)(e)(f)(g)(h)(i)(j)\10$`, "abcdefghijj", "abcdefghijj|a|b|c|d|e|f|g|h|i|j"},
		{`(a)(b)(c)(d)(e)(f)(g)(h)(i)(j)\10$`, "abcdefghij\b", "-"},
		{`(a)\10`, "aa\b", "a\b|a"},
		// Tiap byte satu huruf, juga di luar ASCII.
		{`^.$`, "\xc3\xa9", "-"},
		{`.`, "\xc3\xa9", "\xc3"},
		{`a(.)`, "a\xc3\xa9", "a\xc3|\xc3"},
		{`[\x80-\xff]+`, "a\xc3\xa9b", "\xc3\xa9"},
		{`[^\x20-\x7e]`, "a\xff", "\xff"},
		{`\xc3(.*)$`, "a\xc3\xa9b", "\xc3\xa9b|\xa9b"},
		{"caf\xc3\xa9$", "/caf\xc3\xa9", "caf\xc3\xa9"},
		{"[\xc3\xa9]", "\xa9", "\xa9"},
		{`(?!z)[\x80-\xff]+`, "a\xc3\xa9b", "\xc3\xa9"},
		{"(\xff)|b", "b", "b|"},
		{`(?!z)\303(.)\1`, "\xc3\xa9\xa9", "\xc3\xa9\xa9|\xa9"},
		// Besar dan kecil hanya disamakan untuk A sampai Z.
		{`(?i)\xc9A`, "\xe9a\xc9a", "\xc9a"},
		{`(?i)\311A`, "\xe9a\xc9a", "\xc9a"},
		{`(?i)[^\xc3]`, "\xe3", "\xe3"},
		{`(?i)(.)\1`, "\xc3\xa9aA", "aA|a"},
		{`(?i)(..)-\1$`, "\xc3\xa9-\xc3\x89", "-"},
		{`^[\p{L}0-9-]+$`, "artikel-\xe9-1", "artikel-\xe9-1"},
		{`^[\p{L}0-9-]+$`, "artikel_1", "-"},
		{`(?i)^[\p{L}\xe90-9-]+$`, "Artikel-\xe9-1", "Artikel-\xe9-1"},
		{`^(?!admin)[\p{L}0-9-]+$`, "artikel-1", "artikel-1"},
		{`^(?!admin)[\p{L}0-9-]+$`, "admin-1", "-"},
		{`(?i)\P{L}+`, "Ks1-\xd7\xe9", "1-\xd7"},
		{`(?i)[^\p{L}]+`, "Ks1-\xd7\xe9", "1-\xd7"},
		{`\p{Cyrillic}|b`, "\xd0\xb0b", "b"},
		{`\pL\PL`, "a\xe91", "\xe91"},
		{`^\p{Any}\p{L&}$`, "\xe9a", "\xe9a"},
		{`(?i)(\xe9|x).*(\xc9|y)`, "\xe9\xc9\xe9Y\xe9", "\xe9\xc9\xe9Y|\xe9|Y"},
		{`(?i)[\xe0-\xff]+`, "\xc9a\xe9\xff", "\xe9\xff"},
		{`(?i)[\x7f-\xff]`, "ksKS\x80", "\x80"},
		{`(?i)[^\x7f-\xff]+`, "\x80ksKS", "ksKS"},
		{`(?i)[^a\xe9]+`, "aA\xe9\xc9b", "\xc9b"},
	} {
		p, err := buatPola(x[0], false)
		if err != nil {
			t.Errorf("%s: %v", x[0], err)
			continue
		}
		dapat := "-"
		if m := p.cari(x[1]); m != nil {
			var l []string
			for i := range len(m) / 2 {
				l = append(l, tangkapan{x[1], m}.ke(i))
			}
			dapat = strings.Join(l, "|")
		}
		if dapat != x[2] {
			t.Errorf("%s di %q: %q, harusnya %q", x[0], x[1], dapat, x[2])
		}
	}
	for _, s := range []string{`(`, `)`, `(?!`, `[a`, `a(?!b))`, `*a`, `a**`, `\2(a)`, `\`, `[b-a]`, `(?!a)\K`, `(?R)`, `(?!a)a{3,1}`, `(?&x)`, `\k<x>`, `(?!a)\x{fff}`, `(?!a)\400`, `(?!a)\g1`, `(?!a)\cA`} {
		if _, err := buatPola(s, false); err == nil {
			t.Errorf("%s harusnya ditolak", s)
		}
	}
	// Pola yang waktunya meledak dihentikan, dan yang panjang tidak menghabiskan tumpukan. Batas waktunya longgar, karena mesinnya bisa
	// sedang sibuk. Tanpa jatah langkah, waktunya bertahun-tahun.
	for _, s := range []string{`^(?!z)(a+)+$`, `^(?!z)(a|a)*$`, `(?!z)(a*)*b`, `(?!z)(?:a?){30}a{30}b`, `^(?!z)(.*)(.*)(.*)(.*)(.*)(.*)x$`, `(.*)\1b`} {
		p, err := buatPola(s, false)
		if err != nil {
			t.Fatal(err)
		}
		mulai := time.Now()
		if m, habis := p.cobaSendiri(strings.Repeat("a", 5000) + "!"); m != nil || !habis {
			t.Errorf("%s: %v %v", s, m, habis)
		}
		if x := time.Since(mulai); x > maksUji {
			t.Errorf("%s memakan %v", s, x)
		}
	}
	// Membandingkan teks yang panjang ikut memotong jatah.
	c := &pencocok{s: strings.Repeat("a", 16_000) + strings.Repeat("A", 16_000), grup: []int{0, 0, 0, 16_000}, langkah: maksLangkah}
	if !rujuk(1, true)(c, 16_000, func(i int) bool { return i == 32_000 }) || c.langkah > maksLangkah-1000 {
		t.Errorf("sisa %d langkah", c.langkah)
	}
}

const maksUji = 20 * time.Second

// TestGanti: Header edit* mengerjakan sisa teksnya tanpa membaca ulang semuanya.
func TestGanti(t *testing.T) {
	for _, x := range [][5]string{
		{`a`, "banana", "o", "bonana", "bonono"},
		{`^b?a`, "baab", "-", "-ab", "--b"},
		{`(\xc3.)`, "x\xc3\xa9y\xc3\xa8z", "[$1]", "x[\xc3\xa9]y\xc3\xa8z", "x[\xc3\xa9]y[\xc3\xa8]z"},
		{`(?!z)(\xc3.)`, "x\xc3\xa9y\xc3\xa8z", "[$1]", "x[\xc3\xa9]y\xc3\xa8z", "x[\xc3\xa9]y[\xc3\xa8]z"},
		{`é`, "é-é", "É", "É-é", "É-É"},
		{``, "é", "a", "aé", "aé"},
		{`^(.*)$`, "é", "$1; Secure", "é; Secure", "é; Secure"},
		{`.`, "é", "x", "x\xa9", "xx"},
	} {
		p, err := buatPola(x[0], false)
		if err != nil {
			t.Fatal(err)
		}
		if a, b := p.ganti(x[1], x[2], false), p.ganti(x[1], x[2], true); a != x[3] || b != x[4] {
			t.Errorf("%q di %q: %q dan %q", x[0], x[1], a, b)
		}
	}
	for _, s := range []string{`;`, `(?!z);`} {
		p, _ := buatPola(s, false)
		mulai := time.Now()
		if x := p.ganti(strings.Repeat(";", 30_000)+"\xff", "", true); x != "\xff" {
			t.Errorf("%s: %d huruf", s, len(x))
		}
		t.Logf("%s: %v", s, time.Since(mulai))
	}
	p, _ := buatPola(`(?=[^&]*b)a`, false) // jatah langkahnya untuk seluruh teks, bukan untuk tiap penggantian
	defer func() {
		if x := recover(); x != errRumit {
			t.Error(x)
		}
	}()
	p.ganti(strings.Repeat("a", 30_000)+"b", "", true)
	t.Error("tidak dihentikan")
}

// TestPolaPanjang: teks yang panjang tidak boleh membuat aturan yang melarang sesuatu terlewati, dan tidak boleh menghabiskan CPU.
func TestPolaPanjang(t *testing.T) {
	panjang := strings.Repeat("a", 1000)
	for _, x := range []struct {
		pola, teks string
		cocok      bool
	}{
		{`(?<!aman_)eval\(`, strings.Repeat(panjang, 31) + "eval(1)", true},
		{`(?<!aman_)eval\(`, strings.Repeat(panjang, 31) + "aman_eval(1)", false},
		{`(?!aman)[a-z]+=eval\(`, "p=" + panjang + "&x=eval(1)", true},
		{`^(?!.*\.(?:css|js)$).*$`, strings.Repeat(panjang, 31), true},
		{`^(?=.*x)(?=.*y)`, strings.Repeat(panjang, 31), false},
	} {
		p, err := buatPola(x.pola, false)
		if err != nil {
			t.Fatal(err)
		}
		mulai := time.Now()
		if m, habis := p.cobaSendiri(x.teks); habis || (m != nil) != x.cocok {
			t.Errorf("%s: %v, habis %v", x.pola, m, habis)
		}
		if n := time.Since(mulai); n > maksUji {
			t.Errorf("%s memakan %v", x.pola, n)
		}
	}
	// Alamat sepanjang batas Apache tetap selesai diperiksa, dan tumpukannya tidak tertinggal walaupun datangnya bersamaan.
	p, _ := buatPola(`^((?!eval\().)*$`, false)
	alamat := strings.Repeat("kata=biasa&", 744)[:8180]
	var awal, akhir runtime.MemStats
	runtime.ReadMemStats(&awal)
	mulai := time.Now()
	var g sync.WaitGroup
	for range 10 {
		for teks, cocok := range map[string]bool{alamat: true, alamat + "eval(": false} {
			g.Go(func() {
				if (p.cari(teks) != nil) != cocok {
					t.Errorf("%d huruf: hasilnya salah", len(teks))
				}
			})
		}
	}
	g.Wait()
	runtime.ReadMemStats(&akhir)
	if t.Logf("%v, dari sistem %d KB", time.Since(mulai)/20, (akhir.Sys-awal.Sys)>>10); akhir.Sys-awal.Sys > 80<<20 { // satu tumpukan sekitar 25 MB
		t.Error("tumpukannya kebanyakan")
	}
	for _, s := range []string{`(?=.*a)b`, `(?=[^&]*a)b`, `(?=[a-z]*a)b`} {
		p, err := buatPola(s, false)
		if err != nil {
			t.Fatal(err)
		}
		mulai := time.Now()
		_, habis := p.cobaSendiri(strings.Repeat(panjang, 31) + "bot")
		if n := time.Since(mulai); n > maksUji {
			t.Errorf("%s memakan %v", s, n)
		} else {
			t.Logf("%s: %v, habis %v", s, n, habis)
		}
	}
}

func FuzzPola(f *testing.F) {
	f.Add(`^(?!public/)(.*)$`, "a/b")
	f.Add(`(?<!a)(b)\1`, "bb")
	f.Fuzz(func(t *testing.T, s, teks string) {
		_, _ = buatPola(s, true)
		p, err := uraiPola(s, false)
		if err != nil || len(s) > 200 || len(teks) > 200 {
			return
		}
		if m, _ := p.cobaSendiri(teks); m != nil && (m[0] < 0 || m[1] < m[0] || m[1] > len(teks)) {
			t.Errorf("%v", m)
		}
	})
}
