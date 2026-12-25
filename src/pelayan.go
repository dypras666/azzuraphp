package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maksBadanRAM = 64 << 10 // kiriman yang lebih besar ditaruh di disk
	maksAntre    = 256      // permintaan yang menunggu pekerja
	maksTunggu   = time.Minute
	maksDiam     = time.Minute // pengunjung yang berhenti membaca jawabannya
	skripDepan   = "/index.php"
)

// situs menjawab pengunjung: berkas biasa dikirim langsung, sisanya diteruskan ke PHP-FPM.
type situs struct {
	folder     string        // folder web, alamat lengkapnya
	soket      string        // soket PHP-FPM
	sementara  string        // tempat kiriman yang besar
	maksUnggah int64         // satu kiriman
	pekerja    chan struct{} // satu tempat untuk tiap pekerja PHP
	antre      atomic.Int32
	log        io.Writer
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

// tujuan adalah jawaban untuk satu alamat: skrip yang dijalankan, berkas yang dikirim, atau folder yang kurang garis miring.
type tujuan struct {
	skrip, sisa string // sisa adalah alamat di belakang nama skrip, misalnya /index.php/produk/1
	berkas      string
	alih        string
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

func (s *situs) stat(jalur string) (nama string, st os.FileInfo) {
	n := strings.TrimPrefix(jalur, "/")
	if n == "" {
		n = "."
	}
	n, err := filepath.Localize(n)
	if err != nil {
		return "", nil
	}
	nama = filepath.Join(s.folder, n)
	if st, err = os.Stat(nama); err != nil {
		return nama, nil
	}
	return nama, st
}

func (s *situs) berkasAda(jalur string) bool {
	_, st := s.stat(jalur)
	return st != nil && st.Mode().IsRegular()
}

// cari meniru aturan yang lazim untuk PHP: berkasnya kalau ada, lalu isi foldernya, dan selain itu index.php di folder web.
func (s *situs) cari(jalur string) (t tujuan) {
	bersih := path.Clean(jalur)
	if tertutup(bersih) {
		return t
	}
	garis := strings.HasSuffix(jalur, "/")
	jalankan := func(skrip, sisa string) tujuan {
		if strings.Contains(skrip, "/vendor/") { // kode pustaka Composer tidak pernah dibuka langsung, dan ada yang bisa dipakai menyusup
			return tujuan{}
		}
		return tujuan{skrip: skrip, sisa: sisa}
	}
	nama, st := s.stat(bersih)
	switch {
	case st != nil && st.IsDir():
		for _, x := range []string{"index.php", "index.html"} {
			depan := path.Join(bersih, x)
			if !s.berkasAda(depan) {
				continue
			}
			if !garis {
				return tujuan{alih: bersih + "/"}
			}
			if x == "index.php" {
				return jalankan(depan, "")
			}
			return tujuan{berkas: filepath.Join(nama, x)}
		}
	case st != nil && kodePHP(bersih):
		if path.Ext(bersih) != ".php" || !st.Mode().IsRegular() {
			return t
		}
		if garis {
			return jalankan(bersih, "/")
		}
		return jalankan(bersih, "")
	case st != nil && st.Mode().IsRegular() && !garis:
		return tujuan{berkas: nama}
	case st == nil:
		// /index.php/produk/1: skripnya di tengah alamat.
		for i := 0; ; {
			n := strings.Index(bersih[i:], ".php/")
			if n < 0 {
				break
			}
			i += n + len(".php")
			if s.berkasAda(bersih[:i]) {
				sisa := bersih[i:]
				if garis {
					sisa += "/"
				}
				return jalankan(bersih[:i], sisa)
			}
		}
		if path.Ext(bersih) == ".php" {
			return t // skrip yang dicari bot, misalnya /wp-login.php, tidak perlu membangunkan PHP
		}
	}
	if s.berkasAda(skripDepan) {
		t.skrip = skripDepan
	}
	return t
}

func (s *situs) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	jalur := r.URL.Path
	if !strings.HasPrefix(jalur, "/") {
		http.Error(w, "Alamat tidak sah.", http.StatusBadRequest)
		return
	}
	t := s.cari(jalur)
	switch {
	case t.skrip != "":
		s.jalankan(w, r, t)
	case t.berkas != "" && r.Method != http.MethodGet && r.Method != http.MethodHead:
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Alamat ini hanya bisa dibaca.", http.StatusMethodNotAllowed)
	case t.berkas != "":
		kirimBerkas(w, r, t.berkas)
	case t.alih != "":
		w.Header().Set("Location", (&url.URL{Path: t.alih, RawQuery: r.URL.RawQuery}).String())
		w.WriteHeader(http.StatusMovedPermanently)
	default:
		http.Error(w, "Tidak ditemukan.", http.StatusNotFound)
	}
}

// jenisTambahan melengkapi daftar bawaan Go, karena Debian minimal tidak punya /etc/mime.types.
var jenisTambahan = map[string]string{".ico": "image/x-icon", ".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf",
	".txt": "text/plain; charset=utf-8", ".csv": "text/csv; charset=utf-8", ".map": "application/json", ".webmanifest": "application/manifest+json",
	".mp3": "audio/mpeg", ".ogg": "audio/ogg", ".mp4": "video/mp4", ".webm": "video/webm", ".zip": "application/zip"}

func kirimBerkas(w http.ResponseWriter, r *http.Request, nama string) {
	f, err := os.Open(nama)
	if err != nil {
		http.Error(w, "Tidak ditemukan.", http.StatusNotFound)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		http.Error(w, "Tidak ditemukan.", http.StatusNotFound)
		return
	}
	x := strings.ToLower(filepath.Ext(nama))
	jenis := jenisTambahan[x]
	if jenis == "" {
		jenis = mime.TypeByExtension(x)
	}
	if jenis == "" {
		jenis = "application/octet-stream" // tidak ditebak dari isinya, supaya unggahan pengunjung tidak dibaca sebagai HTML
	}
	w.Header().Set("Content-Type", jenis)
	w.Header().Set("Etag", fmt.Sprintf(`"%x-%x"`, st.ModTime().UnixNano(), st.Size()))
	http.ServeContent(w, r, "", st.ModTime(), f)
}

// Penyangga dipakai bergantian, supaya tiap permintaan tidak meninggalkan sampah di RAM.
var (
	kolamIsi  = sync.Pool{New: func() any { return new(bytes.Buffer) }}
	kolamBaca = sync.Pool{New: func() any { return bufio.NewReaderSize(nil, 16<<10) }}
	kolamAlir = sync.Pool{New: func() any { return new([32 << 10]byte) }}
)

func pinjamIsi() (*bytes.Buffer, func()) {
	b := kolamIsi.Get().(*bytes.Buffer)
	return b, func() { b.Reset(); kolamIsi.Put(b) }
}

// badan membaca kiriman sampai habis sebelum memakai pekerja PHP, supaya pengunjung dengan sambungan lambat tidak menahan pekerja.
// Yang besar ditaruh di disk, bukan di RAM.
func (s *situs) badan(w http.ResponseWriter, r *http.Request, b *bytes.Buffer) (besar *os.File, panjang int64, err error) {
	if r.ContentLength == 0 || r.Body == nil || r.Body == http.NoBody {
		return nil, 0, nil
	}
	if r.ContentLength > s.maksUnggah {
		return nil, 0, &http.MaxBytesError{Limit: s.maksUnggah}
	}
	atur := http.NewResponseController(w)
	_ = atur.SetReadDeadline(time.Now().Add(10 * time.Minute))
	defer func() { _ = atur.SetReadDeadline(time.Time{}) }()
	isi := http.MaxBytesReader(w, r.Body, s.maksUnggah)
	n, err := io.CopyN(b, isi, maksBadanRAM)
	if err == io.EOF {
		return nil, n, nil
	}
	if err != nil {
		return nil, 0, err
	}
	f, err := os.CreateTemp(s.sementara, "unggah-*")
	if err != nil {
		return nil, 0, err
	}
	_ = os.Remove(f.Name()) // isinya hilang sendiri begitu berkasnya ditutup
	_, err = b.WriteTo(f)
	if err == nil {
		var m int64
		m, err = io.Copy(f, isi)
		n += m
	}
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		buangBerkas(f)
		return nil, 0, err
	}
	return f, n, nil
}

