package main

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	folderSementara = "/tmp" // bukan TMPDIR, karena nama soket paling panjang 107 huruf
	lamaHenti       = 8 * time.Second
)

// cariFPM memilih php-fpm di PATH, atau seri terbaru yang dipasang lewat apt, misalnya /usr/sbin/php-fpm8.4.
func cariFPM() (string, error) {
	if x, err := exec.LookPath("php-fpm"); err == nil {
		return x, nil
	}
	l, _ := filepath.Glob("/usr/sbin/php-fpm[0-9]*")
	if len(l) == 0 {
		return "", errors.New("PHP-FPM tidak ketemu. Pasang dulu, misalnya dengan apt install php-fpm, atau sebutkan programnya dengan -fpm")
	}
	return slices.Max(l), nil
}

var polaZona = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+/-]*$`)

// zonaWaktu mengikuti variabel TZ, lalu zona waktu mesinnya.
func zonaWaktu() string {
	z := os.Getenv("TZ")
	if z == "" {
		x, _ := filepath.EvalSymlinks("/etc/localtime")
		_, z, _ = strings.Cut(x, "/zoneinfo/")
	}
	if !polaZona.MatchString(z) {
		return "UTC"
	}
	return z
}

// setelanPHP menyusun setelan php.ini sebagai pilihan -d, jadi mengalahkan php.ini bawaan PHP-nya. Aplikasi masih bisa mengubah
// sebagian lewat berkas .user.ini di folder webnya.
func (s *setelan) setelanPHP(kerja string) (l []string) {
	opcache := min(max(s.memori/4, 16), 128)
	for _, x := range [][2]string{
		{"expose_php", "0"},
		{"display_errors", "0"},
		{"log_errors", "1"},
		// Pesan galat sudah masuk log lewat keluaran pekerjanya, sama seperti tulisan ke php://stderr. Tanpa ini tercatat dua kali.
		{"fastcgi.logging", "0"},
		{"error_reporting", "22527"}, // semua, kecuali peringatan tentang fitur yang akan dihapus dari PHP
		{"zend.assertions", "-1"},
		{"variables_order", "EGPCS"}, // variabel lingkungan juga tersedia di $_ENV
		{"output_buffering", "4096"},
		{"cgi.fix_pathinfo", "0"},
		{"max_execution_time", "120"},
		{"date.timezone", zonaWaktu()},
		{"upload_max_filesize", strconv.Itoa(s.unggah) + "M"},
		{"post_max_size", strconv.Itoa(s.unggah) + "M"},
		{"upload_tmp_dir", kerja + "/tmp"},
		{"sys_temp_dir", kerja + "/tmp"},
		{"session.save_path", kerja + "/sesi"},
		{"session.gc_probability", "1"},
		{"session.use_strict_mode", "1"},
		{"session.cookie_httponly", "1"},
		// Halaman yang boros berhenti dengan galat PHP, sebelum seluruh aplikasinya dihentikan karena kehabisan memori.
		{"memory_limit", strconv.Itoa(min(max(s.memori/2, 32), 512)) + "M"},
		{"opcache.enable", "1"},
		{"opcache.memory_consumption", strconv.Itoa(opcache)},
		{"opcache.interned_strings_buffer", strconv.Itoa(min(opcache/4, 8))},
		{"opcache.max_accelerated_files", "10000"},
		{"opcache.revalidate_freq", "2"},
	} {
		l = append(l, "-d", x[0]+`="`+x[1]+`"`)
	}
	for _, x := range s.ini {
		l = append(l, "-d", x)
	}
	return l
}

// setelanFPM menyusun setelan PHP-FPM. Pekerja baru dinyalakan saat ada permintaan dan dihentikan setelah lama menganggur, jadi
// aplikasi yang sepi hanya memakan sedikit RAM. Peringatannya tidak dicatat, karena PHP-FPM menyuruh menambah pekerja setiap kali
// semuanya sibuk, padahal antreannya diatur di pelayan.go.
func setelanFPM(soket string, pekerja int) string {
	return fmt.Sprintf(`[global]
