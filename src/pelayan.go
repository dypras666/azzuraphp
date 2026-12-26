package main

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maksBadanRAM = 64 << 10 // kiriman yang lebih besar ditaruh di disk
	awalBadan    = 16 << 10 // yang dibaca dulu sebelum menyiapkan tempat untuk seluruhnya
	maksAntre    = 256      // permintaan yang menunggu pekerja
	maksTunggu   = time.Minute
	kaliUnggah   = 4 // semua kiriman yang sedang ditampung di disk, dibanding batas satu kiriman
	skripDepan   = "/index.php"
)

// situs menjawab pengunjung: berkas biasa dikirim langsung, sisanya diteruskan ke PHP-FPM.
type situs struct {
	folder     string // folder web, alamat lengkapnya
	soket      string // soket PHP-FPM
	sementara  string // tempat kiriman yang besar
	maksUnggah int64  // satu kiriman
	ditampung  atomic.Int64
	log        io.Writer

	pekerja    chan struct{} // satu tempat untuk tiap pekerja PHP
	kunciAntre sync.Mutex
	antrean    []chan struct{} // yang menunggu pekerja, menurut urutan datangnya

	kunciBuka sync.Mutex // selama membuka sambungan baru
	kunciPHP  sync.Mutex
	amanIsi   atomic.Pointer[amanIsi] // hasil kirimanAman
	php       []*sambunganPHP         // yang menganggur
	bukaPHP   int                     // yang terbuka, termasuk yang sedang dipakai
	sapu      *time.Timer

	berkasTanya string     // letak skripTanya
	kunci       sync.Mutex // menjaga dua catatan di bawah
	catatanHt   map[string]*catatanFolder
	sandiBenar  map[[32]byte]bool
	kunciIni    sync.Mutex
	iniAsli     map[string]*string // setelan PHP yang pernah diubah lewat .htaccess, dan nilai aslinya
}

