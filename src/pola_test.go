package main

import (
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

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
			a, habis := x.cariSendiri(y)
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
	for _, s := range []string{`(`, `)`, `(?!`, `[a`, `a(?!b))`, `*a`, `a**`, `\2(a)`, `\`, `[b-a]`, `(?!a)\K`, `(?R)`, `(?!a)a{3,1}`, `(?&x)`, `\k<x>`, `(?!a)\x{fff}`} {
		if _, err := buatPola(s, false); err == nil {
			t.Errorf("%s harusnya ditolak", s)
		}
	}
	// Pola yang waktunya meledak dihentikan, dan yang panjang tidak menghabiskan tumpukan.
	for _, s := range []string{`^(?!z)(a+)+$`, `^(?!z)(a|a)*$`, `(?!z)(a*)*b`, `(?!z)(?:a?){30}a{30}b`, `^(?!z)(.*)(.*)(.*)(.*)(.*)(.*)x$`} {
		p, err := buatPola(s, false)
		if err != nil {
			t.Fatal(err)
		}
		mulai := time.Now()
		if m, habis := p.cariSendiri(strings.Repeat("a", 5000) + "!"); m != nil || !habis {
			t.Errorf("%s: %v %v", s, m, habis)
		}
		if x := time.Since(mulai); x > 2*time.Second {
			t.Errorf("%s memakan %v", s, x)
		}
	}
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
		if m, habis := p.cariSendiri(x.teks); habis || (m != nil) != x.cocok {
			t.Errorf("%s: %v, habis %v", x.pola, m, habis)
		}
		if n := time.Since(mulai); n > time.Second {
			t.Errorf("%s memakan %v", x.pola, n)
		}
	}
	for _, s := range []string{`(?=.*a)b`, `(?=[^&]*a)b`, `(?=[a-z]*a)b`} {
		p, err := buatPola(s, false)
		if err != nil {
			t.Fatal(err)
		}
		mulai := time.Now()
		_, habis := p.cariSendiri(strings.Repeat(panjang, 31) + "bot")
		if n := time.Since(mulai); n > 2*time.Second {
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
		p, err := uraiPola(s, false)
		if err != nil || len(s) > 200 || len(teks) > 200 {
			return
		}
		if m, _ := p.cariSendiri(teks); m != nil && (m[0] < 0 || m[1] < m[0] || m[1] > len(teks)) {
			t.Errorf("%v", m)
		}
	})
}
