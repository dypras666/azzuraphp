package main

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Nomor jenis rekaman di protokol FastCGI.
const (
	cgiMulai   = 1
	cgiSelesai = 3
	cgiParam   = 4
	cgiMasuk   = 5
	cgiKeluar  = 6
)

const maksRekaman = 65528 // isi satu rekaman, kelipatan delapan

func kepalaRekaman(jenis byte, panjang int) [8]byte {
	return [8]byte{1, jenis, 0, 1, byte(panjang >> 8), byte(panjang)}
}

// tambahRekaman memecah isi menjadi rekaman FastCGI, lalu menutupnya dengan rekaman kosong.
func tambahRekaman(b []byte, jenis byte, isi []byte) []byte {
	for {
		n := min(len(isi), maksRekaman)
		k := kepalaRekaman(jenis, n)
		b = append(append(b, k[:]...), isi[:n]...)
		if n == 0 {
			return b
		}
		isi = isi[n:]
	}
}

func panjangParam(b []byte, n int) []byte {
	if n < 128 {
		return append(b, byte(n))
	}
	return binary.BigEndian.AppendUint32(b, uint32(n)|1<<31)
}

func tambahParam(b []byte, nama, nilai string) []byte {
	b = panjangParam(panjangParam(b, len(nama)), len(nilai))
	return append(append(b, nama...), nilai...)
}

// asal adalah siapa pengunjungnya dan lewat mana ia masuk.
type asal struct{ ip, port, nama, portTuju, sini, skema string }

func asalnya(r *permintaan) asal {
	a := asal{ip: r.ip, port: r.port, nama: r.host, sini: r.sini, portTuju: r.portSini, skema: "http"}
	if strings.IndexByte(r.host, ':') >= 0 {
		if h, q, err := net.SplitHostPort(r.host); err == nil {
			a.nama, a.portTuju = h, cmp.Or(a.portTuju, q)
		}
	}
	// Kepala ini bisa dikarang pengunjung, jadi hanya dipercaya dari mesin sendiri, misalnya dari Cloudflare Tunnel.
	if x, err := netip.ParseAddr(a.ip); err == nil && x.Unmap().IsLoopback() {
		if asli, err := netip.ParseAddr(r.kepala.ambil("Cf-Connecting-Ip")); err == nil {
			a.ip, a.port = asli.Unmap().String(), ""
		}
		if strings.EqualFold(r.kepala.ambil("X-Forwarded-Proto"), "https") {
			a.skema, a.portTuju = "https", "443"
		}
	}
	return a
}

// param menyusun variabel yang dibaca PHP di $_SERVER. Yang dari .htaccess ditulis dulu, supaya tidak menimpa yang pokok.
func (s *situs) param(b []byte, r *permintaan, t *tujuan, panjang int64) []byte {
	p := func(nama, nilai string) { b = tambahParam(b, nama, nilai) }
	for nama, nilai := range t.env {
		p(nama, nilai)
	}
	if t.php != "" {
		p("PHP_VALUE", t.php)
	}
	if t.pengguna != "" {
		p("AUTH_TYPE", "Basic")
		p("REMOTE_USER", t.pengguna)
	}
	a := t.asal
	if a == nil {
		x := asalnya(r)
		a = &x
	}
	if a.sini != "" {
		p("SERVER_ADDR", a.sini)
	}
	if a.skema == "https" {
		p("HTTPS", "on")
	}
	p("GATEWAY_INTERFACE", "CGI/1.1")
	p("SERVER_SOFTWARE", namaPelayan)
	p("SERVER_PROTOCOL", r.protokol)
	p("SERVER_NAME", a.nama)
	p("SERVER_PORT", a.portTuju)
	p("REQUEST_SCHEME", a.skema)
	p("REQUEST_METHOD", r.metode)
	p("REQUEST_URI", r.uri)
	p("QUERY_STRING", t.args)
	p("DOCUMENT_ROOT", s.folder)
	p("DOCUMENT_URI", t.skrip+t.sisa)
	p("SCRIPT_NAME", t.skrip)
	p("SCRIPT_FILENAME", s.folder+t.skrip)
	if t.sisa != "" {
		p("PATH_INFO", t.sisa)
	}
	p("REMOTE_ADDR", a.ip)
	p("REMOTE_PORT", a.port)
	p("REDIRECT_STATUS", cmp.Or(t.env["REDIRECT_STATUS"], "200"))
	p("CONTENT_TYPE", r.kepala.ambil("Content-Type"))
	if panjang > 0 {
		p("CONTENT_LENGTH", strconv.FormatInt(panjang, 10))
	} else {
		p("CONTENT_LENGTH", "")
	}
	p("HTTP_HOST", r.host)
kepala:
	for i, x := range r.kepala {
		// Proxy ditolak karena dibaca sebagai HTTP_PROXY.
		if samaNama(x.nama, "Proxy") || samaNama(x.nama, "Content-Type") || samaNama(x.nama, "Content-Length") ||
			slices.ContainsFunc(r.kepala[:i], func(y barisKepala) bool { return samaNama(x.nama, y.nama) }) {
			continue
		}
		nilai := x.nilai
		for _, y := range r.kepala[i+1:] { // yang dikirim berkali-kali digabung
			if samaNama(x.nama, y.nama) {
				nilai += pisahKepala(x.nama) + y.nilai
			}
		}
		awal := len(b)
		b = append(panjangParam(panjangParam(b, len("HTTP_")+len(x.nama)), len(nilai)), "HTTP_"...)
		for i := range len(x.nama) {
			switch c := x.nama[i]; {
			case c >= 'a' && c <= 'z':
				b = append(b, c-'a'+'A')
			case c == '-':
				b = append(b, '_')
			case hurufAngka(c):
				b = append(b, c)
			default: // X_Real_IP dan X.Real.IP dibaca PHP sebagai X-Real-IP, jadi dibuang seperti di Apache
				b = b[:awal]
				continue kepala
			}
		}
		b = append(b, nilai...)
	}
	return b
}

