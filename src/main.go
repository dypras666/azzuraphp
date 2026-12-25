// azzuraphp melayani aplikasi PHP tanpa nginx dan tanpa container. Ia menjawab pengunjung, menyalakan PHP-FPM, dan mengatur
// antreannya, semuanya dalam satu layanan.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const Versi = "0.2.0"

// namaPelayan menyebut Apache, karena WordPress dan aplikasi lain baru menulis .htaccess sendiri kalau melihat nama itu.
const namaPelayan = "azzuraphp (Apache-compatible)"

const bantuan = `azzuraphp %s, pelayan aplikasi PHP untuk STB dan server kecil

Pemakaian:
  azzuraphp [pilihan] <folder aplikasi>

Pilihan:
  -port 8080         port yang didengarkan. Bawaannya isi variabel PORT, atau 8080
  -alamat 127.0.0.1  alamat yang didengarkan. Bawaannya semua alamat
  -web public        folder yang dibuka ke pengunjung. Bawaannya public, atau folder aplikasinya kalau public tidak ada
  -pekerja 4         permintaan PHP yang dikerjakan bersamaan, sisanya antre
  -memori 256        jatah RAM aplikasinya dalam MB, untuk menghitung memory_limit dan OPcache
  -unggah 100        kiriman terbesar dalam MB
  -fpm program       program PHP-FPM. Bawaannya dicari di PATH dan /usr/sbin
  -kerja folder      tempat sesi dan unggahan sementara. Bawaannya folder sementara yang dihapus saat berhenti
  -d nama=nilai      setelan php.ini tambahan, boleh diulang
  -versi             menampilkan versi
`

type setelan struct {
	folder  string // folder aplikasi, alamat lengkapnya
	web     string // folder web, alamat lengkapnya
	alamat  string
	port    int
	pekerja int
	memori  int // MB
	unggah  int // MB
	fpm     string
	kerja   string
	ini     []string
}

func main() {
	log.SetFlags(0)        // waktunya sudah dicatat systemd
	runtime.LockOSThread() // PHP-FPM ikut berhenti kalau utas yang menyalakannya mati, jadi utasnya harus utas utama
	s, err := bacaPilihan(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		fmt.Printf(bantuan, Versi)
		return
	}
	if err == nil && s == nil {
		fmt.Println("azzuraphp " + Versi)
		return
	}
	if err == nil {
		err = s.jalankan()
	}
	if err != nil {
		log.Fatal("azzuraphp: ", err)
	}
}

// bacaPilihan mengembalikan nil kalau yang diminta hanya versinya.
func bacaPilihan(arg []string) (*setelan, error) {
	s := &setelan{port: 8080}
	if p := os.Getenv("PORT"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, fmt.Errorf("isi variabel PORT bukan angka: %q", p)
		}
		s.port = n
	}
	f := flag.NewFlagSet("azzuraphp", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.IntVar(&s.port, "port", s.port, "")
	f.StringVar(&s.alamat, "alamat", "", "")
	f.StringVar(&s.web, "web", "", "")
	f.IntVar(&s.pekerja, "pekerja", 4, "")
	f.IntVar(&s.memori, "memori", 256, "")
	f.IntVar(&s.unggah, "unggah", 100, "")
	f.StringVar(&s.fpm, "fpm", "", "")
	f.StringVar(&s.kerja, "kerja", "", "")
	f.Func("d", "", func(x string) error { s.ini = append(s.ini, x); return nil })
	versi := f.Bool("versi", false, "")
	if err := f.Parse(arg); err != nil {
		return nil, err
	}
	switch {
	case *versi:
		return nil, nil
	case f.NArg() != 1:
		return nil, errors.New("sebutkan satu folder aplikasi. Bantuan: azzuraphp -h")
	case s.port < 1 || s.port > 65535:
		return nil, fmt.Errorf("port %d tidak sah", s.port)
	case s.pekerja < 1 || s.pekerja > 256:
		return nil, errors.New("pekerja harus 1 sampai 256")
	case s.memori < 32:
		return nil, errors.New("memori paling kecil 32 MB")
	case s.unggah < 1:
		return nil, errors.New("unggah paling kecil 1 MB")
	}
	s.folder = f.Arg(0)
	for _, x := range []*string{&s.folder, &s.kerja} {
		if *x == "" {
			continue
		}
		a, err := filepath.Abs(*x)
		if err != nil {
			return nil, err
		}
		if strings.ContainsAny(a, "\"\n") { // ditulis di setelan PHP
			return nil, fmt.Errorf("nama folder %q tidak bisa dipakai", a)
		}
		*x = a
	}
	web, err := folderWeb(s.folder, s.web)
	s.web = web
	return s, err
}

// folderWeb mencari folder yang dibuka ke pengunjung. Isinya harus punya halaman depan, supaya folder yang salah ketahuan dari awal.
// .htaccess juga cukup, karena bisa meneruskan pengunjung ke folder lain, misalnya di CakePHP.
func folderWeb(folder, web string) (string, error) {
	calon := []string{"public", "."}
	if web != "" {
		if !filepath.IsLocal(web) {
			return "", fmt.Errorf("folder web %s harus di dalam folder aplikasi", web)
		}
		calon = []string{web}
	}
	for _, l := range [][]string{{"index.php", "index.html"}, {".htaccess"}} {
		for _, d := range calon {
			for _, n := range l {
				if st, err := os.Stat(filepath.Join(folder, d, n)); err == nil && st.Mode().IsRegular() {
					return filepath.Join(folder, d), nil
				}
			}
		}
	}
	if web != "" {
		return "", fmt.Errorf("folder web %s tidak berisi index.php", web)
	}
	return "", fmt.Errorf("tidak ketemu index.php di %s maupun di folder public di dalamnya. Kalau ada di folder lain, sebutkan dengan -web", folder)
}
