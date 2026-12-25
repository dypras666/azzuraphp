package main

import (
	"bytes"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	lamaMenganggur = 2 * time.Minute // Cloudflare Tunnel menyimpan sambungan selama 90 detik
	lamaKepala     = 15 * time.Second
	lajuKiriman    = 16 << 10    // tiap byte sebanyak ini menambah lamaKiriman satu detik, supaya yang besar tetap sampai
	maksDiam       = time.Minute // pengunjung yang berhenti mengirim kirimannya, atau berhenti membaca jawabannya
	maksDibuang    = 256 << 10   // kiriman yang tidak dipakai, supaya sambungannya masih bisa dipakai lagi
)

var lamaKiriman = 10 * time.Minute // untuk satu kiriman. Dipendekkan saat uji

// pelayan menerima sambungan pengunjung. Tiap sambungan diurus satu goroutine sampai ditutup.
type pelayan struct {
	s     *situs
	pintu net.Listener
	henti atomic.Bool
	kunci sync.Mutex
	semua map[*sambungan]struct{}
	maks  int // sambungan yang terbuka bersamaan. Nol: tanpa batas
}

func buatPelayan(s *situs, pintu net.Listener) *pelayan {
	return &pelayan{s: s, pintu: pintu, semua: map[*sambungan]struct{}{}}
}

func (p *pelayan) layani() error {
	tunda := time.Duration(0)
	for {
		c, err := p.pintu.Accept()
		if err != nil {
			if p.henti.Load() {
				return nil
			}
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			tunda = min(max(2*tunda, 5*time.Millisecond), time.Second) // biasanya karena berkas yang terbuka sudah terlalu banyak
			time.Sleep(tunda)
			continue
		}
		tunda = 0
		if x, ok := c.(*net.TCPConn); ok {
			_ = x.SetWriteBuffer(256 << 10) // kernel menampung jawaban untuk pengunjung yang lambat, jadi pekerja PHP cepat bebas lagi
		}
		k := &sambungan{p: p, b: make([]byte, 4<<10)}
		if err := k.pasang(c); err != nil {
			_ = c.Close()
			continue
		}
		k.r.k, k.j.k, k.j.r = k, k, &k.r
		k.r.ip, k.r.port, _ = net.SplitHostPort(c.RemoteAddr().String())
		k.r.sini, k.r.portSini, _ = net.SplitHostPort(c.LocalAddr().String())
		p.daftarkan(k)
		go k.jalan()
	}
}

// daftarkan mencatat sambungan baru. Kalau sudah penuh, beberapa yang sedang menganggur diputus, dan peramban membukanya lagi saat
// perlu. Kalau semuanya sedang dipakai, yang baru menunggu di kernel, supaya satu mesin tidak bisa menghabiskan RAM.
func (p *pelayan) daftarkan(k *sambungan) {
	for ; ; time.Sleep(5 * time.Millisecond) {
		p.kunci.Lock()
		if p.maks == 0 || len(p.semua) < p.maks {
			p.semua[k] = struct{}{}
			p.kunci.Unlock()
			return
		}
		n := 0
		for x := range p.semua {
			if n < 16 && x.diam.Load() {
				_ = x.soket.SetReadDeadline(time.Unix(1, 0))
				n++
			}
		}
		p.kunci.Unlock()
	}
}

// hentikan menunggu permintaan yang sedang dikerjakan, paling lama selama lama. Yang menganggur langsung ditutup.
func (p *pelayan) hentikan(lama time.Duration) {
	p.henti.Store(true)
	_ = p.pintu.Close()
	for sampai := time.Now().Add(lama); time.Now().Before(sampai); time.Sleep(20 * time.Millisecond) {
		p.kunci.Lock()
		for k := range p.semua {
			if k.diam.Load() {
				_ = k.soket.SetReadDeadline(time.Unix(1, 0))
			}
		}
		n := len(p.semua)
		p.kunci.Unlock()
		if n == 0 {
			return
		}
	}
}

// sambungan adalah satu pengunjung yang tersambung. Isinya hanya disentuh goroutine miliknya, kecuali diam.
type sambungan struct {
	saluran
	p           *pelayan
	b           []byte // b[awal:akhir] sudah diterima tetapi belum dipakai
	awal, akhir int
	r           permintaan
	j           jawaban
	diam        atomic.Bool // menunggu permintaan berikutnya
	jam         *time.Timer // dipakai selama antre

	potong potongan  // untuk kiriman berpotongan
	sisa   int64     // kiriman, atau potongannya, yang belum dibaca
	sampai time.Time // batas waktu untuk seluruh kirimannya. Kosong: belum mulai dibaca
}