func pisahKepala(nama string) string {
	if samaNama(nama, "Cookie") {
		return "; "
	}
	return ", "
}

// ---- sambungan ke pekerja PHP ----

// sambunganPHP dipakai bergantian untuk banyak permintaan, karena membukanya butuh lebih banyak CPU daripada meneruskan satu
// permintaan. Selama terbuka, pekerjanya hanya melayani sambungan ini.
type sambunganPHP struct {
	saluran
	jawabanCGI
	kirim []byte    // tempat menyusun permintaan
	ulang bool      // kernelnya bisa memberi tahu kapan pekerjanya siap lagi, jadi boleh dipakai berkali-kali
	sejak time.Time // mulai menganggur
}

const (
	lamaSimpan = 10 * time.Second       // sesudah ini pekerja yang menganggur dilepas, supaya bisa dihentikan PHP-FPM
	lamaSiap   = 10 * time.Millisecond  // pekerja yang baru selesai masih membereskan permintaan sebelumnya
	lamaNyala  = 100 * time.Millisecond // pekerja baru yang sedang dinyalakan PHP-FPM
)

var (
	errPergi = errors.New("pengunjungnya sudah pergi")
	errSibuk = errors.New("terlalu lama menunggu pekerja PHP")
)

// sambungPHP memilih sambungan yang pekerjanya sudah siap, atau membuka yang baru. Pemanggilnya sudah memegang satu tempat pekerja.
func (s *situs) sambungPHP(r *permintaan) (*sambunganPHP, error) {
	var sampai time.Time
	for lama := lamaSiap; ; lama = min(2*lama, lamaNyala) {
		if c := s.ambilPHP(lama); c != nil {
			return c, nil
		}
		if c, err := s.bukaSambungan(); c != nil || err != nil {
			return c, err
		}
		kini := time.Now()
		if sampai.IsZero() {
			sampai = kini.Add(maksTunggu)
		}
		if r.k.pergi() {
			return nil, errPergi
		} else if kini.After(sampai) {
			return nil, errSibuk
		}
	}
}

// ambilPHP mengambil sambungan yang pekerjanya siap. Kalau belum ada, ditunggu satu yang baru saja menjawab. nil: tidak ada.
func (s *situs) ambilPHP(lama time.Duration) *sambunganPHP {
	s.kunciPHP.Lock()
	defer s.kunciPHP.Unlock()
	for i := len(s.php) - 1; i >= 0; i-- {
		if c := s.php[i]; c.terbaca() {
			s.php = slices.Delete(s.php, i, i+1)
			if c.utuh() {
				return c
			}
			s.tutupPHP(c)
		}
	}
	n := len(s.php) - 1
	if n < 0 || lama == 0 {
		return nil
	}
	c := s.php[n]
	s.php = slices.Delete(s.php, n, n+1)
	s.kunciPHP.Unlock()
	siap := c.tungguTerbaca(lama)
	s.kunciPHP.Lock()
	if !siap { // pekerjanya masih mengerjakan hal lain setelah menjawab, jadi berikutnya pilih yang lain dulu
		s.php = slices.Insert(s.php, 0, c)
		s.jadwalkanSapu(lamaSimpan) // sapuan yang datang selama menunggu tidak melihat sambungan ini
		return nil
	}
	if !c.utuh() {
		s.tutupPHP(c)
		return nil
	}
	return c
}