func buangBerkas(f *os.File) {
	_ = f.Close()
	_ = os.Remove(f.Name()) // Windows menolak menghapus berkas yang masih terbuka
}

// tunggu menahan permintaan sampai ada pekerja PHP yang kosong. Yang pengunjungnya sudah pergi dilewati.
func (s *situs) tunggu(ctx context.Context) error {
	select {
	case s.pekerja <- struct{}{}:
		return nil
	default:
	}
	defer s.antre.Add(-1)
	if s.antre.Add(1) > maksAntre {
		return errors.New("antrean penuh")
	}
	jam := time.NewTimer(maksTunggu)
	defer jam.Stop()
	select {
	case s.pekerja <- struct{}{}:
		return nil
	case <-jam.C:
		return errors.New("terlalu lama menunggu pekerja PHP")
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *situs) jalankan(w http.ResponseWriter, r *http.Request, t tujuan) {
	ctx := r.Context()
	gagal := func(status int, pesan, f string, a ...any) {
		if ctx.Err() != nil {
			return // pengunjungnya sudah pergi
		}
		s.catat(r, f, a...)
		http.Error(w, pesan, status)
	}
	isi, kembalikan := pinjamIsi()
	defer kembalikan()
	besar, panjang, err := s.badan(w, r, isi)
	if x := (*http.MaxBytesError)(nil); errors.As(err, &x) {
		gagal(http.StatusRequestEntityTooLarge, "Kiriman terlalu besar.", "kiriman lebih dari %d MB", s.maksUnggah>>20)
		return
	} else if err != nil {
		gagal(http.StatusBadRequest, "Kiriman terputus.", "kiriman terputus: %v", err)
		return
	}
	if besar != nil {
		defer buangBerkas(besar)
	}
	if err := s.tunggu(ctx); err != nil {
		w.Header().Set("Retry-After", "5")
		gagal(http.StatusServiceUnavailable, "Server sedang penuh, coba lagi sebentar.", "%v", err)
		return
	}
	defer func() { <-s.pekerja }()
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", s.soket)
	if err != nil {
		gagal(http.StatusBadGateway, "PHP sedang tidak bisa dihubungi.", "PHP tidak bisa dihubungi: %v", err)
		return
	}
	defer c.Close()
	// Pengunjung yang pergi memutus sambungan ke PHP, jadi pekerjanya tidak menyusun halaman yang tidak dibaca siapa pun.
	defer context.AfterFunc(ctx, func() { _ = c.Close() })()

	kirim, kembalikan2 := pinjamIsi()
	defer kembalikan2()
	k := kepalaRekaman(cgiMulai, 8)
	kirim.Write(k[:])
	kirim.Write([]byte{0, 1, 0, 0, 0, 0, 0, 0}) // peran penjawab, dan sambungannya ditutup setelah selesai
	tulisRekaman(kirim, cgiParam, s.param(make([]byte, 0, 2<<10), r, t, panjang))
	if besar == nil {
		tulisRekaman(kirim, cgiMasuk, isi.Bytes())
	}
	if _, err := kirim.WriteTo(c); err != nil {
		gagal(http.StatusBadGateway, "PHP memutus sambungan.", "PHP memutus sambungan: %v", err)
		return
	}
	if besar != nil {
		// Ditulis terpisah, karena PHP boleh mulai menjawab sebelum isinya habis dibaca.
		selesai := make(chan struct{})
		go func() { defer close(selesai); kirimMasukan(c, besar) }()
		defer func() { _ = c.Close(); <-selesai }()
	}
	baca := kolamBaca.Get().(*bufio.Reader)
	baca.Reset(c)
	defer func() { baca.Reset(nil); kolamBaca.Put(baca) }()
	mulai, err := teruskan(w, r, &jawabanCGI{r: baca})
	switch {
	case err == nil || ctx.Err() != nil:
	case !mulai:
		gagal(http.StatusBadGateway, "PHP berhenti sebelum menjawab.", "PHP berhenti sebelum menjawab: %v", err)
	default:
		s.catat(r, "jawaban terputus: %v", err)
		panic(http.ErrAbortHandler) // sambungannya diputus, supaya jawaban yang terpotong tidak dikira lengkap
	}
}

func (s *situs) catat(r *http.Request, f string, a ...any) {
	fmt.Fprintf(s.log, "%s %s: %s\n", r.Method, r.URL.Path, fmt.Sprintf(f, a...))
}

// teruskan mengirim jawaban PHP ke pengunjung. mulai: kepala jawabannya sudah terkirim.
func teruskan(w http.ResponseWriter, r *http.Request, j *jawabanCGI) (mulai bool, err error) {
	teks := bufio.NewReaderSize(j, 2<<10)
	kepala, err := textproto.NewReader(teks).ReadMIMEHeader()
	if err != nil {
		return false, err
	}
	status := http.StatusOK
	if x, _, _ := strings.Cut(kepala.Get("Status"), " "); x != "" {
		if n, err := strconv.Atoi(x); err == nil && n >= 200 && n <= 999 {
			status = n
		}
	}
	langsung := kepala.Get("X-Accel-Buffering") == "no" || strings.HasPrefix(kepala.Get("Content-Type"), "text/event-stream")
	for _, x := range []string{"Status", "X-Accel-Buffering", "Connection", "Keep-Alive", "Transfer-Encoding", "Upgrade", "Trailer"} {
		delete(kepala, x)
	}
	h := w.Header()
	h["Content-Type"] = nil // yang tidak disebut PHP tidak ditebak dari isinya
	for k, v := range kepala {
		h[k] = v
	}
	atur, alir := http.NewResponseController(w), kolamAlir.Get().(*[32 << 10]byte)
	defer kolamAlir.Put(alir)
	defer func() { _ = atur.SetWriteDeadline(time.Time{}) }()
	for {
		n := 0
		for err = nil; n < len(alir) && err == nil && (n == 0 || !langsung); {
			var m int
			m, err = teks.Read(alir[n:])
			n += m
		}
		if !mulai {
			if err == io.EOF && r.Method != http.MethodHead && h.Get("Content-Length") == "" && status != http.StatusNoContent && status != http.StatusNotModified {
				h.Set("Content-Length", strconv.Itoa(n)) // jawabannya sudah lengkap, jadi panjangnya diketahui
			}
			w.WriteHeader(status)
			mulai = true
		}
		if n > 0 {
			_ = atur.SetWriteDeadline(time.Now().Add(maksDiam)) // yang berhenti membaca tidak boleh terus menahan pekerja
			if _, e := w.Write(alir[:n]); e != nil {
				if errors.Is(e, http.ErrBodyNotAllowed) {
					return true, nil
				}
				return true, e
			}
			if langsung {
				_ = atur.Flush()
			}
		}
		if err == io.EOF {
			return true, nil
		}
		if err != nil {
			return true, err
		}
	}
}

// buatPelayan memberi batas waktu yang cocok untuk Cloudflare Tunnel, yang menyimpan sambungan selama 90 detik.
func buatPelayan(s *situs) *http.Server {
	return &http.Server{Handler: s, ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			// Kernel menampung jawaban untuk pengunjung yang lambat, jadi pekerja PHP cepat bebas lagi.
			if x, ok := c.(*net.TCPConn); ok {
				_ = x.SetWriteBuffer(256 << 10)
			}
			return ctx
		}}
}
