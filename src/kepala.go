package main

import (
	"cmp"
	"errors"
	"fmt"
	"mime"
	"path"
	"strconv"
	"strings"
	"time"
)

// aturKepala adalah satu perintah Header atau RequestHeader.
type aturKepala struct {
	selalu bool   // always: juga untuk halaman galat
	cara   string // set, unset, append, dan seterusnya
	nama   string
	nilai  string
	pola   *pola  // untuk edit
	env    string // hanya kalau variabel ini ada, atau tidak ada kalau diawali "!"
}

// bacaKepala mengembalikan cara kosong untuk bentuk yang belum didukung.
func bacaKepala(l []string) (a aturKepala, err error) {
	if x := strings.ToLower(l[0]); x == "always" || x == "onsuccess" {
		a.selalu, l = x == "always", l[1:]
	}
	if len(l) > 0 {
		a.cara, l = strings.ToLower(l[0]), l[1:]
	}
	butuh := map[string]int{"set": 2, "append": 2, "merge": 2, "add": 2, "setifempty": 2, "unset": 1, "edit": 3, "edit*": 3}[a.cara]
	switch {
	case a.cara == "note" || a.cara == "echo":
		return aturKepala{}, nil
	case butuh == 0:
		return a, fmt.Errorf("Header %s tidak dikenal", a.cara)
	case len(l) < butuh:
		return a, fmt.Errorf("isi Header %s kurang", a.cara)
	}
	a.nama = strings.TrimSuffix(l[0], ":")
	switch butuh {
	case 2:
		a.nilai = l[1]
	case 3:
		if a.pola, err = buatPola(l[1], false); err != nil {
			return a, err
		}
		a.nilai = l[2]
	}
	for _, x := range l[butuh:] {
		if env, ada := strings.CutPrefix(x, "env="); ada {
			a.env = env
		} else if x != "early" {
			return aturKepala{}, nil
		}
	}
	return a, nil
}

func (a *aturKepala) terapkan(h *kepala, env map[string]string) {
	if a.env != "" {
		nama, bukan := strings.CutPrefix(a.env, "!")
		if _, ada := env[nama]; ada == bukan {
			return
		}
	}
	nilai := isiKepala(a.nilai, env)
	switch lama := h.semua(a.nama); a.cara {
	case "set":
		h.pasang(a.nama, nilai)
	case "unset":
		h.buang(a.nama)
	case "add":
		h.tambah(a.nama, nilai)
	case "setifempty":
		if len(lama) == 0 {
			h.tambah(a.nama, nilai)
		}
	case "append", "merge":
		semua := strings.Join(lama, ", ")
		if a.cara == "merge" {
			for x := range strings.SplitSeq(semua, ",") {
				if strings.TrimSpace(x) == nilai {
					return
				}
			}
		}
		if semua != "" {
			nilai = semua + ", " + nilai
		}
		h.pasang(a.nama, nilai)
	case "edit", "edit*":
		for i, s := range lama {
			hasil := ""
			for {
				m := a.pola.cari(s)
				if m == nil {
					break
				}
				hasil += s[:m[0]] + isiRujukan(nilai, tangkapan{s, m})
				if s = s[m[1]:]; a.cara == "edit" || m[0] == m[1] {
					break
				}
			}
			lama[i] = hasil + s
		}
		h.pasang(a.nama, lama...)
	}
}

// isiKepala mengganti %{NAMA}e dengan isi variabelnya.
func isiKepala(s string, env map[string]string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '%' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case '%':
			b.WriteByte('%')
		case 't':
			fmt.Fprintf(&b, "t=%d", time.Now().UnixMicro())
		case '{':
			nama, sisa, ada := strings.Cut(s[i+1:], "}")
			if !ada || sisa == "" {
				b.WriteString(s[i-1:])
				return b.String()
			}
			nilai, ada := env[nama]
			if !ada || sisa[0] != 'e' {
				nilai = "(null)"
			}
			b.WriteString(nilai)
			i += len(nama) + 2
		default:
			b.WriteString(s[i-1 : i+1])
		}
	}
	return b.String()
}

// ---- umur simpanan di peramban ----

type umur struct {
	ubah bool // dihitung sejak berkasnya diubah, bukan sejak dibuka
	lama time.Duration
}