// bukaSambungan membuka sambungan baru yang pasti sudah diterima satu pekerja. nil tanpa galat: semua pekerja masih sibuk.
//
// Dibuka satu per satu, karena PHP-FPM hanya menyalakan satu pekerja untuk beberapa sambungan yang datang bersamaan. Sisanya
// tersangkut menunggu pekerja yang bebas, padahal pekerja itu bisa jadi sedang ditahan sambungan yang menganggur di sini.
func (s *situs) bukaSambungan() (*sambunganPHP, error) {
	s.kunciBuka.Lock()
	defer s.kunciBuka.Unlock()
	if c := s.ambilPHP(0); c != nil { // ada yang selesai selagi menunggu giliran
		return c, nil
	}
	s.kunciPHP.Lock()
	penuh := s.bukaPHP >= cap(s.pekerja)
	if !penuh {
		s.bukaPHP++
	}
	s.kunciPHP.Unlock()
	if penuh {
		return nil, nil
	}
	c := &sambunganPHP{}
	x, err := net.Dial("unix", s.soket)
	if err == nil {
		if err = c.pasang(x); err != nil {
			_ = x.Close()
		}
	}
	if err != nil {
		s.kunciPHP.Lock()
		s.bukaPHP--
		s.kunciPHP.Unlock()
		return nil, err
	}
	if c.ulang = c.terbaca(); !c.ulang { // belum ada kiriman, jadi di Linux selalu benar
		return c, nil
	}
	k := kepalaRekaman(cgiMasuk, 0) // yang kosong dilewati PHP sebelum permintaan pertama
	if err = c.tulis(maksDiam, k[:]); err == nil && c.tungguTerbaca(lamaNyala) && c.utuh() {
		return c, nil
	}
	s.kembalikanPHP(c, false)
	return nil, err
}

// utuh: pekerjanya masih menunggu, dan tidak ada sisa jawaban dari permintaan sebelumnya.
func (c *sambunganPHP) utuh() bool {
	ada, err := c.intip()
	return !ada && err == nil
}

// tutupPHP dipanggil dengan kunciPHP terpasang.
func (s *situs) tutupPHP(c *sambunganPHP) {
	_ = c.soket.Close()
	s.bukaPHP--
}

// kembalikanPHP menyimpan sambungan untuk permintaan berikutnya. simpan salah berarti ditutup, jadi pekerjanya berhenti menyusun
// halaman yang tidak dibaca siapa pun.
func (s *situs) kembalikanPHP(c *sambunganPHP, simpan bool) {
	s.kunciPHP.Lock()
	defer s.kunciPHP.Unlock()
	if !simpan || s.bukaPHP > cap(s.pekerja) {
		s.tutupPHP(c)
		return
	}
	c.jawabanCGI, c.sejak = jawabanCGI{}, time.Now()
	s.php = append(s.php, c)
	s.jadwalkanSapu(lamaSimpan)
}

// jadwalkanSapu dipanggil dengan kunciPHP terpasang. Pengatur waktunya hanya ada selama masih ada sambungan yang disimpan.
func (s *situs) jadwalkanSapu(lama time.Duration) {
	if s.sapu == nil {
		s.sapu = time.AfterFunc(lama, func() { s.sapuPHP(lamaSimpan) })
	}
}

// sapuPHP menutup yang sudah lama menganggur.
func (s *situs) sapuPHP(lama time.Duration) {
	s.kunciPHP.Lock()
	defer s.kunciPHP.Unlock()
	kini := time.Now()
	s.php = slices.DeleteFunc(s.php, func(c *sambunganPHP) bool {
		tua := kini.Sub(c.sejak) >= lama
		if tua {
			s.tutupPHP(c)
		}
		return tua
	})
	if s.sapu = nil; len(s.php) > 0 {
		s.jadwalkanSapu(max(lamaSimpan-kini.Sub(s.php[0].sejak), time.Second))
	} else if s.bukaPHP == 0 {
		go func() { // sudah sepi, jadi memori bekas saat ramai dikembalikan ke sistem; isi sync.Pool baru dilepas di putaran kedua
			runtime.GC()
			debug.FreeOSMemory()
		}()
	}
}

