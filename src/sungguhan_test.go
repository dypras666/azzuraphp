//go:build linux

package main

import (
	"bufio"
	"bytes"
	"cmp"
	"crypto/md5"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// Program ujinya sekaligus menjadi azzuraphp kalau variabel ini ada, jadi yang diuji prosesnya yang sungguhan.
const tandaUji = "UJI_AZZURAPHP"

func TestMain(m *testing.M) {
	if os.Getenv(tandaUji) != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

const halamanUji = `<?php
switch (strtok($_SERVER['REQUEST_URI'], '?')) {
case '/lingkungan':
	header('Content-Type: application/json');
	echo json_encode(['uji' => getenv('UJI_ISI') . '|' . ($_ENV['UJI_ISI'] ?? ''), 'jalur' => $_SERVER['PATH_INFO'] ?? '', 'opcache' => function_exists('opcache_get_status') && (opcache_get_status(false)['opcache_enabled'] ?? false),
		'ram' => ini_get('memory_limit'), 'zona' => date_default_timezone_get(), 'tampil' => ini_get('display_errors'), 'ip' => $_SERVER['REMOTE_ADDR'], 'https' => $_SERVER['HTTPS'] ?? '', 'tambahan' => ini_get('precision')]);
	break;
case '/unggah':
	$f = $_FILES['berkas'];
	echo $_POST['nama'], ' ', $f['size'], ' ', hash_file('sha256', $f['tmp_name']);
	break;
case '/sesi':
	session_start();
	echo $_SESSION['n'] = ($_SESSION['n'] ?? 0) + 1;
	break;
case '/lambat':
	usleep(300000);
	echo 'selesai';
	break;
case '/alir':
	header('X-Accel-Buffering: no');
	while (ob_get_level()) ob_end_flush();
	echo 'satu'; flush(); usleep(400000); echo 'dua';
	break;
case '/susul':
	echo 'jawaban';
	fastcgi_finish_request();
	register_shutdown_function(function () { echo 'sisa'; flush(); });
	usleep(150000);
	echo 'sisa'; flush();
	break;
case '/pekerja':
	echo getmypid();
	break;
case '/rusak':
	file_put_contents('php://stderr', "tulisan ke stderr\n");
	file_put_contents('php://stderr', str_repeat('panjang ', 900) . "\n");
	tidak_ada();
	break;
case '/boros':
	echo strlen(str_repeat('x', 900 << 20));
	break;
case '/mati':
	posix_kill(posix_getpid(), 9);
	break;
case '/gema': // tiap jawaban memuat tanda permintaannya
	['t' => $tanda, 'n' => $baris, 'lalu' => $lalu] = $_GET;
	$isi = $lalu === 'abai' ? '' : file_get_contents('php://input');
	header("X-Uji: $tanda");
	echo "$tanda ", strlen($isi), ' ', md5($isi), "\n", str_repeat("$tanda\n", (int) $baris);
	if ($lalu === 'susul') {
		fastcgi_finish_request();
		usleep(10000);
		echo "sisa $tanda"; flush();
	} elseif ($lalu === 'mati') {
		while (ob_get_level()) ob_end_flush();
		flush(); posix_kill(posix_getpid(), 9);
	}
	break;
default:
	echo 'depan ', $_SERVER['REQUEST_URI'];
}
`

type jalan struct {
	*exec.Cmd
	alamat string
	folder string
	log    *catatanUji
	mati   chan error
}

// nyalakan menjalankan azzuraphp dengan PHP-FPM yang ada di mesin ini. Letaknya bisa disebut di variabel UJI_FPM.
func nyalakan(t *testing.T, pilihan ...string) *jalan {
	t.Helper()
	fpm := os.Getenv("UJI_FPM")
	if fpm == "" {
		x, err := cariFPM()
		if err != nil {
			t.Skip(err)
		}
		fpm = x
	}
	if os.Geteuid() == 0 {
		t.Skip("uji ini harus dijalankan sebagai pengguna biasa")
	}
	d := t.TempDir()
	for n, isi := range map[string]string{"public/index.php": halamanUji, "public/info.php": "<?php echo $_SERVER['PATH_INFO'] ?? '-';", "public/gaya.css": "a{}", ".env": "SANDI=1"} {
		f := filepath.Join(d, n)
		if err := cmp.Or(os.MkdirAll(filepath.Dir(f), 0o755), os.WriteFile(f, []byte(isi), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	j := &jalan{alamat: "http://127.0.0.1:" + strconv.Itoa(port), folder: d, log: &catatanUji{}, mati: make(chan error, 1)}
	j.Cmd = exec.Command(os.Args[0], append(append([]string{"-fpm", fpm, "-port", strconv.Itoa(port), "-kerja", filepath.Join(d, ".kerja")}, pilihan...), d)...)
	j.Env = append(os.Environ(), tandaUji+"=1", "UJI_ISI=halo dunia", "TZ=Asia/Jayapura")
	j.Stdout, j.Stderr = j.log, j.log
	if err := j.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { j.mati <- j.Wait(); close(j.mati) }()
	t.Cleanup(func() {
		_ = j.Process.Signal(syscall.SIGTERM)
		select {
		case <-j.mati:
		case <-time.After(3 * time.Second):
			_ = j.Process.Kill()
		}
		for _, x := range []string{"DATA RACE", "galat di dalam program"} {
			if strings.Contains(j.log.String(), x) {
				t.Error(x)
			}
		}
		if t.Failed() {
			t.Log("catatan azzuraphp:\n" + j.log.String())
		}
	})
	for mulai := time.Now(); !strings.Contains(j.log.String(), "melayani"); time.Sleep(20 * time.Millisecond) {
		select {
		case err := <-j.mati:
			t.Fatalf("berhenti saat dinyalakan: %v\n%s", err, j.log)
		default:
		}
		if time.Since(mulai) > 30*time.Second {
			t.Fatal("tidak kunjung siap")
		}
	}
	return j
}

func (j *jalan) isi(t *testing.T, jalur string, kepala ...string) (int, string) {
	t.Helper()
	r, isi := minta(t, "GET", j.alamat+jalur, nil, kepala...)
	return r.StatusCode, isi
}

func TestSungguhan(t *testing.T) {
	t.Parallel()
	j := nyalakan(t, "-pekerja", "3", "-memori", "256", "-d", "precision=11")
	for jalur, mau := range map[string]string{"/": "depan /", "/produk/1?a=b": "depan /produk/1?a=b", "/info.php/x/y": "/x/y", "/gaya.css": "a{}"} {
		if kode, isi := j.isi(t, jalur); kode != 200 || isi != mau {
			t.Errorf("%s: %d %q", jalur, kode, isi)
		}
	}
	if kode, _ := j.isi(t, "/.env"); kode != 404 {
		t.Errorf("/.env: %d", kode)
	}
	mau := `{"uji":"halo dunia|halo dunia","jalur":"","opcache":true,"ram":"128M","zona":"Asia\/Jayapura","tampil":"0","ip":"203.0.113.7","https":"on","tambahan":"11"}`
	if _, isi := j.isi(t, "/lingkungan", "Cf-Connecting-Ip", "203.0.113.7", "X-Forwarded-Proto", "https"); isi != mau {
		t.Errorf("dapat    %s\nharusnya %s", isi, mau)
	}

	// Unggahan yang lebih besar dari jatah RAM-nya ditaruh di disk.
	besar := bytes.Repeat([]byte("azzuraphp"), 1<<20)
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	_ = m.WriteField("nama", "foto")
	f, _ := m.CreateFormFile("berkas", "foto.jpg")
	_, _ = f.Write(besar)
	_ = m.Close()
	if r, isi := minta(t, "POST", j.alamat+"/unggah", &b, "Content-Type", m.FormDataContentType()); r.StatusCode != 200 || isi != fmt.Sprintf("foto %d %x", len(besar), sha256.Sum256(besar)) {
		t.Errorf("unggahan: %d %s", r.StatusCode, isi)
	}

	kue, _ := cookiejar.New(nil)
	c := http.Client{Jar: kue}
	for n := 1; n <= 2; n++ {
		r, err := c.Get(j.alamat + "/sesi")
		if err != nil {
			t.Fatal(err)
		}
		if isi, _ := io.ReadAll(r.Body); string(isi) != strconv.Itoa(n) {
			t.Errorf("sesi: %q, harusnya %d", isi, n)
		}
		r.Body.Close()
	}

	// Tiga pekerja: enam permintaan 0,3 detik selesai dalam dua giliran.
	mulai := time.Now()
	var g sync.WaitGroup
	for range 6 {
		g.Go(func() {
			if kode, isi := j.isi(t, "/lambat"); kode != 200 || isi != "selesai" {
				t.Errorf("%d %q", kode, isi)
			}
		})
	}
	g.Wait()
	if x := time.Since(mulai); x < 590*time.Millisecond || x > 5*time.Second {
		t.Errorf("enam permintaan selesai dalam %v", x)
	}
	if strings.Contains(j.log.String(), "max_children") {
		t.Error("peringatan PHP-FPM soal jumlah pekerja tidak perlu masuk log")
	}

	// Pekerjaan sesudah jawabannya terkirim tidak menahan pengunjung lain, dan tulisannya tidak menyasar ke jawaban berikutnya.
	for range 5 {
		mulai = time.Now()
		if kode, isi := j.isi(t, "/susul"); kode != 200 || isi != "jawaban" || time.Since(mulai) > 140*time.Millisecond {
			t.Errorf("%d %q setelah %v", kode, isi, time.Since(mulai))
		}
		if kode, isi := j.isi(t, "/"); kode != 200 || isi != "depan /" {
			t.Errorf("%d %q", kode, isi)
		}
	}

	// Jawaban yang dialirkan sampai sebelum halamannya selesai.
	r, err := http.Get(j.alamat + "/alir")
	if err != nil {
		t.Fatal(err)
	}
	awal := make([]byte, 4)
	mulai = time.Now()
	if _, err := io.ReadFull(r.Body, awal); err != nil || string(awal) != "satu" || time.Since(mulai) > 300*time.Millisecond {
		t.Errorf("%q %v setelah %v", awal, err, time.Since(mulai))
	}
	if sisa, _ := io.ReadAll(r.Body); string(sisa) != "dua" {
		t.Errorf("%q", sisa)
	}
	r.Body.Close()

	// Galat masuk log satu kali, dan tidak terlihat pengunjung.
	if kode, isi := j.isi(t, "/rusak"); kode != 500 || isi != "" {
		t.Errorf("%d %q", kode, isi)
	}
	if kode, isi := j.isi(t, "/boros"); kode != 500 || isi != "" {
		t.Errorf("%d %q", kode, isi)
	}
	if kode, _ := j.isi(t, "/mati"); kode != 502 && kode != 500 { // 500 kalau PHP-nya tanpa ekstensi posix
		t.Errorf("%d", kode)
	}
	if kode, _ := j.isi(t, "/"); kode != 200 {
		t.Errorf("sesudah satu pekerja mati: %d", kode)
	}
	time.Sleep(200 * time.Millisecond)
	for _, x := range []string{strings.Repeat("panjang ", 900), "tulisan ke stderr", "Call to undefined function tidak_ada()", "Allowed memory size of 134217728 bytes exhausted"} {
		if n := strings.Count(j.log.String(), x); n != 1 {
			t.Errorf("%.60q tercatat %d kali", x, n)
		}
	}
}

// TestSerbuSungguhan: banyak permintaan datang bersamaan saat belum ada pekerja yang tersambung. PHP-FPM hanya menyalakan satu
// pekerja untuk sambungan yang datang bersamaan, jadi yang lain tidak boleh sampai tersangkut.
func TestSerbuSungguhan(t *testing.T) {
	t.Parallel()
	var g sync.WaitGroup
	for _, pekerja := range []int{2, 3, 6} {
		g.Go(func() {
			j := nyalakan(t, "-pekerja", strconv.Itoa(pekerja))
			mulai := time.Now()
			var serbu sync.WaitGroup
			for range pekerja {
				serbu.Go(func() {
					if kode, isi := j.isi(t, "/lambat"); kode != 200 || isi != "selesai" {
						t.Errorf("%d %q", kode, isi)
					}
				})
			}
			serbu.Wait()
			if x := time.Since(mulai); x > 2*time.Second {
				t.Errorf("%d permintaan ke %d pekerja selesai dalam %v", pekerja, pekerja, x)
			}
		})
	}
	g.Wait()
}

// TestGantiPekerja: PHP-FPM mengganti pekerjanya setiap 1.000 permintaan, dan tidak ada permintaan yang hilang karenanya.
func TestGantiPekerjaSungguhan(t *testing.T) {
	t.Parallel()
	j := nyalakan(t, "-pekerja", "1")
	pekerja := map[string]int{}
	for n := range 1500 {
		kode, isi := j.isi(t, "/pekerja")
		if kode != 200 {
			t.Fatalf("permintaan ke-%d: %d %q", n, kode, isi)
		}
		pekerja[isi]++
	}
	if len(pekerja) != 2 {
		t.Errorf("dikerjakan oleh %v, harusnya dua pekerja bergantian", pekerja)
	}
}

// TestCampurSungguhan: macam-macam permintaan datang berbarengan, termasuk yang diputus di tengah jalan. Tiap jawaban memuat tanda
// permintaannya, jadi ketahuan kalau ada yang tertukar atau tercampur. Lamanya bisa disebut di variabel UJI_LAMA.
func TestCampurSungguhan(t *testing.T) {
	t.Parallel()
	lama, err := time.ParseDuration(cmp.Or(os.Getenv("UJI_LAMA"), "3s"))
	if err != nil {
		t.Fatal(err)
	}
	const (
		utuh     = iota
		sebentar // pergi setelah membaca sedikit
		langsung // pergi sebelum dijawab
		separuh  // pergi sebelum kirimannya lengkap
	)
	semua := []struct {
		metode string
		baris  int // paling banyak
		isi    int // paling banyak, dalam byte
		potong bool
		lalu   string
		pergi  int
	}{
		{"GET", 40, 0, false, "", utuh},
		{"GET", 40, 0, false, "", utuh},
		{"GET", 40, 0, false, "", utuh},
		{"GET", 40_000, 0, false, "", utuh},
		{"HEAD", 40, 0, false, "", utuh},
		{"POST", 40, 3 << 10, false, "", utuh},
		{"POST", 4_000, 60 << 10, false, "", utuh},
		{"POST", 40, 300 << 10, false, "", utuh}, // lewat disk
		{"POST", 40, 100 << 10, true, "", utuh},
		{"POST", 40, 100 << 10, false, "abai", utuh},
		{"POST", 40, 3 << 10, false, "susul", utuh},
		{"GET", 40, 0, false, "susul", utuh},
		{"GET", 40, 0, false, "mati", utuh},
		{"GET", 40_000, 0, false, "mati", utuh},
		{"GET", 40_000, 0, false, "", sebentar},
		{"GET", 40, 0, false, "", langsung},
		{"POST", 40_000, 300 << 10, false, "", langsung},
		{"POST", 40, 300 << 10, false, "", separuh},
		{"POST", 40, 100 << 10, true, "", separuh},
	}
	j := nyalakan(t, "-pekerja", "4")
	terbuka := func() int {
		l, _ := os.ReadDir(fmt.Sprintf("/proc/%d/fd", j.Process.Pid))
		return len(l)
	}
	awal, sampai := terbuka(), time.Now().Add(lama)
	var cocok, putus atomic.Int64
	var g sync.WaitGroup
	for p := range 24 {
		g.Go(func() {
			acak := rand.New(rand.NewPCG(uint64(p), uint64(lama)))
			for n := 0; time.Now().Before(sampai); {
				c, err := net.Dial("tcp", strings.TrimPrefix(j.alamat, "http://"))
				if err != nil {
					t.Error(err)
					return
				}
				b := bufio.NewReader(c)
				for lagi := true; lagi && time.Now().Before(sampai); {
					// Sampai tiga permintaan dikirim sekaligus tanpa menunggu jawabannya. Yang diputus selalu terakhir.
					var kirim []byte
					var mau []func() bool
					for i := 1 + acak.IntN(3); i > 0 && lagi; i-- {
						x := semua[acak.IntN(len(semua))]
						tanda, isi := fmt.Sprintf("p%d-%d", p, n), make([]byte, acak.IntN(x.isi+1))
						for i := range isi {
							isi[i] = byte(acak.Uint32())
						}
						n++
						baris := acak.IntN(x.baris + 1)
						kirim = fmt.Appendf(kirim, "%s /gema?t=%s&n=%d&lalu=%s HTTP/1.1\r\nHost: uji\r\nContent-Type: application/octet-stream\r\n", x.metode, tanda, baris, x.lalu)
						mulai := len(kirim)
						switch {
						case x.potong:
							kirim = append(kirim, "Transfer-Encoding: chunked\r\n\r\n"...)
							for sisa := isi; len(sisa) > 0; {
								m := 1 + acak.IntN(len(sisa))
								kirim, sisa = append(append(fmt.Appendf(kirim, "%x\r\n", m), sisa[:m]...), "\r\n"...), sisa[m:]
							}
							kirim = append(kirim, "0\r\n\r\n"...)
						case x.metode == "POST":
							kirim = append(fmt.Appendf(kirim, "Content-Length: %d\r\n\r\n", len(isi)), isi...)
						default:
							kirim = append(kirim, "\r\n"...)
						}
						if x.lalu == "abai" {
							isi = nil
						}
						harus := fmt.Sprintf("%s %d %x\n", tanda, len(isi), md5.Sum(isi)) + strings.Repeat(tanda+"\n", baris)
						if x.metode == "HEAD" {
							harus = ""
						}
						switch lagi = x.pergi == utuh; x.pergi {
						case separuh:
							kirim = kirim[:mulai+acak.IntN(len(kirim)-mulai)]
							continue
						case langsung:
							continue
						}
						mau = append(mau, func() bool {
							r, err := http.ReadResponse(b, &http.Request{Method: x.metode})
							if err != nil {
								t.Errorf("%s: %v", tanda, err)
								return false
							}
							if x.pergi == sebentar {
								dapat := make([]byte, acak.IntN(5_000))
								m, _ := io.ReadFull(r.Body, dapat)
								if r.Header.Get("X-Uji") != tanda || !strings.HasPrefix(harus, string(dapat[:m])) {
									t.Errorf("%s: tertukar: %.200q", tanda, dapat[:m])
								}
								return false
							}
							dapat, err := io.ReadAll(r.Body)
							switch {
							case r.StatusCode == 200 && err == nil && r.Header.Get("X-Uji") == tanda && string(dapat) == harus:
								cocok.Add(1)
								return !r.Close
							case x.lalu != "mati":
							case r.StatusCode == 502 && string(dapat) == "PHP berhenti sebelum menjawab.\n":
								return !r.Close
							case r.StatusCode == 200 && err != nil && r.Header.Get("X-Uji") == tanda && strings.HasPrefix(harus, string(dapat)):
								return false
							}
							t.Errorf("%s %+v: %d %v %v, %d byte dari %d: %.200q", tanda, x, r.StatusCode, err, r.Header, len(dapat), len(harus), dapat)
							return false
						})
					}
					_ = c.SetDeadline(time.Now().Add(30 * time.Second))
					terkirim := make(chan struct{})
					go func() { defer close(terkirim); _, _ = c.Write(kirim) }()
					for _, baca := range mau {
						if !baca() {
							lagi = false
							break
						}
					}
					if !lagi {
						putus.Add(1)
						if acak.IntN(2) == 0 {
							_ = c.(*net.TCPConn).SetLinger(0) // diputus paksa, bukan ditutup baik-baik
						}
						if len(mau) > 0 || acak.IntN(2) == 0 {
							_ = c.SetWriteDeadline(time.Now().Add(time.Duration(acak.IntN(30)) * time.Millisecond))
						}
					}
					<-terkirim
				}
				_ = c.Close()
			}
		})
	}
	g.Wait()
	t.Logf("%d jawaban cocok, %d sambungan diputus", cocok.Load(), putus.Load())
	if cocok.Load() < 100 || putus.Load() < 20 {
		t.Error("terlalu sedikit yang sempat diuji")
	}
	// Semuanya ditutup lagi, kecuali sambungan ke empat pekerja.
	for mulai := time.Now(); terbuka() > awal+4; time.Sleep(50 * time.Millisecond) {
		if time.Since(mulai) > 5*time.Second {
			t.Fatalf("%d berkas dan soket masih terbuka, tadinya %d", terbuka(), awal)
		}
	}
	for range 8 {
		if kode, isi := j.isi(t, "/"); kode != 200 || isi != "depan /" {
			t.Errorf("%d %q", kode, isi)
		}
	}
}

// TestHenti: yang sedang dikerjakan diselesaikan dulu, lalu PHP-FPM ikut berhenti dan berkas sementaranya dibersihkan.
func TestHenti(t *testing.T) {
	t.Parallel()
	j := nyalakan(t)
	anak := anakDari(t, j.Process.Pid)
	if len(anak) != 1 {
		t.Fatalf("anak prosesnya: %v", anak)
	}
	sementara := folderFPM(anak[0])
	hasil := make(chan string, 1)
	go func() { _, isi := j.isi(t, "/lambat"); hasil <- isi }()
	time.Sleep(100 * time.Millisecond)
	if err := j.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if isi := <-hasil; isi != "selesai" {
		t.Errorf("permintaan yang sedang dikerjakan terputus: %q", isi)
	}
	select {
	case err := <-j.mati:
		if err != nil {
			t.Errorf("harus berhenti tanpa galat: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("tidak kunjung berhenti")
	}
	if err := syscall.Kill(anak[0], 0); err == nil {
		t.Error("PHP-FPM tertinggal")
	}
	if _, err := os.Stat(sementara); sementara == "" || !errors.Is(err, os.ErrNotExist) {
		t.Errorf("berkas sementara tertinggal: %q %v", sementara, err)
	}
}

// TestMatiMendadak: PHP-FPM tidak boleh tertinggal di RAM, dan azzuraphp ikut berhenti kalau PHP-FPM mati.
func TestMatiMendadak(t *testing.T) {
	t.Parallel()
	j := nyalakan(t)
	anak := anakDari(t, j.Process.Pid)
	defer os.RemoveAll(folderFPM(anak[0])) // yang mati mendadak tidak sempat bersih-bersih
	_ = j.Process.Kill()
	<-j.mati
	for mulai := time.Now(); syscall.Kill(anak[0], 0) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Since(mulai) > 5*time.Second {
			t.Fatal("PHP-FPM tertinggal")
		}
	}

	j = nyalakan(t)
	_ = syscall.Kill(anakDari(t, j.Process.Pid)[0], syscall.SIGKILL)
	select {
	case err := <-j.mati:
		if err == nil || !strings.Contains(j.log.String(), "PHP-FPM berhenti") {
			t.Errorf("%v\n%s", err, j.log)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("azzuraphp tetap jalan tanpa PHP-FPM")
	}
}

// folderFPM membaca letak berkas sementara dari judul proses PHP-FPM.
func folderFPM(pid int) string {
	judul, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	return regexp.MustCompile(folderSementara + `/azzuraphp-\d+`).FindString(string(judul))
}

func anakDari(t *testing.T, induk int) (l []int) {
	t.Helper()
	semua, err := filepath.Glob("/proc/[0-9]*/stat")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range semua {
		b, _ := os.ReadFile(f)
		_, sisa, _ := strings.Cut(string(b), ") ") // nama programnya bisa memuat spasi
		if x := strings.Fields(sisa); len(x) > 1 && x[1] == strconv.Itoa(induk) {
			n, _ := strconv.Atoi(filepath.Base(filepath.Dir(f)))
			l = append(l, n)
		}
	}
	return l
}

// TestHtaccessSungguhan: .htaccess yang dibaca bersama PHP-FPM sungguhan, dengan satu pekerja supaya bekas permintaan sebelumnya terlihat.
func TestHtaccessSungguhan(t *testing.T) {
	t.Parallel()
	j := nyalakan(t, "-pekerja", "1")
	web := filepath.Join(j.folder, "public")
	lihat := `<?php echo ini_get('precision'), ' ', ini_get('display_errors'), ' ', ini_get('memory_limit'), ' ', $_SERVER['UJI_HT'] ?? '-', ' ', getenv('UJI_HT') ?: '-', ' ', $_SERVER['REMOTE_USER'] ?? '-';`
	for n, isi := range map[string]string{
		".htaccess":       "SetEnv UJI_HT satu\nRewriteEngine On\nRewriteCond %{REQUEST_FILENAME} !-f\nRewriteRule ^ index.php [L]\nphp_value memory_limit 99M\n",
		"lihat.php":       lihat,
		"anak/.htaccess":  "RewriteEngine Off\nphp_value precision 5\nphp_flag display_errors on\nphp_value tidak.ada 1\nphp_value opcache.memory_consumption 9\n",
		"anak/lihat.php":  lihat,
		"sandi/.htaccess": "AuthType Basic\nAuthName Uji\nAuthUserFile .htpasswd\nRequire valid-user\n",
		"sandi/lihat.php": lihat,
		"buat.php":        `<?php echo password_hash('rahasia', PASSWORD_BCRYPT, ['cost' => 5]);`,
	} {
		tulisBerkas(t, filepath.Join(web, n), isi)
	}
	time.Sleep(lamaCatatan)
	_, sidik := j.isi(t, "/buat.php")
	tulisBerkas(t, filepath.Join(web, "sandi/.htpasswd"), "budi:"+sidik+"\n")
	for _, x := range []struct {
		jalur, kepala string
		kode          int
		mau           string
	}{
		{"/produk/1?a=b", "", 200, "depan /produk/1?a=b"},
		{"/lihat.php", "", 200, "14 0 99M satu satu -"},
		{"/anak/lihat.php", "", 200, "5 1 99M satu satu -"},
		{"/lihat.php", "", 200, "14 0 99M satu satu -"},
		{"/anak/lihat.php", "", 200, "5 1 99M satu satu -"},
		{"/sandi/lihat.php", "", 401, "Halaman ini meminta nama dan sandi.\n"},
		{"/sandi/lihat.php", "Basic YnVkaTpzYWxhaA==", 401, "Halaman ini meminta nama dan sandi.\n"},
		{"/sandi/lihat.php", "Basic YnVkaTpyYWhhc2lh", 200, "14 0 99M satu satu budi"},
		{"/sandi/lihat.php", "Basic YnVkaTpyYWhhc2lh", 200, "14 0 99M satu satu budi"},
		{"/sandi/.htpasswd", "Basic YnVkaTpyYWhhc2lh", 404, "Tidak ditemukan.\n"},
	} {
		var k []string
		if x.kepala != "" {
			k = []string{"Authorization", x.kepala}
		}
		if kode, isi := j.isi(t, x.jalur, k...); kode != x.kode || isi != x.mau {
			t.Errorf("%s: %d %q, harusnya %d %q", x.jalur, kode, isi, x.kode, x.mau)
		}
	}
}