func (k *sambungan) jalan() {
	defer func() {
		if x := recover(); x != nil { // satu permintaan yang aneh tidak boleh mematikan seluruh situs
			log.Printf("azzuraphp: galat di dalam program: %v\n%s", x, debug.Stack())
		}
		_ = k.soket.Close()
		k.p.kunci.Lock()
		delete(k.p.semua, k)
		k.p.kunci.Unlock()
	}()
	for k.terima() {
		k.j.siapkan()
		k.p.s.jawab(&k.j, &k.r)
		if k.j.putus {
			if !k.pergi() { // PHP-nya yang mati di tengah jawaban
				k.tutupPelan()
			}
			return
		}
		if !k.habiskan() {
			if k.awal < k.akhir || !k.utuh() {
				k.tutupPelan()
			}
			return
		}
	}
}

// terima menunggu satu permintaan. salah: sambungannya harus ditutup.
func (k *sambungan) terima() bool {
	if k.awal == k.akhir {
		if k.awal, k.akhir = 0, 0; len(k.b) > 4<<10 {
			k.b = make([]byte, 4<<10)
		}
	}
	baris := k.awal // awal baris yang sedang dicari ujungnya
	sebagian := false
	for {
		for {
			i := bytes.IndexByte(k.b[baris:k.akhir], '\n')
			if i < 0 {
				break
			}
			if i == 0 || k.b[baris+i-1] != '\r' {
				return k.tolak(400)
			}
			if i > 1 {
				baris += i + 1
				continue
			}
			if baris == k.awal { // baris kosong sebelum permintaannya dilewati
				baris += 2
				k.awal = baris
				continue
			}
			teks := string(k.b[k.awal:baris])
			k.awal = baris + 2
			if status := k.r.urai(teks); status != 0 {
				return k.tolak(status)
			}
			k.potong, k.sisa, k.sampai = 0, k.r.panjang, time.Time{}
			if k.r.panjang < 0 {
				k.potong, k.sisa = sebelumPotongan, 0
			}
			return true
		}
		if k.awal > 0 {
			copy(k.b, k.b[k.awal:k.akhir])
			baris, k.awal, k.akhir = baris-k.awal, 0, k.akhir-k.awal
		}
		if k.akhir == len(k.b) {
			if len(k.b) >= maksKepala {
				return k.tolak(431)
			}
			k.b = append(k.b, make([]byte, len(k.b))...)
		}
		if k.akhir == 0 {
			sebagian = false
			k.diam.Store(true)
			k.batasi(time.Now(), lamaMenganggur-10*time.Second, lamaMenganggur)
			if k.p.henti.Load() {
				return false
			}
		} else if !sebagian { // kepala permintaan hampir selalu datang sekaligus
			sebagian, k.batas = true, time.Now().Add(lamaKepala)
			_ = k.soket.SetReadDeadline(k.batas)
		}
		n, err := k.baca(k.b[k.akhir:])
		k.diam.Store(false)
		if err != nil {
			return sebagian && errors.Is(err, os.ErrDeadlineExceeded) && k.tolak(408)
		}
		k.akhir += n
	}
}

// tolak menjawab permintaan yang tidak bisa dibaca. Sesudahnya tidak jelas lagi di mana permintaan berikutnya mulai.
func (k *sambungan) tolak(status int) bool {
	k.r = permintaan{metode: "GET", protokol: "HTTP/1.1", tutup: true, k: k}
	k.j.siapkan()
	k.j.pesan(status, strconv.Itoa(status)+" "+namaStatus(status))
	k.tutupPelan()
	return false
}

// pergi menjawab apakah pengunjungnya sudah memutus sambungan.
func (k *sambungan) pergi() bool {
	if k == nil {
		return false
	}
	_, err := k.intip()
	return err != nil
}

// tutupPelan membiarkan jawaban terakhir sampai dulu. Kernel membuang jawaban yang belum dibaca pengunjung kalau soketnya ditutup
// selagi masih ada kirimannya yang belum diambil.
func (k *sambungan) tutupPelan() {
	x, ok := k.soket.(*net.TCPConn)
	if !ok || x.CloseWrite() != nil {
		return
	}
	_ = k.soket.SetReadDeadline(time.Now().Add(2 * time.Second))
	for n := 0; n < 1<<20; {
		m, err := k.baca(k.b)
		if n += m; err != nil {
			return
		}
	}
}

// ---- kiriman ----

type potongan int8

const (
	tanpaPotongan potongan = iota
	sebelumPotongan
	didalamPotongan
	habisPotongan
)

var errKiriman = errors.New("susunannya salah")