// awali menyiapkan rekaman pembuka. Variabelnya ditambahkan di belakangnya.
func (c *sambunganPHP) awali(simpan bool) []byte {
	b := append(c.kirim[:0], 1, cgiMulai, 0, 1, 0, 8, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0)
	if simpan {
		b[10] = 1
	}
	return append(b, 1, cgiParam, 0, 1, 0, 0, 0, 0)
}

const awalParam = 24

var errPanjang = errors.New("alamat dan kepalanya terlalu panjang")

// minta mengirim permintaannya sekaligus, supaya pekerjanya cukup bangun sekali. Pekerja baru membaca rekaman kosong di ujungnya
// setelah permintaan ini benar-benar selesai, dan dari situ ketahuan bahwa ia siap lagi.
func (c *sambunganPHP) minta(b, isi []byte, menyusul bool) error {
	n := len(b) - awalParam
	if n > maksRekaman { // satu variabel tidak boleh terpotong di dua rekaman
		return errPanjang
	}
	b[awalParam-4], b[awalParam-3] = byte(n>>8), byte(n)
	b = tambahRekaman(b, cgiParam, nil)
	if !menyusul {
		b = tambahRekaman(b, cgiMasuk, isi)
	}
	if c.kirim = b; cap(b) > 16<<10 {
		c.kirim = nil
	}
	c.batasi(time.Now(), time.Second, 2*time.Second)
	if menyusul {
		return c.tulis(maksDiam, b)
	}
	c.titip(b)
	return nil
}

// kirimMasukan meneruskan kiriman yang ditaruh di disk.
func (c *sambunganPHP) kirimMasukan(f io.Reader) {
	b := make([]byte, 8+32<<10)
	for {
		n, err := io.ReadFull(f, b[8:])
		if n > 0 {
			k := kepalaRekaman(cgiMasuk, n)
			copy(b, k[:])
			if c.tulis(0, b[:8+n]) != nil {
				return
			}
		}
		if err != nil {
			break
		}
	}
	k := kepalaRekaman(cgiMasuk, 0)
	_ = c.tulis(0, k[:])
}

// ---- jawaban PHP ----

// jawabanCGI memisahkan isi jawaban dari rekaman pembungkusnya, langsung di tempat yang sama. Isinya selalu menyambung di
// b[awal:akhir], dan b[urai:penuh] belum diuraikan.
type jawabanCGI struct {
	b           []byte
	awal, akhir int
	urai, penuh int
	sisa, isian int // rekaman yang sedang dibaca: isi jawabannya, lalu yang dilewati
	selesai     bool
}

func (j *jawabanCGI) olah() {
	for {
		ada := j.penuh - j.urai
		switch {
		case j.sisa > 0 && ada > 0:
			n := min(j.sisa, ada)
			if j.awal == j.akhir {
				j.awal, j.akhir = j.urai, j.urai
			}
			if j.akhir < j.urai {
				copy(j.b[j.akhir:], j.b[j.urai:j.urai+n])
			}
			j.akhir, j.urai, j.sisa = j.akhir+n, j.urai+n, j.sisa-n
		case j.sisa == 0 && j.isian > 0 && ada > 0:
			n := min(j.isian, ada)
			j.urai, j.isian = j.urai+n, j.isian-n
		case j.sisa > 0 || j.isian > 0 || j.selesai || ada < 8:
			return
		default:
			k := j.b[j.urai : j.urai+8]
			panjang := int(k[4])<<8 | int(k[5])
			j.urai, j.isian = j.urai+8, int(k[6])
			if k[1] == cgiKeluar {
				j.sisa = panjang
			} else {
				j.isian += panjang
				j.selesai = k[1] == cgiSelesai
			}
		}
	}
}

func (j *jawabanCGI) isi() []byte { return j.b[j.awal:j.akhir] }

// kosongkan membuang isi yang sudah dipakai, supaya tempatnya bisa diisi lagi.
func (j *jawabanCGI) kosongkan() {
	n := copy(j.b, j.b[j.urai:j.penuh])
	j.awal, j.akhir, j.urai, j.penuh = 0, 0, 0, n
}

func (j *jawabanCGI) muat() bool { return j.akhir < len(j.b)-8 }

