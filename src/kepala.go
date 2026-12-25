package main

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"slices"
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
	a.nama = http.CanonicalHeaderKey(strings.TrimSuffix(l[0], ":"))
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

func (a *aturKepala) terapkan(h http.Header, env map[string]string) {
	if a.env != "" {
		nama, bukan := strings.CutPrefix(a.env, "!")
		if _, ada := env[nama]; ada == bukan {
			return
		}
	}
	nilai := isiKepala(a.nilai, env)
	switch lama := h[a.nama]; a.cara {
	case "set":
		h[a.nama] = []string{nilai}
	case "unset":
		delete(h, a.nama)
	case "add":
		h[a.nama] = append(slices.Clone(lama), nilai)
	case "setifempty":
		if len(lama) == 0 {
			h[a.nama] = []string{nilai}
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
		h[a.nama] = []string{nilai}
	case "edit", "edit*":
		baru := slices.Clone(lama)
		for i, s := range baru {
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
			baru[i] = hasil + s
		}
		if lama != nil {
			h[a.nama] = baru
		}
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

func (a *aturan) pasangUmur(h http.Header) {
	if a.umurNyala != ya || len(a.umur) == 0 || h.Get("Expires") != "" {
		return
	}
	jenis, _, _ := strings.Cut(strings.ToLower(h.Get("Content-Type")), ";")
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
		diubah, err := http.ParseTime(h.Get("Last-Modified"))
		if err != nil {
			return
		}
		sampai = diubah.Add(u.lama)
	}
	sisa := max(sampai.Sub(kini), 0)
	simpan := "max-age=" + strconv.Itoa(int((sisa+time.Second/2)/time.Second))
	if x := strings.Join(h["Cache-Control"], ", "); x != "" {
		simpan = x + ", " + simpan
	}
	h.Set("Cache-Control", simpan)
	h.Set("Expires", kini.Add(sisa).UTC().Format(http.TimeFormat))
}

// ---- mengirimnya ----

// penulis menerapkan aturan kepala jawaban tepat sebelum terkirim.
type penulis struct {
	http.ResponseWriter
	t     *tujuan
	sudah bool
}

func (p *penulis) WriteHeader(status int) {
	if status >= 200 && !p.sudah {
		p.sudah = true
		if p.t.status != 0 && status == http.StatusOK { // halaman ErrorDocument tetap berstatus galat
			status = p.t.status
		}
		h, a := p.Header(), p.t.aturan
		// Halaman yang dilarang PHP disimpan, misalnya yang berisi sesi, tidak boleh jadi tersimpan gara-gara aturan untuk semua berkas.
		jaga := p.t.skrip != "" && h.Get("Cache-Control") != ""
		if status < 400 {
			a.pasangUmur(h)
		}
		for i := range a.kepala {
			if x := &a.kepala[i]; x.selalu || !p.t.sendiri && (!jaga || x.nama != "Cache-Control") {
				x.terapkan(h, p.t.env)
			}
		}
	}
	p.ResponseWriter.WriteHeader(status)
}

func (p *penulis) Write(b []byte) (int, error) {
	if !p.sudah {
		p.WriteHeader(http.StatusOK)
	}
	return p.ResponseWriter.Write(b)
}

// ReadFrom membiarkan kernel mengirim berkasnya langsung dari disk.
func (p *penulis) ReadFrom(r io.Reader) (int64, error) {
	if !p.sudah {
		p.WriteHeader(http.StatusOK)
	}
	return io.Copy(p.ResponseWriter, r)
}

func (p *penulis) Unwrap() http.ResponseWriter { return p.ResponseWriter }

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