// bacaUmur membaca "access plus 1 month 2 days", dan bentuk pendeknya seperti A2592000.
func bacaUmur(s string) (u umur, err error) {
	l := strings.Fields(strings.ToLower(s))
	if len(l) == 0 {
		return u, errors.New("umurnya kosong")
	}
	if n, e := strconv.Atoi(l[0][1:]); e == nil && len(l) == 1 && (l[0][0] == 'a' || l[0][0] == 'm') {
		return umur{l[0][0] == 'm', time.Duration(n) * time.Second}, nil
	}
	switch l[0] {
	case "access", "now":
	case "modification":
		u.ubah = true
	default:
		return u, fmt.Errorf("umur %q salah", s)
	}
	if l = l[1:]; len(l) > 0 && l[0] == "plus" {
		l = l[1:]
	}
	for ; len(l) >= 2; l = l[2:] {
		n, e := strconv.Atoi(l[0])
		satuan := 0
		for awalan, detik := range map[string]int{"y": 365 * 86400, "mo": 30 * 86400, "w": 7 * 86400, "d": 86400, "h": 3600, "mi": 60, "s": 1} {
			if strings.HasPrefix(l[1], awalan) {
				satuan = detik
			}
		}
		if e != nil || satuan == 0 {
			break
		}
		u.lama += time.Duration(n*satuan) * time.Second
	}
	if len(l) > 0 {
		return u, fmt.Errorf("umur %q salah", s)
	}
	return u, nil
}

func (a *aturan) pasangUmur(h *kepala, t *tujuan) {
	if a.umurNyala != ya || len(a.umur) == 0 || h.ambil("Expires") != "" {
		return
	}
	jenis, _, _ := strings.Cut(strings.ToLower(cmp.Or(h.ambil("Content-Type"), t.jenisIsi)), ";")
	jenis = strings.TrimSpace(jenis)
	u, ada := a.umur[jenis]
	if !ada {
		u, ada = a.umur[path.Dir(jenis)+"/*"]
	}
	if !ada {
		if u, ada = a.umur[""]; !ada {
			return
		}
	}
	kini := time.Now()
	sampai := kini.Add(u.lama)
	if u.ubah {
		diubah := t.ubah
		if x, err := bacaWaktu(h.ambil("Last-Modified")); err == nil {
			diubah = x
		} else if diubah.IsZero() {
			return
		}
		sampai = diubah.Add(u.lama)
	}
	sisa := max(sampai.Sub(kini), 0)
	simpan := "max-age=" + strconv.Itoa(int((sisa+time.Second/2)/time.Second))
	if x := strings.Join(h.semua("Cache-Control"), ", "); x != "" {
		simpan = x + ", " + simpan
	}
	h.pasang("Cache-Control", simpan)
	h.pasang("Expires", kini.Add(sisa).UTC().Format(bentukWaktu))
}

// sesuaikan menerapkan aturan kepala jawaban tepat sebelum terkirim, dan memberi status yang dikirim.
func (t *tujuan) sesuaikan(h *kepala, status int) int {
	if t.status != 0 && status == 200 { // halaman ErrorDocument tetap berstatus galat
		status = t.status
	}
	// Halaman yang dilarang PHP disimpan, misalnya yang berisi sesi, tidak boleh jadi tersimpan gara-gara aturan untuk semua berkas.
	jaga := t.skrip != "" && h.ambil("Cache-Control") != ""
	if status < 400 {
		t.aturan.pasangUmur(h, t)
	}
	for i := range t.aturan.kepala {
		if x := &t.aturan.kepala[i]; x.selalu || !t.sendiri && (!jaga || !samaNama(x.nama, "Cache-Control")) {
			x.terapkan(h, t.env)
		}
	}
	return status
}

// ---- jenis isinya ----

// jenisTambahan melengkapi daftar bawaan Go, karena Debian minimal tidak punya /etc/mime.types.
var jenisTambahan = map[string]string{".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8", ".ico": "image/x-icon", ".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf",
	".txt": "text/plain; charset=utf-8", ".csv": "text/csv; charset=utf-8", ".map": "application/json", ".webmanifest": "application/manifest+json",
	".mp3": "audio/mpeg", ".ogg": "audio/ogg", ".mp4": "video/mp4", ".webm": "video/webm", ".zip": "application/zip"}

// jenisBerkas menentukan Content-Type dari akhiran namanya. bungkus terisi untuk berkas yang sudah dimampatkan, misalnya gzip.
func (a *aturan) jenisBerkas(nama string) (jenis, bungkus string) {
	x := strings.ToLower(path.Ext(nama))
	if bungkus = a.bungkus[x]; bungkus != "" && a.jenis[x] == "" {
		x = strings.ToLower(path.Ext(nama[:len(nama)-len(x)]))
	}
	for _, y := range []string{a.paksa, a.jenis[x], jenisTambahan[x], mime.TypeByExtension(x)} {
		if jenis = y; y != "" && y != "none" {
			break
		}
	}
	if jenis == "" {
		jenis = "application/octet-stream" // tidak ditebak dari isinya, supaya unggahan pengunjung tidak dibaca sebagai HTML
	}
	polos, _, adaHuruf := strings.Cut(jenis, ";")
	huruf := a.huruf[x]
	if huruf == "" && (polos == "text/html" || polos == "text/plain") && (!adaHuruf || a.jenis[x] == "") {
		switch huruf = a.hurufBawaan; strings.ToLower(huruf) {
		case "on":
			huruf = "iso-8859-1"
		case "off":
			huruf = ""
		}
	}
	if huruf != "" {
		jenis = polos + "; charset=" + huruf
	}
	return jenis, bungkus
}