// lanjut menunggu lanjutan jawabannya. Yang berakhir sebelum rekaman penutup berarti pekerjanya mati di tengah jalan.
func (c *sambunganPHP) lanjut(r *permintaan) error {
	if n := c.akhir; c.urai > n { // sisa yang belum diuraikan dirapatkan ke belakang isinya
		c.penuh = n + copy(c.b[n:], c.b[c.urai:c.penuh])
		c.urai = n
	}
	for {
		n, err := c.baca(c.b[c.penuh:])
		switch {
		case err == nil:
			c.penuh += n
			c.olah()
			return nil
		case errors.Is(err, os.ErrDeadlineExceeded):
			if r.k.pergi() {
				return errPergi
			}
			c.batasi(time.Now(), time.Second, 2*time.Second)
		case err == io.EOF:
			return errors.New("pekerja PHP mati di tengah jalan")
		default:
			return err
		}
	}
}

// ujungKepala memberi panjang kepala jawaban beserta baris kosongnya. -1: belum lengkap.
func ujungKepala(b []byte) int {
	for i := 0; ; {
		n := bytes.IndexByte(b[i:], '\n')
		if n < 0 {
			return -1
		}
		if i += n + 1; n == 0 || n == 1 && b[i-2] == '\r' {
			return i
		}
	}
}

// kepalaPHP menyalin kepala jawaban PHP ke jawaban untuk pengunjung.
func kepalaPHP(h *kepala, teks string) (status int, panjang int64, langsung bool) {
	status, panjang = 200, -1
	lama := len(*h)
	for baris := range strings.Lines(teks) {
		nama, nilai, ada := strings.Cut(strings.TrimRight(baris, "\r\n"), ":")
		if !ada {
			continue
		}
		nilai = strings.Trim(nilai, " \t")
		switch {
		case samaNama(nama, "Status"):
			x, _, _ := strings.Cut(nilai, " ")
			if n, sah := angkaBulat(x); sah && n >= 200 && n <= 999 {
				status = int(n)
			}
			continue
		case samaNama(nama, "Content-Length"):
			if n, sah := angkaBulat(nilai); sah {
				panjang = n
			}
			continue
		case samaNama(nama, "X-Accel-Buffering"):
			langsung = langsung || nilai == "no"
			continue
		case samaNama(nama, "Connection"), samaNama(nama, "Keep-Alive"), samaNama(nama, "Transfer-Encoding"), samaNama(nama, "Upgrade"), samaNama(nama, "Trailer"):
			continue
		case samaNama(nama, "Content-Type"):
			langsung = langsung || strings.HasPrefix(nilai, "text/event-stream")
		}
		if lama > 0 && !samaNama(nama, "Set-Cookie") {
			n := len(*h)
			awal := (*h)[:lama:lama]
			awal.buang(nama)
			if len(awal) < lama {
				*h = append((*h)[:len(awal)], (*h)[lama:n]...)
				lama = len(awal)
			}
		}
		h.tambah(nama, nilai)
	}
	return status, panjang, langsung
}

// teruskan mengirim jawaban PHP ke pengunjung. mulai: kepala jawabannya sudah terkirim.
func (c *sambunganPHP) teruskan(j *jawaban, r *permintaan) (mulai bool, err error) {
	n := -1
	for n < 0 {
		switch {
		case c.selesai:
			return false, errors.New("jawabannya kosong")
		case !c.muat():
			return false, errors.New("kepala jawabannya terlalu panjang")
		}
		if err = c.lanjut(r); err != nil {
			return false, err
		}
		n = ujungKepala(c.isi())
	}
	lama := len(j.kepala)
	status, panjang, langsung := kepalaPHP(&j.kepala, string(c.isi()[:n]))
	c.awal += n
	for {
		for err == nil && !c.selesai && c.muat() && (!langsung || mulai && c.awal == c.akhir) {
			err = c.lanjut(r)
		}
		if err != nil && !mulai {
			j.kepala = j.kepala[:min(lama, len(j.kepala))]
			return false, err
		}
		habis := err == nil && c.selesai
		if habis && !mulai && panjang < 0 && r.metode != "HEAD" {
			panjang = int64(len(c.isi())) // jawabannya sudah lengkap, jadi panjangnya diketahui
		}
		if j.kirim(status, panjang, c.isi(), habis) != nil {
			return true, errPergi
		}
		if mulai = true; err != nil || habis || j.kosong {
			return true, err
		}
		c.kosongkan()
	}
}
