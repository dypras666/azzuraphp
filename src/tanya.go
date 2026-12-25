package main

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// skripTanya dijalankan PHP-FPM untuk hal yang hanya diketahui PHP: versinya, bentuk sandi yang tidak ada di pustaka Go, misalnya
// bcrypt, dan nilai asli setelan PHP. Angka 2 berarti setelannya boleh diubah per folder.
const skripTanya = `<?php
if (isset($_SERVER['AZZURA_SIDIK'])) {
	echo password_verify($_SERVER['AZZURA_SANDI'], $_SERVER['AZZURA_SIDIK']) ? 'ya' : 'tidak';
	return;
}
if (isset($_SERVER['AZZURA_VERSI'])) {
	echo PHP_VERSION;
	return;
}
$semua = ini_get_all();
foreach (explode(' ', $_SERVER['AZZURA_INI'] ?? '') as $n) {
	if (($semua[$n]['access'] ?? 0) & 2) echo $n, ' ', rawurlencode((string) $semua[$n]['global_value']), "\n";
}
`

// tanya menjalankan skripTanya. Pemanggilnya sudah memegang satu tempat pekerja.
func (s *situs) tanya(r *permintaan, isi ...[2]string) (jawab string, err error) {
	c, err := s.sambungPHP(r)
	if err != nil {
		return "", err
	}
	defer func() { s.kembalikanPHP(c, c.ulang && err == nil && c.urai == c.penuh && c.isian == 0) }()
	b := c.awali(c.ulang)
	for _, x := range append([][2]string{{"SCRIPT_FILENAME", s.berkasTanya}, {"REQUEST_METHOD", "GET"}, {"REDIRECT_STATUS", "200"}}, isi...) {
		b = tambahParam(b, x[0], x[1])
	}
	if err = c.minta(b, nil, false); err != nil {
		return "", err
	}
	c.jawabanCGI = jawabanCGI{b: make([]byte, 16<<10)}
	for !c.selesai {
		if !c.muat() {
			return "", errors.New("jawabannya terlalu panjang")
		}
		if err = c.lanjut(r); err != nil {
			return "", err
		}
	}
	n := ujungKepala(c.isi())
	if n < 0 {
		return "", errors.New("jawabannya tanpa kepala")
	}
	if status, _, _ := kepalaPHP(&kepala{}, string(c.isi()[:n])); status != 200 { // pesan galat jangan dibaca sebagai jawabannya
		return "", fmt.Errorf("PHP menjawab dengan status %d", status)
	}
	return string(c.isi()[n:]), nil
}

// kirimanAman menjawab apakah sambungan yang membawa isi permintaan boleh dipakai lagi. Di PHP-FPM yang terbit sebelum 19 November
// 2026, isi yang tidak dibaca skripnya sampai habis dikira permintaan baru, sehingga pengunjung bisa menjalankan kodenya sendiri
// (CVE-2026-129289). Versinya ditanyakan sekali, saat kiriman pertama datang. Kalau gagal, ditanyakan lagi paling cepat semenit
// kemudian. Pemanggilnya sudah memegang satu tempat pekerja.
func (s *situs) kirimanAman(r *permintaan) bool {
	dulu := s.amanIsi.Load()
	if dulu != nil && (dulu.lagi.IsZero() || time.Now().Before(dulu.lagi)) {
		return dulu.aman
	}
	if runtime.GOOS != "linux" { // di sana semua sambungan memang hanya dipakai sekali
		return false
	}
	versi, err := s.tanya(r, [2]string{"AZZURA_VERSI", "1"})
	if err == errPergi || err == errSibuk {
		return false // ditanyakan lagi di kiriman berikutnya
	}
	if err != nil { // misalnya pekerjanya mati karena RAM habis, atau skripnya di luar open_basedir
		if s.amanIsi.CompareAndSwap(dulu, &amanIsi{lagi: time.Now().Add(time.Minute)}) && dulu == nil {
			s.catat(r, "versi PHP tidak bisa ditanyakan, jadi kiriman memakai sambungan baru ke PHP: %v", err)
		}
		return false
	}
	aman := versiAman(versi)
	s.amanIsi.Store(&amanIsi{aman: aman})
	return aman
}

type amanIsi struct {
	aman bool
	lagi time.Time // kapan boleh ditanyakan lagi. Kosong kalau PHP sudah menjawab
}

// bentukVersi menerima 8.3.38 dan 8.3.38-1+deb13u1, bukan versi percobaan seperti 8.6.0RC1 dan 8.6.0-dev.
var bentukVersi = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)(-\d.*)?$`)

// versiAman: versi yang tidak dikenal dianggap belum diperbaiki.
func versiAman(versi string) bool {
	m := bentukVersi.FindStringSubmatch(versi)
	if m == nil {
		return false
	}
	utama, _ := strconv.Atoi(m[1])
	seri, _ := strconv.Atoi(m[2])
	rilis, _ := strconv.Atoi(m[3])
	if sejak, ada := map[int]int{2: 36, 3: 37, 4: 28, 5: 13}[seri]; ada && utama == 8 {
		return rilis >= sejak
	}
	return utama > 8 || utama == 8 && seri > 5
}

// setelanPHP menyusun isi PHP_VALUE dari php_value dan php_flag. PHP-FPM membiarkan setelan itu menempel di pekerjanya, jadi yang
// pernah diubah satu folder dikembalikan ke nilai aslinya untuk folder lain. Pemanggilnya sudah memegang satu tempat pekerja.
func (s *situs) setelanPHP(r *permintaan, minta map[string]string) string {
	s.kunciIni.Lock()
	defer s.kunciIni.Unlock()
	if len(minta) == 0 && len(s.iniAsli) == 0 {
		return ""
	}
	var baru []string
	for n := range minta {
		if _, ada := s.iniAsli[n]; !ada {
			baru = append(baru, n)
		}
	}
	if len(baru) > 0 {
		isi, err := s.tanya(r, [2]string{"AZZURA_INI", strings.Join(baru, " ")})
		if err != nil {
			if err != errPergi {
				s.catat(r, "php_value tidak bisa dipasang: %v", err)
			}
			return ""
		}
		if s.iniAsli == nil {
			s.iniAsli = map[string]*string{}
		}
		for b := range strings.Lines(isi) {
			if n, x, ada := strings.Cut(strings.TrimSuffix(b, "\n"), " "); ada {
				if x, err := url.PathUnescape(x); err == nil {
					s.iniAsli[n] = &x
				}
			}
		}
		for _, n := range baru {
			if _, ada := s.iniAsli[n]; !ada {
				s.iniAsli[n] = nil
				s.catat(r, "setelan PHP %s tidak ada atau tidak bisa diubah dari .htaccess, jadi dilewati", n)
			}
		}
	}
	var l []string
	for n, asli := range s.iniAsli {
		if asli == nil {
			continue
		}
		x, ada := minta[n]
		if !ada {
			x = *asli
		}
		if strings.Contains(x, "'") {
			x = `"` + strings.ReplaceAll(x, `"`, `\"`) + `"`
		} else {
			x = "'" + x + "'"
		}
		l = append(l, n+"="+x+"\n")
	}
	slices.Sort(l)
	return strings.Join(l, "")
}