error_log = /dev/null
daemonize = no
log_level = error
log_limit = 16384
[situs]
listen = %s
pm = ondemand
pm.max_children = %d
pm.process_idle_timeout = 50s
pm.max_requests = 1000
request_terminate_timeout = 300s
clear_env = no
catch_workers_output = yes
decorate_workers_output = no
security.limit_extensions = .php
`, soket, pekerja)
}

// intiPelayan: satu inti cukup untuk meneruskan pekerjaan delapan pekerja PHP. Dengan lebih banyak inti, seperlima CPU azzuraphp
// habis untuk saling membangunkan. Variabel GOMAXPROCS tetap dituruti.
func intiPelayan(pekerja, ada int, diatur bool) int {
	if diatur {
		return ada
	}
	return min(ada, (pekerja+7)/8)
}

// jalankan menyalakan PHP-FPM lalu melayani pengunjung sampai diminta berhenti. Kalau PHP-FPM mati, azzuraphp ikut berhenti
// supaya systemd menyalakan keduanya lagi.
func (s *setelan) jalankan() error {
	if os.Geteuid() == 0 {
		return errors.New("jangan dijalankan sebagai root. Di layanan systemd, isi User= dengan pengguna biasa")
	}
	if s.fpm == "" {
		x, err := cariFPM()
		if err != nil {
			return err
		}
		s.fpm = x
	}
	sementara, err := os.MkdirTemp(folderSementara, "azzuraphp-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(sementara)
	if f, err := os.Open(sementara); err == nil {
		defer f.Close()
		kunciFolder(f)
	}
	kerja, soket, atur := cmp.Or(s.kerja, sementara), sementara+"/fpm.sock", sementara+"/fpm.conf"
	for _, d := range []string{"tmp", "sesi"} {
		if err := os.MkdirAll(filepath.Join(kerja, d), 0o700); err != nil {
			return err
		}
	}
	if err := os.WriteFile(atur, []byte(setelanFPM(soket, s.pekerja)), 0o600); err != nil {
		return err
	}
	tanya := filepath.Join(sementara, "tanya.php")
	if err := os.WriteFile(tanya, []byte(skripTanya), 0o600); err != nil {
		return err
	}
	pintu, err := net.Listen("tcp", net.JoinHostPort(s.alamat, strconv.Itoa(s.port))) // yang datang selagi PHP menyala menunggu, bukan ditolak
	if err != nil {
		return err
	}
	henti := make(chan os.Signal, 1)
	signal.Notify(henti, os.Interrupt, syscall.SIGTERM)

	fpm := exec.Command(s.fpm, append([]string{"-F", "-O", "-y", atur}, s.setelanPHP(kerja)...)...)
	fpm.Dir, fpm.Stdout, fpm.Stderr, fpm.SysProcAttr = s.folder, os.Stdout, os.Stderr, aturAnak()
	if err := fpm.Start(); err != nil {
		return fmt.Errorf("menjalankan %s: %w", s.fpm, err)
	}
	defer sapu(fpm.Process.Pid)
	mati := make(chan error, 1)
	go func() { mati <- fpm.Wait() }()
	situs := &situs{folder: filepath.ToSlash(s.web), soket: soket, sementara: filepath.Join(kerja, "tmp"), maksUnggah: int64(s.unggah) << 20, pekerja: make(chan struct{}, s.pekerja), log: os.Stderr, berkasTanya: tanya}
	for mulai := time.Now(); !situs.siap(); {
		select {
		case err := <-mati:
			return fmt.Errorf("PHP-FPM berhenti saat dinyalakan: %v", err)
		case <-henti:
			hentikan(fpm, mati)
			return nil
		case <-time.After(20 * time.Millisecond):
		}
		if time.Since(mulai) > time.Minute {
			hentikan(fpm, mati)
			return errors.New("PHP-FPM tidak kunjung siap")
		}
	}
	// Pelayannya hanya meneruskan, jadi sampahnya dibuang lebih sering daripada bawaan Go supaya RAM-nya tetap kecil.
	debug.SetGCPercent(50)
	runtime.GOMAXPROCS(intiPelayan(s.pekerja, runtime.GOMAXPROCS(0), os.Getenv("GOMAXPROCS") != ""))
	pelayan := buatPelayan(situs, pintu)
	pelayan.maks = 2 * s.memori // satu sambungan memakan paling banyak sekitar 200 KB, belum termasuk yang menunggu dibuang GC
	gagal := make(chan error, 1)
	go func() { gagal <- pelayan.layani() }()
	log.Printf("azzuraphp %s melayani %s di port %d", Versi, s.web, s.port)

	select {
	case err := <-gagal:
		hentikan(fpm, mati)
		return err
	case err := <-mati:
		// systemd menghentikan PHP-FPM bersamaan dengan azzuraphp, jadi sinyalnya mungkin baru sampai setelah ini.
		select {
		case <-henti:
			return nil
		case <-time.After(time.Second):
			return fmt.Errorf("PHP-FPM berhenti: %v", err)
		}
	case <-henti:
		// Yang sedang dikerjakan diselesaikan dulu, baru PHP-FPM dihentikan.
		pelayan.hentikan(lamaHenti)
		hentikan(fpm, mati)
		return nil
	}
}

func hentikan(fpm *exec.Cmd, mati <-chan error) {
	_ = fpm.Process.Signal(syscall.SIGTERM)
	select {
	case <-mati:
	case <-time.After(lamaHenti):
		_ = fpm.Process.Kill()
	}
}
