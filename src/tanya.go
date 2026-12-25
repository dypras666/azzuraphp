package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// skripTanya dijalankan PHP-FPM untuk hal yang hanya diketahui PHP: bentuk sandi yang tidak ada di pustaka Go, misalnya bcrypt, dan
// nilai asli setelan PHP. Angka 2 berarti setelannya boleh diubah per folder.
const skripTanya = `<?php
if (isset($_SERVER['AZZURA_SIDIK'])) {
	echo password_verify($_SERVER['AZZURA_SANDI'], $_SERVER['AZZURA_SIDIK']) ? 'ya' : 'tidak';
	return;
}
$semua = ini_get_all();
foreach (explode(' ', $_SERVER['AZZURA_INI'] ?? '') as $n) {
	if (($semua[$n]['access'] ?? 0) & 2) echo $n, ' ', rawurlencode((string) $semua[$n]['global_value']), "\n";
}
`

// tanya menjalankan skripTanya. Pemanggilnya sudah memegang satu tempat pekerja.
func (s *situs) tanya(ctx context.Context, isi ...[2]string) (string, error) {
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", s.soket)
	if err != nil {
		return "", err
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { _ = c.Close() })()
	var kirim bytes.Buffer
	k := kepalaRekaman(cgiMulai, 8)
	kirim.Write(append(k[:], 0, 1, 0, 0, 0, 0, 0, 0))
	var b []byte
	for _, x := range append([][2]string{{"SCRIPT_FILENAME", s.berkasTanya}, {"REQUEST_METHOD", "GET"}, {"REDIRECT_STATUS", "200"}}, isi...) {
		b = tambahParam(b, x[0], x[1])
	}
	tulisRekaman(&kirim, cgiParam, b)
	tulisRekaman(&kirim, cgiMasuk, nil)
	if _, err := kirim.WriteTo(c); err != nil {
		return "", err
	}
	jawab, err := io.ReadAll(io.LimitReader(&jawabanCGI{r: bufio.NewReader(c)}, 64<<10))
	_, teks, _ := strings.Cut(string(jawab), "\r\n\r\n")
	return teks, err
}

// setelanPHP menyusun isi PHP_VALUE dari php_value dan php_flag. PHP-FPM membiarkan setelan itu menempel di pekerjanya, jadi yang
// pernah diubah satu folder dikembalikan ke nilai aslinya untuk folder lain. Pemanggilnya sudah memegang satu tempat pekerja.
func (s *situs) setelanPHP(r *http.Request, minta map[string]string) string {
	s.kunciIni.Lock()
	defer s.kunciIni.Unlock()
	var baru []string
	for n := range minta {
		if _, ada := s.iniAsli[n]; !ada {
			baru = append(baru, n)
		}
	}
	if len(baru) > 0 {
		isi, err := s.tanya(r.Context(), [2]string{"AZZURA_INI", strings.Join(baru, " ")})
		if err != nil {
			if r.Context().Err() == nil { // pengunjungnya masih menunggu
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