// Read membaca kiriman satu permintaan. io.EOF: sudah lengkap.
func (k *sambungan) Read(b []byte) (int, error) {
	for k.sisa == 0 {
		if k.potong == tanpaPotongan || k.potong == habisPotongan {
			return 0, io.EOF
		}
		if err := k.potonganBerikutnya(); err != nil {
			return 0, err
		}
	}
	b = b[:min(int64(len(b)), k.sisa)]
	n := copy(b, k.b[k.awal:k.akhir])
	k.awal += n
	var err error
	if n == 0 {
		n, err = k.bacaKiriman(b)
	}
	k.sisa -= int64(n)
	return n, err
}

func (k *sambungan) bacaKiriman(b []byte) (int, error) {
	kini := time.Now()
	if k.sampai.IsZero() {
		k.sampai, k.batas = kini.Add(lamaKiriman), time.Time{}
	} else if kini.After(k.sampai) {
		return 0, os.ErrDeadlineExceeded
	}
	k.batasi(kini, maksDiam-10*time.Second, maksDiam)
	if k.r.izin {
		k.r.izin = false
		if err := k.tulis(maksDiam, []byte("HTTP/1.1 100 Continue\r\n\r\n")); err != nil {
			return 0, err
		}
	}
	n, err := k.baca(b)
	k.sampai = k.sampai.Add(time.Duration(n) * time.Second / lajuKiriman)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

// potonganBerikutnya membaca baris ukuran potongan berikutnya. Isi sesudah potongan terakhir dibuang.
func (k *sambungan) potonganBerikutnya() error {
	if k.potong == didalamPotongan {
		if b, err := k.baris(); err != nil || b != "" {
			return errKiriman
		}
	}
	b, err := k.baris()
	if err != nil {
		return err
	}
	b, _, _ = strings.Cut(b, ";")
	b = strings.TrimRight(b, " \t")
	n, err := strconv.ParseUint(b, 16, 63)
	if err != nil || len(b) > 15 {
		return errKiriman
	}
	if k.potong, k.sisa = didalamPotongan, int64(n); n > 0 {
		return nil
	}
	for range maksBaris {
		if b, err = k.baris(); err != nil {
			return err
		}
		if b == "" {
			k.potong = habisPotongan
			return nil
		}
	}
	return errKiriman
}

// baris membaca satu baris berakhiran CRLF, paling panjang sebesar tempatnya.
func (k *sambungan) baris() (string, error) {
	for cari := k.awal; ; {
		if i := bytes.IndexByte(k.b[cari:k.akhir], '\n'); i >= 0 {
			b, ada := bytes.CutSuffix(k.b[k.awal:cari+i], []byte("\r"))
			if k.awal = cari + i + 1; !ada || !bersih(string(b)) {
				return "", errKiriman
			}
			return string(b), nil
		}
		copy(k.b, k.b[k.awal:k.akhir])
		k.awal, k.akhir = 0, k.akhir-k.awal
		if cari = k.akhir; cari == len(k.b) {
			return "", errKiriman
		}
		n, err := k.bacaKiriman(k.b[k.akhir:])
		if err != nil {
			return "", err
		}
		k.akhir += n
	}
}

// utuh: semua kirimannya sudah diambil.
func (k *sambungan) utuh() bool {
	return k.sisa == 0 && (k.potong == tanpaPotongan || k.potong == habisPotongan)
}

// habiskan membuang sisa kiriman yang tidak dipakai. salah: sambungannya tidak bisa dipakai untuk permintaan berikutnya.
func (k *sambungan) habiskan() bool {
	if k.r.tutup || k.p.henti.Load() {
		return false
	}
	if k.utuh() {
		return true
	}
	alir := kolamAlir.Get().(*[32 << 10]byte)
	defer kolamAlir.Put(alir)
	for n := 0; n <= maksDibuang; {
		m, err := k.Read(alir[:])
		if n += m; err != nil {
			return err == io.EOF
		}
	}
	return false
}

// ---- jawaban ----

// jawaban mengirim satu jawaban: kepala bersama potongan pertama isinya, lalu sisanya kalau ada.
type jawaban struct {
	k      *sambungan
	r      *permintaan
	kepala kepala
	t      *tujuan // aturan .htaccess untuk kepalanya
	sudah  bool    // kepalanya sudah terkirim
	putus  bool    // jawabannya terpotong, jadi sambungannya harus diputus
	kosong bool    // tanpa isi, misalnya untuk HEAD
	potong bool    // panjangnya tidak diketahui, jadi dikirim berpotongan
	sisa   int64   // yang masih harus dikirim menurut Content-Length. -1: tidak disebut
	b      []byte
}

func (j *jawaban) siapkan() {
	*j = jawaban{k: j.k, r: j.r, kepala: j.kepala[:0], b: j.b[:0]}
}

// kirim mengirim sepotong isi. status dan panjang hanya dipakai yang pertama. panjang -1 berarti belum diketahui.
func (j *jawaban) kirim(status int, panjang int64, isi []byte, habis bool) error {
	awal := []byte(nil)
	if !j.sudah {
		j.susun(status, panjang)
		awal = j.b
	}
	if j.kosong {
		isi = nil
	}
	if j.sisa >= 0 {
		if int64(len(isi)) > j.sisa { // PHP menulis lebih banyak daripada yang disebutnya
			isi, habis, j.r.tutup = isi[:j.sisa], true, true
		}
		j.sisa -= int64(len(isi))
	}
	var err error
	switch {
	case !j.potong:
		if len(awal)+len(isi) > 0 {
			err = j.k.tulis(maksDiam, awal, isi)
		}
	default:
		ujung := ""
		if len(isi) > 0 {
			awal = append(strconv.AppendInt(awal, int64(len(isi)), 16), "\r\n"...)
			ujung = "\r\n"
		}
		if habis {
			ujung += "0\r\n\r\n"
		}
		if len(awal)+len(ujung) > 0 {
			err = j.k.tulis(maksDiam, awal, isi, []byte(ujung))
		}
	}
	if err != nil || habis && j.sisa > 0 && !j.kosong {
		j.putus = true
	}
	return err
}

// susun menyiapkan baris status dan kepalanya di j.b.
func (j *jawaban) susun(status int, panjang int64) {
	if j.t != nil && status >= 200 {
		status = j.t.sesuaikan(&j.kepala, status)
	}
	j.sudah = true
	tanpaIsi := status == 204 || status == 304
	j.kosong = tanpaIsi || j.r.metode == "HEAD"
	b, lama := j.b[:0], j.r.protokol == "HTTP/1.0"
	if lama {
		b = append(b, "HTTP/1.0 "...)
	} else {
		b = append(b, "HTTP/1.1 "...)
	}
	b = append(strconv.AppendInt(b, int64(status), 10), ' ')
	b = append(append(b, namaStatus(status)...), "\r\n"...)
	tanggal := false
	for _, x := range j.kepala {
		if !namaSah(x.nama) {
			continue
		}
		tanggal = tanggal || samaNama(x.nama, "Date")
		b = append(append(append(b, x.nama...), ": "...), x.nilai...)
		if !bersih(x.nilai) { // baris baru di dalam isinya bisa dipakai menyelipkan kepala lain
			for i := len(b) - len(x.nilai); i < len(b); i++ {
				if b[i] < ' ' || b[i] == 0x7f {
					b[i] = ' '
				}
			}
		}
		b = append(b, "\r\n"...)
	}
	if !tanggal {
		b = append(append(append(b, "Date: "...), tanggalKini()...), "\r\n"...)
	}
	switch j.sisa = panjang; {
	case tanpaIsi:
		j.sisa = -1
	case panjang >= 0:
		b = append(strconv.AppendInt(append(b, "Content-Length: "...), panjang, 10), "\r\n"...)
	case j.kosong:
	case lama:
		j.r.tutup = true // ujung isinya ditandai dengan menutup sambungan
	default:
		j.potong = true
		b = append(b, "Transfer-Encoding: chunked\r\n"...)
	}
	if j.k.sisa > maksDibuang || j.r.panjang < 0 && !j.k.utuh() || j.r.izin || j.k.p.henti.Load() {
		j.r.tutup = true // sisa kirimannya terlalu besar atau tidak diketahui besarnya
	}
	if j.r.tutup {
		b = append(b, "Connection: close\r\n"...)
	} else if lama {
		b = append(b, "Connection: keep-alive\r\n"...)
	}
	j.b = append(b, "\r\n"...)
}

// pesan mengirim halaman galat yang pendek.
func (j *jawaban) pesan(status int, teks string) {
	j.kepala.pasang("Content-Type", "text/plain; charset=utf-8")
	j.kepala.pasang("X-Content-Type-Options", "nosniff")
	_ = j.kirim(status, int64(len(teks)+1), []byte(teks+"\n"), true)
}

type detik struct {
	n    int64
	teks string
}

var detikIni atomic.Pointer[detik]

// tanggalKini memberi isi kepala Date, yang cukup disusun sekali tiap detik.
func tanggalKini() string {
	kini := time.Now()
	x := detikIni.Load()
	if x == nil || x.n != kini.Unix() {
		x = &detik{kini.Unix(), kini.UTC().Format(bentukWaktu)}
		detikIni.Store(x)
	}
	return x.teks
}