// siap menjawab apakah PHP-FPM sudah membuka soketnya.
func (s *situs) siap() bool {
	c, err := net.Dial("unix", s.soket)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// tujuan adalah jawaban untuk satu alamat: skrip yang dijalankan, berkas yang dikirim, pengalihan, atau penolakan.
type tujuan struct {
	skrip, sisa string // sisa adalah alamat di belakang nama skrip, misalnya /index.php/produk/1
	berkas      string
	alih        string // isi kepala Location
	pesan       string // isi halaman galat
	status      int    // untuk skrip dan berkas: status pengganti 200, misalnya 404 untuk halaman ErrorDocument
	args        string // query yang dibaca PHP

	// Dari .htaccess.
	aturan   *aturan
	env      map[string]string
	php      string // isi PHP_VALUE
	kuki     []string
	jenis    string
	pengguna string
	asal     *asal
	sendiri  bool // dijawab azzuraphp sendiri, bukan aplikasinya

	// Dari berkas yang dikirim. Jawaban 304 tidak menyebutnya, padahal umur simpanannya ditentukan dari sini.
	jenisIsi string
	ubah     time.Time
}

// tertutup: yang tidak pernah dikirim ke pengunjung. Berkas berawalan titik biasanya berisi sandi, misalnya .env dan .git.
func tertutup(jalur string) bool {
	if strings.HasPrefix(jalur, "/.well-known/") {
		jalur = jalur[len("/.well-known"):]
	}
	return strings.Contains(jalur, "/.")
}

// kodePHP: berkas yang isinya kode PHP, termasuk salinannya seperti config.php.bak. Hanya .php yang dijalankan, sisanya ditolak
// supaya kode dan sandi di dalamnya tidak terkirim mentah.
func kodePHP(jalur string) bool {
	n := strings.ToLower(path.Base(jalur))
	x := path.Ext(n)
	return strings.Contains(n, ".php") || x == ".phtml" || x == ".phar" || x == ".inc"
}

func (s *situs) stat(jalur string) (nama string, st keterangan) {
	nama, sah := letakDisk(s.folder, jalur)
	if !sah {
		return "", keterangan{}
	}
	return nama, tanyaBerkas(nama, true)
}

func (s *situs) berkasAda(jalur string) bool {
	_, st := s.stat(jalur)
	return st.biasa()
}

// layani menentukan cara mengirim satu berkas yang ada.
func (s *situs) layani(jalur string, j jejak) tujuan {
	switch {
	case kodePHP(jalur):
		// Kode pustaka Composer tidak pernah dibuka langsung, dan ada yang bisa dipakai menyusup.
		if path.Ext(jalur) == ".php" && j.st.biasa() && !strings.Contains(jalur, "/vendor/") {
			return tujuan{skrip: jalur, sisa: j.sisa}
		}
	case j.st.biasa() && j.sisa == "" && !s.berkasComposer(jalur):
		return tujuan{berkas: j.nama}
	}
	return tujuan{status: 404}
}

// berkasComposer: daftar versi pustaka memudahkan mencari celahnya, dan auth.json berisi token. Keduanya ikut terbuka kalau folder
// webnya sama dengan folder proyeknya.
func (s *situs) berkasComposer(jalur string) bool {
	switch folder, n := path.Split(jalur); n {
	case "composer.json", "composer.lock":
		return true
	case "auth.json":
		return s.berkasAda(folder + "composer.json")
	default:
		return strings.Contains(folder, "/vendor/composer/")
	}
}

// cari meniru aturan yang lazim untuk PHP: berkasnya kalau ada, lalu isi foldernya, dan selain itu index.php di folder web.
func (s *situs) cari(jalur, args string, j jejak) tujuan {
	switch {
	case j.folder:
		folder := strings.TrimSuffix(jalur, "/") + "/"
		for _, x := range []string{"index.php", "index.html"} {
			if !s.berkasAda(folder + x) {
				continue
			}
			if folder != jalur {
				return tujuan{status: 301, alih: lolosJalur(folder) + sambungQuery(args)}
			}
			return s.layani(folder+x, s.telusuri(folder+x))
		}
	case j.st.ada && (j.sisa == "" || path.Ext(j.nama) == ".php"):
		return s.layani(j.nama[len(s.folder):], j)
	case !j.st.ada && path.Ext(jalur) == ".php":
		return tujuan{status: 404} // skrip yang dicari bot, misalnya /wp-login.php, tidak perlu membangunkan PHP
	}
	if s.berkasAda(skripDepan) {
		return tujuan{skrip: skripDepan}
	}
	return tujuan{status: 404}
}

func (s *situs) jawab(j *jawaban, r *permintaan) {
	jalur := rapikan(r.jalur)
	if tertutup(jalur) {
		s.kirim(j, r, &tujuan{status: 404})
		return
	}
	x := s.telusuri(jalur)
	if len(x.aturan) > 0 {
		s.ikutiAturan(j, r, jalur, x)
		return
	}
	t := s.cari(jalur, r.args, x)
	t.args = r.args
	s.kirim(j, r, &t)
}

// Pesan untuk pengunjung kalau alamatnya tidak bisa dilayani.
var pesanTolak = map[int]string{401: "Halaman ini meminta nama dan sandi.", 403: "Halaman ini tidak boleh dibuka.",
	404: "Tidak ditemukan.", 410: "Halaman ini sudah dihapus.",
	500: "Aturan di .htaccess tidak bisa dijalankan. Rinciannya ada di log aplikasi.",
	503: "Halaman ini sedang tidak bisa dibuka, coba lagi sebentar."}

const pesanPenuh = "Server sedang penuh, coba lagi sebentar."

func (s *situs) kirim(j *jawaban, r *permintaan, t *tujuan) {
	switch {
	case t.skrip != "":
		s.jalankan(j, r, t)
	case t.berkas != "" && r.metode != "GET" && r.metode != "HEAD":
		j.kepala.pasang("Allow", "GET, HEAD")
		j.pesan(405, "Alamat ini hanya bisa dibaca.")
	case t.berkas != "":
		kirimBerkas(j, r, t)
	case t.alih != "":
		j.kepala.pasang("Location", t.alih)
		_ = j.kirim(t.status, 0, nil, true)
	case t.status < 300:
		_ = j.kirim(t.status, 0, nil, true)
	case t.pesan != "":
		j.kepala.pasang("Content-Type", "text/html; charset=utf-8")
		_ = j.kirim(t.status, int64(len(t.pesan)), []byte(t.pesan), true)
	default:
		j.pesan(t.status, cmp.Or(pesanTolak[t.status], namaStatus(t.status)))
	}
}

// ---- berkas ----

const maksPotong = 256 << 10 // berkas yang lebih besar dialirkan langsung dari disk

func kirimBerkas(j *jawaban, r *permintaan, t *tujuan) {
	f, st, err := bukaBerkas(t.berkas)
	if err != nil {
		j.pesan(404, "Tidak ditemukan.")
		return
	}
	defer f.tutup()
	if !st.biasa() {
		j.pesan(404, "Tidak ditemukan.")
		return
	}
	etag := strconv.AppendInt(append(make([]byte, 0, 40), '"'), st.ubah.UnixNano(), 16)
	etag = append(strconv.AppendInt(append(etag, '-'), st.besar, 16), '"')
	status, dari, panjang := r.bagianBerkas(string(etag), st.ubah, st.besar)
	h := &j.kepala
	h.pasang("Etag", string(etag))
	jenis, bungkus := cmp.Or(t.aturan, &tanpaAturan).jenisBerkas(t.berkas)
	t.jenisIsi, t.ubah = cmp.Or(t.jenis, jenis), st.ubah.Truncate(time.Second)
	if status != 304 {
		h.pasang("Content-Type", t.jenisIsi)
		if bungkus != "" {
			h.pasang("Content-Encoding", bungkus)
		}
		h.pasang("Last-Modified", st.ubah.UTC().Format(bentukWaktu))
		h.pasang("Accept-Ranges", "bytes")
	}
	switch status {
	case 206:
		h.pasang("Content-Range", fmt.Sprintf("bytes %d-%d/%d", dari, dari+panjang-1, st.besar))
	case 416:
		h.pasang("Content-Range", fmt.Sprintf("bytes */%d", st.besar))
		j.pesan(416, "Bagian berkas yang diminta tidak ada.")
		return
	}
	if r.metode == "HEAD" || panjang == 0 {
		_ = j.kirim(status, panjang, nil, true)
		return
	}
	alir := kolamAlir.Get().(*[32 << 10]byte)
	defer kolamAlir.Put(alir)
	for sisa := panjang; sisa > 0; {
		b := alir[:min(sisa, int64(len(alir)))]
		if err := f.baca(b, dari); err != nil {
			if j.putus = j.sudah; !j.sudah {
				j.kepala = j.kepala[:0]
				j.pesan(500, "Berkasnya tidak bisa dibaca.")
			}
			return
		}
		dari, sisa = dari+int64(len(b)), sisa-int64(len(b))
		if j.kirim(status, panjang, b, sisa == 0) != nil {
			return
		}
		if sisa > maksPotong {
			j.sisa, j.putus = 0, f.alirkan(&j.k.saluran, dari, sisa, maksDiam) != nil
			return
		}
	}
}

// bagianBerkas menentukan status dan bagian berkas yang dikirim, menurut kepala bersyarat seperti If-None-Match dan Range.
func (r *permintaan) bagianBerkas(etag string, ubah time.Time, besar int64) (status int, dari, panjang int64) {
	h, ubah := r.kepala, ubah.Truncate(time.Second)
	if x := h.ambil("If-Match"); x != "" {
		if !cocokEtag(x, etag, false) {
			return 412, 0, 0
		}
	} else if t, err := bacaWaktu(h.ambil("If-Unmodified-Since")); err == nil && ubah.After(t) {
		return 412, 0, 0
	}
	if x := h.ambil("If-None-Match"); x != "" {
		if cocokEtag(x, etag, true) {
			return 304, 0, 0
		}
	} else if x := h.ambil("If-Modified-Since"); x != "" {
		if t, err := bacaWaktu(x); err == nil && !ubah.After(t) {
			return 304, 0, 0
		}
	}
	x, ada := strings.CutPrefix(h.ambil("Range"), "bytes=")
	awal, akhir, adaGaris := strings.Cut(x, "-")
	if !ada || !adaGaris || r.metode != "GET" || besar == 0 {
		return 200, 0, besar
	}
	if y := h.ambil("If-Range"); y != "" && y != etag {
		if t, err := bacaWaktu(y); err != nil || !t.Equal(ubah) {
			return 200, 0, besar
		}
	}
	a, sahA := angkaBulat(awal)
	b, sahB := angkaBulat(akhir)
	switch {
	case awal == "" && sahB && b > 0: // sekian byte terakhir
		a, b = max(besar-b, 0), besar-1
	case awal == "" && sahB:
		return 416, 0, 0
	case sahA && akhir == "":
		b = besar - 1
	case !sahA || !sahB || b < a: // termasuk beberapa bagian sekaligus, yang dijawab dengan seluruh berkasnya
		return 200, 0, besar
	}
	if a >= besar {
		return 416, 0, 0
	}
	return 206, a, min(b, besar-1) - a + 1
}

// cocokEtag: longgar berarti awalan W/ diabaikan. Cloudflare menambahkannya kalau memampatkan jawabannya.
func cocokEtag(daftar, etag string, longgar bool) bool {
	for x := range strings.SplitSeq(daftar, ",") {
		x = strings.TrimSpace(x)
		if longgar {
			x = strings.TrimPrefix(x, "W/")
		}
		if x == etag || x == "*" {
			return true
		}
	}
	return false
}

// ---- PHP ----

// Penyangga dipakai bergantian, supaya tiap permintaan tidak meninggalkan sampah di RAM.
var (
	kolamIsi  = sync.Pool{New: func() any { return new(bytes.Buffer) }}
	kolamAlir = sync.Pool{New: func() any { return new([32 << 10]byte) }}
)

// kiriman adalah isi satu permintaan yang sudah lengkap, di RAM atau di disk.
type kiriman struct {
	b       []byte
	besar   *os.File
	tampung *penampung // yang menulis besar
	panjang int64
	kolam   *bytes.Buffer
}

// penampung menulis kiriman ke disk. Jumlah semuanya dibatasi, supaya banyak kiriman yang sengaja ditahan tidak memenuhi disknya.
type penampung struct {
	s *situs
	f *os.File
	n int64
}

func (p *penampung) Write(b []byte) (int, error) {
	n := int64(len(b))
	if p.s.ditampung.Add(n) > kaliUnggah*p.s.maksUnggah {
		p.s.ditampung.Add(-n)
		return 0, errDitahan
	}
	p.n += n
	return p.f.Write(b)
}

func (x *kiriman) buang() {
	if x.kolam != nil {
		x.kolam.Reset()
		kolamIsi.Put(x.kolam)
	}
	if x.besar != nil {
		_ = x.besar.Close()
		_ = os.Remove(x.besar.Name()) // Windows menolak menghapus berkas yang masih terbuka
		x.tampung.s.ditampung.Add(-x.tampung.n)
	}
}

var (
	errBesar   = errors.New("kirimannya terlalu besar")
	errDitahan = errors.New("terlalu banyak kiriman besar yang belum selesai")
)

// badan membaca kiriman sampai habis sebelum memakai pekerja PHP, supaya pengunjung dengan sambungan lambat tidak menahan pekerja.
// Yang besar ditaruh di disk, bukan di RAM.
func (s *situs) badan(r *permintaan) (x kiriman, err error) {
	k := r.k
	switch n := r.panjang; {
	case n == 0:
		return x, nil
	case n > s.maksUnggah:
		return x, errBesar
	case n > 0 && n <= int64(k.akhir-k.awal): // sudah datang bersama kepalanya
		x.b, x.panjang = k.b[k.awal:k.awal+int(n)], n
		k.awal, k.sisa = k.awal+int(n), 0
		return x, nil
	}
	isi := io.LimitReader(k, s.maksUnggah+1)
	x.kolam = kolamIsi.Get().(*bytes.Buffer)
	x.panjang, err = io.CopyN(x.kolam, isi, awalBadan)
	var n int64
	if err == nil && !k.utuh() {
		besar := int64(maksBadanRAM)
		if r.panjang > 0 {
			besar = min(besar, r.panjang)
		}
		x.kolam.Grow(int(besar-awalBadan) + bytes.MinRead) // sekaligus, karena kalau tumbuh sendiri digandakan sampai 128 KB
		n, err = io.CopyN(x.kolam, isi, maksBadanRAM-awalBadan)
		x.panjang += n
	}
	if err == io.EOF || err == nil && k.utuh() {
		x.b = x.kolam.Bytes()
		return x, nil
	}
	if err != nil {
		return x, err
	}
	if x.besar, err = os.CreateTemp(s.sementara, "unggah-*"); err != nil {
		return x, err
	}
	_ = os.Remove(x.besar.Name()) // isinya hilang sendiri begitu berkasnya ditutup
	x.tampung = &penampung{s: s, f: x.besar}
	if _, err = x.kolam.WriteTo(x.tampung); err != nil {
		return x, err
	}
	kolamIsi.Put(x.kolam) // sisanya langsung ke disk, dan bisa lama datangnya
	x.kolam = nil
	n, err = io.Copy(x.tampung, isi)
	if x.panjang += n; err != nil {
		return x, err
	}
	if x.panjang > s.maksUnggah {
		return x, errBesar
	}
	_, err = x.besar.Seek(0, io.SeekStart)
	return x, err
}

// tunggu menahan permintaan sampai ada pekerja PHP yang kosong. Yang datang lebih dulu dilayani lebih dulu, dan yang pengunjungnya
// sudah pergi dilewati. Kalau berhasil, tempatnya harus dikembalikan dengan lepas.
func (s *situs) tunggu(k *sambungan) error {
	s.kunciAntre.Lock()
	select {
	case s.pekerja <- struct{}{}: // tidak menyerobot, karena selama ada yang menunggu semua tempat selalu terisi
		s.kunciAntre.Unlock()
		return nil
	default:
	}
	if len(s.antrean) >= maksAntre {
		s.kunciAntre.Unlock()
		return errors.New("antrean penuh")
	}
	giliran := make(chan struct{})
	s.antrean = append(s.antrean, giliran)
	s.kunciAntre.Unlock()

	if k.jam == nil {
		k.jam = time.NewTimer(time.Second)
	} else {
		k.jam.Reset(time.Second)
	}
	defer k.jam.Stop()
	err := errSibuk
	for range maksTunggu / time.Second {
		select {
		case <-giliran:
			return nil
		case <-k.jam.C: // tempatnya di antrean tidak dilepas selama memeriksa
		}
		if k.pergi() {
			err = errPergi
			break
		}
		k.jam.Reset(time.Second)
	}
	s.kunciAntre.Lock()
	i := slices.Index(s.antrean, giliran)
	if i >= 0 {
		s.antrean = slices.Delete(s.antrean, i, i+1)
	}
	s.kunciAntre.Unlock()
	switch {
	case i >= 0:
		return err
	case err == errPergi: // gilirannya tiba tepat saat pengunjungnya pergi
		s.lepas()
		return err
	}
	return nil
}

// lepas menyerahkan tempat pekerja ke yang paling lama menunggu, atau mengosongkannya kalau tidak ada.
func (s *situs) lepas() {
	s.kunciAntre.Lock()
	defer s.kunciAntre.Unlock()
	if len(s.antrean) == 0 {
		<-s.pekerja
		return
	}
	close(s.antrean[0])
	s.antrean = slices.Delete(s.antrean, 0, 1)
}

func (s *situs) jalankan(j *jawaban, r *permintaan, t *tujuan) {
	gagal := func(status int, pesan, f string, a ...any) {
		if j.putus = r.k.pergi(); !j.putus {
			s.catat(r, f, a...)
			j.pesan(status, pesan)
		}
	}
	isi, err := s.badan(r)
	defer isi.buang()
	if err != nil {
		j.r.tutup = true // sisa kirimannya tidak dibaca, jadi sambungannya tidak bisa dipakai lagi
		switch err {
		case errBesar:
			gagal(413, "Kiriman terlalu besar.", "kiriman lebih dari %d MB", s.maksUnggah>>20)
		case errDitahan:
			j.kepala.pasang("Retry-After", "60")
			gagal(503, pesanPenuh, "%v", err)
		default:
			gagal(400, "Kiriman terputus.", "kiriman terputus: %v", err)
		}
		return
	}
	if err := s.tunggu(r.k); err != nil {
		j.kepala.pasang("Retry-After", "5")
		gagal(503, pesanPenuh, "%v", err)
		return
	}
	defer s.lepas()
	t.php = s.setelanPHP(r, cmp.Or(t.aturan, &tanpaAturan).php)
	// wp-cron.php menjawab dulu lalu bekerja, misalnya memperbarui WordPress. Kalau sambungannya dipakai lagi, PHP-FPM mengira
	// permintaannya belum selesai dan mematikannya sesudah lima menit.
	simpan := path.Base(t.skrip) != "wp-cron.php" && (isi.panjang == 0 || isi.besar == nil && s.kirimanAman(r))
	c, err := s.sambungPHP(r)
	if err == errSibuk {
		j.kepala.pasang("Retry-After", "5")
		gagal(503, pesanPenuh, "%v", err)
		return
	} else if err != nil {
		gagal(502, "PHP sedang tidak bisa dihubungi.", "PHP tidak bisa dihubungi: %v", err)
		return
	}
	simpan = simpan && c.ulang
	baik := false
	defer func() { s.kembalikanPHP(c, baik) }()

	err = c.minta(s.param(c.awali(simpan), r, t, isi.panjang), isi.b, isi.besar != nil)
	if err == errPanjang {
		gagal(431, "Alamat atau kuki terlalu panjang.", "%v", err)
		return
	} else if err != nil {
		gagal(502, "PHP memutus sambungan.", "PHP memutus sambungan: %v", err)
		return
	}
	if isi.besar != nil {
		// Ditulis terpisah, karena PHP boleh mulai menjawab sebelum isinya habis dibaca.
		selesai := make(chan struct{})
		go func() { defer close(selesai); c.kirimMasukan(isi.besar) }()
		defer func() { _ = c.soket.SetWriteDeadline(time.Unix(1, 0)); <-selesai }()
	}
	alir := kolamAlir.Get().(*[32 << 10]byte)
	defer kolamAlir.Put(alir)
	c.jawabanCGI = jawabanCGI{b: alir[:]}
	mulai, err := c.teruskan(j, r)
	switch {
	case err == nil:
		baik = simpan && c.selesai && c.urai == c.penuh && c.isian == 0
	case err == errPergi:
		j.putus = true
	case !mulai:
		gagal(502, "PHP berhenti sebelum menjawab.", "PHP berhenti sebelum menjawab: %v", err)
	default:
		s.catat(r, "jawaban terputus: %v", err)
		j.putus = true // jawaban yang terpotong tidak boleh dikira lengkap
	}
}

func (s *situs) catat(r *permintaan, f string, a ...any) {
	jalur, _, _ := strings.Cut(r.uri, "?")
	fmt.Fprintf(s.log, "%s %s: %s\n", r.metode, jalur, fmt.Sprintf(f, a...))
}
