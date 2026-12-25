package main

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"os"
	"strings"
)

// masuk memeriksa sandi folder yang diminta AuthType Basic. 0: sandinya benar.
func (p *putaran) masuk() int {
	a := p.at
	if !strings.EqualFold(a.caraMasuk, "basic") || a.berkasMasuk == "" {
		p.s.catat(p.r, ".htaccess meminta sandi, tetapi hanya AuthType Basic dengan AuthUserFile yang didukung")
		return 403
	}
	nama, sandi, ada := p.r.sandi()
	if !ada || nama == "" {
		return 401
	}
	isi, err := os.ReadFile(a.berkasMasuk)
	if err != nil {
		p.s.catat(p.r, "AuthUserFile %s tidak bisa dibaca", a.berkasMasuk)
		return 401
	}
	for b := range strings.Lines(string(isi)) {
		if n, sidik, ada := strings.Cut(strings.TrimSpace(b), ":"); ada && n == nama {
			sidik, _, _ = strings.Cut(sidik, ":")
			switch cocok, err := p.s.sandiCocok(p.r, sandi, sidik); {
			case err != nil: // bukan salah sandinya
				if err != errPergi {
					p.s.catat(p.r, "sandinya belum bisa diperiksa: %v", err)
				}
				return 503
			case !cocok:
				return 401
			}
			p.pengguna = nama
			return 0
		}
	}
	return 401
}

// sandi membaca nama dan sandi yang dikirim peramban.
func (r *permintaan) sandi() (nama, sandi string, ada bool) {
	cara, isi, _ := strings.Cut(r.kepala.ambil("Authorization"), " ")
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(isi))
	if !strings.EqualFold(cara, "Basic") || err != nil {
		return "", "", false
	}
	return strings.Cut(string(b), ":")
}

const maksIngat = 1000

// sandiCocok mengenal semua bentuk yang dibuat htpasswd. Yang benar diingat, karena bcrypt sengaja dibuat lambat dan peramban
// mengirim sandinya di setiap permintaan.
func (s *situs) sandiCocok(r *permintaan, sandi, sidik string) (benar bool, err error) {
	kunci := sha256.Sum256([]byte(sidik + "\x00" + sandi))
	s.kunci.Lock()
	ingat := s.sandiBenar[kunci]
	s.kunci.Unlock()
	if ingat {
		return true, nil
	}
	if x, ada := strings.CutPrefix(sidik, "{SHA}"); ada {
		h := sha1.Sum([]byte(sandi))
		benar = subtle.ConstantTimeCompare([]byte(x), []byte(base64.StdEncoding.EncodeToString(h[:]))) == 1
	} else if l := strings.Split(sidik, "$"); len(l) == 4 && l[1] == "apr1" {
		benar = subtle.ConstantTimeCompare([]byte(l[3]), []byte(md5Apache(sandi, l[2]))) == 1
	} else if sidik != "" {
		if err = s.tunggu(r.k); err != nil {
			return false, err
		}
		isi, err := s.tanya(r, [2]string{"AZZURA_SANDI", sandi}, [2]string{"AZZURA_SIDIK", sidik})
		s.lepas()
		if err != nil {
			return false, err
		}
		benar = isi == "ya"
	}
	if benar {
		s.kunci.Lock()
		if s.sandiBenar == nil || len(s.sandiBenar) >= maksIngat {
			s.sandiBenar = map[[32]byte]bool{}
		}
		s.sandiBenar[kunci] = true
		s.kunci.Unlock()
	}
	return benar, nil
}

// md5Apache menghitung sidik $apr1$, bentuk bawaan htpasswd.
func md5Apache(sandi, garam string) string {
	b := md5.Sum([]byte(sandi + garam + sandi))
	isi := []byte(sandi + "$apr1$" + garam)
	for i := len(sandi); i > 0; i -= 16 {
		isi = append(isi, b[:min(i, 16)]...)
	}
	for i := len(sandi); i > 0; i >>= 1 {
		if i&1 != 0 {
			isi = append(isi, 0)
		} else {
			isi = append(isi, sandi[0])
		}
	}
	h := md5.Sum(isi)
	for i := range 1000 {
		isi = isi[:0]
		if i&1 != 0 {
			isi = append(isi, sandi...)
		} else {
			isi = append(isi, h[:]...)
		}
		if i%3 != 0 {
			isi = append(isi, garam...)
		}
		if i%7 != 0 {
			isi = append(isi, sandi...)
		}
		if i&1 != 0 {
			isi = append(isi, h[:]...)
		} else {
			isi = append(isi, sandi...)
		}
		h = md5.Sum(isi)
	}
	const huruf = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	var hasil strings.Builder
	for _, x := range [][4]int{{0, 6, 12, 4}, {1, 7, 13, 4}, {2, 8, 14, 4}, {3, 9, 15, 4}, {4, 10, 5, 4}, {-1, -1, 11, 2}} {
		n := 0
		for _, i := range x[:3] {
			if n <<= 8; i >= 0 {
				n |= int(h[i])
			}
		}
		for range x[3] {
			hasil.WriteByte(huruf[n&63])
			n >>= 6
		}
	}
	return hasil.String()
}
